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

// embeddingmodel_identity.go names what serves an EmbeddingModel and measures how it embeds. The
// identity is the declared source (an Ollama tag, or a Hugging Face repository pinned to a commit)
// plus what the server reports (Ollama's digest, quantization and format). The fingerprint is how
// the model embeds a fixed set of probe texts; its vectors are kept in the namespace's schema in the
// vector store, and the status carries only their id. It is measured when the model binds, when its
// server or identity changes, and when a RAGSource asks for another measurement; a measurement as
// similar to the last as the tolerance asks keeps the id, so only a model that embeds differently gets
// a new one, and every index built under the old id is rebuilt.
package controller

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilrand "k8s.io/apimachinery/pkg/util/rand"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine/ollama"
	"github.com/kubemoot/kubemoot/operator/internal/fingerprint"
	"github.com/kubemoot/kubemoot/operator/internal/vectorstore"
)

const (
	// annotationRemeasure asks the EmbeddingModel controller to measure the fingerprint again.
	// A RAGSource sets it when a live probe no longer matches the recorded fingerprint; any new
	// value is one more request.
	annotationRemeasure = "kubemoot.ai/remeasure-fingerprint"
	// conditionFingerprinted says whether the model has a fingerprint.
	conditionFingerprinted = "Fingerprinted"
	// fingerprintIDLength is the random part of a fingerprint id.
	fingerprintIDLength = 10
	// probeTimeout is the safety net for one measurement.
	probeTimeout = 60 * time.Second
)

// FingerprintStore keeps the vectors of fingerprints in a namespace's schema of the vector store.
type FingerprintStore interface {
	PutFingerprint(ctx context.Context, namespace string, fp vectorstore.Fingerprint) error
	GetFingerprint(ctx context.Context, namespace, id string) (vectorstore.Fingerprint, bool, error)
}

// PutFingerprint stores a fingerprint in the namespace's schema, making the schema first.
func (v *VectorStores) PutFingerprint(ctx context.Context, namespace string, fp vectorstore.Fingerprint) error {
	if err := v.Ensure(ctx, namespace); err != nil {
		return err
	}
	login, tenant, err := v.loginAndTenant(ctx, namespace)
	if err != nil {
		return err
	}
	return v.Admin.PutFingerprint(ctx, login, tenant, fp)
}

// GetFingerprint reads a fingerprint of the namespace's schema.
func (v *VectorStores) GetFingerprint(ctx context.Context, namespace, id string) (vectorstore.Fingerprint, bool, error) {
	login, tenant, err := v.loginAndTenant(ctx, namespace)
	if err != nil {
		return vectorstore.Fingerprint{}, false, err
	}
	return v.Admin.GetFingerprint(ctx, login, tenant, id)
}

func (v *VectorStores) loginAndTenant(ctx context.Context, namespace string) (vectorstore.Login, vectorstore.Tenant, error) {
	settings := v.Config.GetVectorStore()
	if settings == nil {
		return vectorstore.Login{}, vectorstore.Tenant{}, errVectorStoreNotConfigured
	}
	ep, err := vectorstore.ParseEndpoint(settings.Endpoint)
	if err != nil {
		return vectorstore.Login{}, vectorstore.Tenant{}, err
	}
	login, err := v.adminLogin(ctx, ep, settings)
	name := vectorStoreSchema(namespace)
	return login, vectorstore.Tenant{Schema: name, Role: name}, err
}

// embeddingIdentity is what serves the EmbeddingModel now: its declared source, completed by what
// the server reports of the weights (nil when the server reports none). It is nil when nothing is
// known: the fingerprint is then the only evidence.
func embeddingIdentity(em *kubemootv1alpha1.EmbeddingModel, served *ollama.ModelInfo) *kubemootv1alpha1.ModelIdentity {
	id := &kubemootv1alpha1.ModelIdentity{}
	if src := em.Spec.Source; src != nil {
		switch {
		case src.HuggingFace != nil:
			id.SourceKind, id.Repo, id.Revision, id.Quantization = "huggingFace", src.HuggingFace.Repo, src.HuggingFace.Revision, src.HuggingFace.Quantization
		case src.Ollama != nil:
			id.SourceKind, id.Repo = "ollama", src.Ollama.Tag
		}
	}
	if served != nil {
		if id.SourceKind == "" {
			id.SourceKind, id.Repo = "ollama", served.Name
		}
		id.Digest = served.Digest
		if id.Quantization == "" {
			id.Quantization = served.Details.QuantizationLevel
		}
		id.Format = served.Details.Format
	}
	if *id == (kubemootv1alpha1.ModelIdentity{}) {
		return nil
	}
	return id
}

// identitiesMatch reports whether two identities are the same weights. A field either side leaves
// empty is unknown, not different: an index made before the server reported a digest is not rebuilt
// because the digest is now known. Two identities with a known field that differs are different.
func identitiesMatch(a, b *kubemootv1alpha1.ModelIdentity) bool {
	if a == nil || b == nil {
		return true
	}
	same := func(x, y string) bool { return x == "" || y == "" || x == y }
	return same(a.SourceKind, b.SourceKind) && same(a.Repo, b.Repo) && same(a.Revision, b.Revision) &&
		same(a.Digest, b.Digest) && same(a.Quantization, b.Quantization) && same(a.Format, b.Format)
}

// fingerprintsMatch reports whether two indexes' fingerprints name the same measurement. Measurements
// of different probe sets cannot be compared, and a missing one is unknown; neither is a difference.
func fingerprintsMatch(a, b *kubemootv1alpha1.EmbeddingFingerprint) bool {
	if a == nil || b == nil || a.ProbeSet != b.ProbeSet {
		return true
	}
	return a.ID == b.ID
}

// measuredForKey is what a fingerprint is measured against: the server, its endpoint, the identity
// and any request for another measurement. A change of any of them measures again.
func measuredForKey(em *kubemootv1alpha1.EmbeddingModel) string {
	id := ""
	if em.Status.Identity != nil {
		id = fmt.Sprintf("%+v", *em.Status.Identity)
	}
	return fmt.Sprintf("%s|%s|%s|%s", em.Status.BoundServer, em.Status.Endpoint, id, em.Annotations[annotationRemeasure])
}

// recordFingerprint measures the model when its binding is new or changed and records the result on
// the status. wasReady says the model was Available before this reconcile; a model that was not has
// bound (or rebound) since the last measurement.
func (r *EmbeddingModelReconciler) recordFingerprint(ctx context.Context, em *kubemootv1alpha1.EmbeddingModel, wasReady bool) {
	if r.Fingerprints == nil {
		setFingerprinted(em, metav1.ConditionFalse, "NoVectorStore", "No vector store is configured to keep the fingerprint in")
		return
	}
	key := measuredForKey(em)
	if measuredFor(em, key) && wasReady {
		return
	}
	// A measurement is one more thing the embedding server embeds. It takes a slot in the queue the
	// index builds wait in, so it never runs beside the limit's worth of builds, where the server
	// answers too slowly and it would time out.
	if busy, active, limit, err := embeddingServerBusy(ctx, r.Client, r.ConfigCache, em); err == nil && busy {
		setFingerprinted(em, metav1.ConditionFalse, "WaitingForSlot", fmt.Sprintf(
			"Waiting for a free embedding slot: %s is running %d of %d index builds; the model is measured when one finishes",
			em.BoundServerName(), active, limit))
		return
	}
	id, reason, err := r.measureID(ctx, em)
	if err != nil {
		recordProbe(em.Namespace, em.Name, probeAtBind, probeError)
		setFingerprinted(em, metav1.ConditionFalse, reason, err.Error())
		return
	}
	result := probeOK
	if previous := em.Status.Fingerprint; previous == nil || previous.ID != id {
		logf.FromContext(ctx).Info("Embedding fingerprint recorded", "model", em.Spec.Model, "id", id)
		if previous != nil {
			result = probeMismatch // the model embeds differently from the last measurement
		}
	}
	recordProbe(em.Namespace, em.Name, probeAtBind, result)
	em.Status.Fingerprint = &kubemootv1alpha1.EmbeddingFingerprint{ID: id, ProbeSet: fingerprint.ProbeSet}
	em.Status.MeasuredFor = key
	setFingerprinted(em, metav1.ConditionTrue, "Measured", "The model's embeddings of the probe texts are recorded")
}

// measuredFor reports whether the current fingerprint was measured against key.
func measuredFor(em *kubemootv1alpha1.EmbeddingModel, key string) bool {
	fp := em.Status.Fingerprint
	return fp != nil && fp.ProbeSet == fingerprint.ProbeSet && em.Status.MeasuredFor == key
}

// measureID probes the model and settles the id of the measurement. The string names what failed.
func (r *EmbeddingModelReconciler) measureID(ctx context.Context, em *kubemootv1alpha1.EmbeddingModel) (string, string, error) {
	measured, err := r.measure(ctx, em)
	if err != nil {
		logf.FromContext(ctx).Info("The embedding model could not be fingerprinted yet", "model", em.Spec.Model, "error", err.Error())
		return "", "ProbeFailed", err
	}
	id, err := r.fingerprintID(ctx, em, measured)
	if err != nil {
		return "", "StoreFailed", err
	}
	return id, "", nil
}

// measure embeds the probe texts through the model's endpoint.
func (r *EmbeddingModelReconciler) measure(ctx context.Context, em *kubemootv1alpha1.EmbeddingModel) (fingerprint.Vectors, error) {
	client := r.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: probeTimeout}
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	return fingerprint.Measure(ctx, client, em.Status.Endpoint, em.Spec.Model)
}

// fingerprintID keeps the id of the last measurement when the model still embeds as it did, and
// stores a new measurement under a new id when it does not.
func (r *EmbeddingModelReconciler) fingerprintID(ctx context.Context, em *kubemootv1alpha1.EmbeddingModel, measured fingerprint.Vectors) (string, error) {
	if prev := em.Status.Fingerprint; prev != nil && prev.ProbeSet == fingerprint.ProbeSet {
		stored, found, err := r.Fingerprints.GetFingerprint(ctx, em.Namespace, prev.ID)
		if err != nil {
			return "", err
		}
		if found && fingerprint.Same(stored.Vectors, measured) {
			return prev.ID, nil
		}
	}
	id := "fp-" + utilrand.String(fingerprintIDLength)
	err := r.Fingerprints.PutFingerprint(ctx, em.Namespace, vectorstore.Fingerprint{ID: id, ProbeSet: fingerprint.ProbeSet, Vectors: measured})
	return id, err
}

func setFingerprinted(em *kubemootv1alpha1.EmbeddingModel, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&em.Status.Conditions, metav1.Condition{
		Type: conditionFingerprinted, Status: status, Reason: reason, Message: message, LastTransitionTime: metav1.Now(),
	})
}
