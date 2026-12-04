/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// ragsource_fingerprint.go checks the embedding model against its recorded fingerprint around an
// index build. Before a Job starts, the model is probed through the endpoint the Job will use; if it no
// longer embeds the probe texts as it did when it was fingerprinted, the build waits and the
// EmbeddingModel is asked to measure again, so an index is never begun under a model that has changed
// since it was last measured. When the Job has finished, the model is probed again, and a Job whose
// model changed while it ran fails: its vectors are of two models.
package controller

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/fingerprint"
	"github.com/kubemoot/kubemoot/operator/internal/vectorstore"
)

// probeVerdict is what a probe of the model found. A probe that could not finish (the server is busy
// with builds, a timeout, the store unreadable) says nothing about the model: it is not a change, and
// it never discards a build or asks for a new measurement.
type probeVerdict int

const (
	// probeSame: the model embeds the probe texts as recorded, or there is nothing to compare.
	probeSame probeVerdict = iota
	// probeChanged: the model answered, and its embeddings differ from the recorded ones.
	probeChanged
	// probeInconclusive: the probe did not finish. Look again when the server can answer.
	probeInconclusive
)

// liveMatchesRecorded reports whether the model still embeds as recorded; a probe that is not
// conclusive reads as not matching. See probeRecorded for the three outcomes.
func (r *RAGSourceReconciler) liveMatchesRecorded(ctx context.Context, em *kubemootv1alpha1.EmbeddingModel, where string) (bool, string) {
	verdict, why := r.probeRecorded(ctx, em, where)
	return verdict == probeSame, why
}

// probeRecorded probes the model at the endpoint an index build uses and compares it with the
// fingerprint recorded for the EmbeddingModel. With no store to keep fingerprints in, or none recorded
// yet, there is nothing to compare and the model passes: identity alone guards the index then. The
// string says why the model does not match, or why the probe could not tell.
func (r *RAGSourceReconciler) probeRecorded(ctx context.Context, em *kubemootv1alpha1.EmbeddingModel, where string) (probeVerdict, string) {
	fp := em.Status.Fingerprint
	if r.Fingerprints == nil || fp == nil || fp.ProbeSet != fingerprint.ProbeSet {
		return probeSame, ""
	}
	recorded, found, err := r.Fingerprints.GetFingerprint(ctx, em.Namespace, fp.ID)
	switch {
	case err != nil:
		recordProbe(em.Namespace, em.Name, where, probeError)
		return probeInconclusive, fmt.Sprintf("the recorded fingerprint of embedding model %s cannot be read: %v", em.Name, err)
	case !found:
		recordProbe(em.Namespace, em.Name, where, probeError)
		return probeChanged, fmt.Sprintf("the recorded fingerprint %s of embedding model %s is gone", fp.ID, em.Name)
	}
	live, err := fingerprint.Measure(ctx, r.httpClient(), em.Status.Endpoint, em.Spec.Model)
	if err != nil {
		recordProbe(em.Namespace, em.Name, where, probeError)
		return probeInconclusive, fmt.Sprintf("embedding model %s cannot be probed: %v", em.Name, err)
	}
	similarity, err := fingerprint.Similarity(recorded.Vectors, live)
	if err != nil || similarity < fingerprint.Tolerance {
		recordProbe(em.Namespace, em.Name, where, probeMismatch)
		return probeChanged, fmt.Sprintf("embedding model %s no longer embeds as it did when it was measured (similarity %.5f, at least %.4f is the same model)",
			em.Name, similarity, fingerprint.Tolerance)
	}
	recordProbe(em.Namespace, em.Name, where, probeOK)
	return probeSame, ""
}

// embeddingServerBusy reports whether the embedding server the model is served through is running as
// many index builds as it may. A probe is one more thing the server embeds, so it takes a slot in the
// same queue as the builds: it runs when a build could, never beside the limit's worth of them, where
// a busy server answers too slowly and the probe times out. A model with no server to share, or no
// limit to count against, is never busy.
func embeddingServerBusy(ctx context.Context, c client.Reader, cc *ConfigCache, em *kubemootv1alpha1.EmbeddingModel) (busy bool, active, limit int, err error) {
	key := embeddingServerKey(em)
	if key == "" || cc == nil {
		return false, 0, 0, nil
	}
	jobs := &batchv1.JobList{}
	if err = c.List(ctx, jobs, client.MatchingLabels{labelComponent: componentIndexer, labelEmbeddingServer: key}); err != nil {
		return false, 0, 0, err
	}
	active, limit = countActiveJobs(jobs), int(cc.GetMaxIndexBuildsPerServer())
	return active >= limit, active, limit, nil
}

func (r *RAGSourceReconciler) httpClient() *http.Client {
	if r.HTTPClient != nil {
		return r.HTTPClient
	}
	return &http.Client{Timeout: probeTimeout}
}

// holdForFingerprint reports held while the model fails its probe before a build. A model that
// embeds differently has the EmbeddingModel asked to measure again, which gives it a new fingerprint
// id; the build then goes through the rebuild path, or starts, as the new fingerprint says. A probe
// that could not finish only waits: the model has not been shown to have changed.
func (r *RAGSourceReconciler) holdForFingerprint(ctx context.Context, rs *kubemootv1alpha1.RAGSource, em *kubemootv1alpha1.EmbeddingModel) (bool, error) {
	verdict, why := r.probeRecorded(ctx, em, probeBeforeBuild)
	switch verdict {
	case probeSame:
		return false, r.shareFingerprint(ctx, rs, em)
	case probeInconclusive:
		logf.FromContext(ctx).Info("Index build waits for the embedding model to answer a probe", "reason", why)
		return true, r.recordHeld(ctx, rs, "Waiting: "+why+"; the build starts when the embedding server answers")
	}
	logf.FromContext(ctx).Info("Index build waits for the embedding model to be measured again", "reason", why)
	if err := r.requestRemeasure(ctx, em); err != nil {
		return true, err
	}
	return true, r.recordHeld(ctx, rs, "Waiting: "+why+"; the embedding model is being measured again")
}

// shareFingerprint makes the fingerprint available to the namespace's query service: its vectors are
// kept in the schema of the namespace that reads them.
func (r *RAGSourceReconciler) shareFingerprint(ctx context.Context, rs *kubemootv1alpha1.RAGSource, em *kubemootv1alpha1.EmbeddingModel) error {
	fp := em.Status.Fingerprint
	if r.Fingerprints == nil || fp == nil || em.Namespace == rs.Namespace {
		return nil
	}
	if _, found, err := r.Fingerprints.GetFingerprint(ctx, rs.Namespace, fp.ID); err != nil || found {
		return err
	}
	stored, found, err := r.Fingerprints.GetFingerprint(ctx, em.Namespace, fp.ID)
	if err != nil || !found {
		return err
	}
	return r.Fingerprints.PutFingerprint(ctx, rs.Namespace, vectorstore.Fingerprint{ID: fp.ID, ProbeSet: stored.ProbeSet, Vectors: stored.Vectors})
}

// requestRemeasure asks the EmbeddingModel controller to measure the model again.
func (r *RAGSourceReconciler) requestRemeasure(ctx context.Context, em *kubemootv1alpha1.EmbeddingModel) error {
	patch := client.MergeFrom(em.DeepCopy())
	if em.Annotations == nil {
		em.Annotations = map[string]string{}
	}
	em.Annotations[annotationRemeasure] = strconv.FormatInt(time.Now().UnixNano(), 36)
	return r.Patch(ctx, em, patch)
}

// modelChangedDuringBuild reports whether the model, probed after a Job finished, no longer matches what
// it was fingerprinted as, or was fingerprinted as something else while the Job ran. The Job's vectors
// are then of two models and the index is not used. The verdict is inconclusive while the embedding
// server is saturated by other builds or the probe cannot finish: a finished build is never discarded
// because a probe timed out, the probe is made again.
func (r *RAGSourceReconciler) modelChangedDuringBuild(ctx context.Context, rs *kubemootv1alpha1.RAGSource, em *kubemootv1alpha1.EmbeddingModel) (probeVerdict, string) {
	built := rs.Status.Building
	if built == nil {
		built = rs.Status.Index
	}
	if built != nil && !fingerprintsMatch(built.Fingerprint, em.Status.Fingerprint) {
		return probeChanged, "the embedding model was fingerprinted as another model while the index was building"
	}
	if busy, active, limit, err := embeddingServerBusy(ctx, r.Client, r.ConfigCache, em); err == nil && busy {
		return probeInconclusive, fmt.Sprintf("embedding server %s is running %d of %d index builds, so the model is probed when a build finishes", em.BoundServerName(), active, limit)
	}
	verdict, why := r.probeRecorded(ctx, em, probeAfterBuild)
	if verdict == probeChanged {
		_ = r.requestRemeasure(ctx, em)
	}
	return verdict, why
}
