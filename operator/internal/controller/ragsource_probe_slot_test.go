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

package controller

import (
	"context"
	"strings"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// saturate adds as many running indexing Jobs on the model's embedding server as it may run.
func saturate(t *testing.T, c client.Client, em *kubemootv1alpha1.EmbeddingModel, namespace string, n int) []*batchv1.Job {
	t.Helper()
	var jobs []*batchv1.Job
	for i := 0; i < n; i++ {
		job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{
			Name: "build-" + string(rune('a'+i)), Namespace: namespace,
			Labels: map[string]string{labelComponent: componentIndexer, labelEmbeddingServer: embeddingServerKey(em)},
		}}
		if err := c.Create(context.Background(), job); err != nil {
			t.Fatal(err)
		}
		jobs = append(jobs, job)
	}
	return jobs
}

func finish(t *testing.T, c client.Client, jobs ...*batchv1.Job) {
	t.Helper()
	for _, j := range jobs {
		j.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}
		if err := c.Status().Update(context.Background(), j); err != nil {
			t.Fatal(err)
		}
	}
}

// The measurement of a model waits for a slot in the queue the builds wait in, so it is never made
// while the server runs as many builds as it may (where it answers too slowly and times out).
func TestAFingerprintIsNotMeasuredWhileTheServerRunsItsLimitOfBuilds(t *testing.T) {
	srv := newModelServer(t)
	em := fpModel(srv.URL)
	cl := fake.NewClientBuilder().WithScheme(rbacTestClient(t).Scheme()).WithStatusSubresource(&batchv1.Job{}).Build()
	r := &EmbeddingModelReconciler{Client: cl, Fingerprints: newMemoryFingerprints(), HTTPClient: srv.Client(), ConfigCache: NewConfigCache()}
	jobs := saturate(t, cl, em, "ns", int(FallbackMaxIndexBuildsPerServer))

	r.recordFingerprint(context.Background(), em, false)

	if srv.calls.Load() != 0 {
		t.Fatalf("the busy server was probed %d times", srv.calls.Load())
	}
	cond := conditionOf(em, conditionFingerprinted)
	if cond == nil || cond.Reason != "WaitingForSlot" || !strings.Contains(cond.Message, "free embedding slot") {
		t.Fatalf("condition = %+v, want WaitingForSlot", cond)
	}
	if em.Status.Fingerprint != nil {
		t.Errorf("a fingerprint was recorded without a measurement: %+v", em.Status.Fingerprint)
	}

	finish(t, cl, jobs[0]) // a build ends: a slot is free
	r.recordFingerprint(context.Background(), em, false)
	if srv.calls.Load() == 0 || em.Status.Fingerprint == nil {
		t.Errorf("with a free slot the model must be measured: calls %d, fingerprint %+v", srv.calls.Load(), em.Status.Fingerprint)
	}
}

func conditionOf(em *kubemootv1alpha1.EmbeddingModel, kind string) *metav1.Condition {
	for i := range em.Status.Conditions {
		if em.Status.Conditions[i].Type == kind {
			return &em.Status.Conditions[i]
		}
	}
	return nil
}

// A build that finished is not thrown away because the probe after it timed out: the verdict is
// inconclusive, nothing is discarded, and the probe is made again.
func TestAProbeThatCannotFinishAfterABuildDiscardsNothing(t *testing.T) {
	h, srv, _ := fingerprintHarness(t)
	srv.Close() // the server cannot answer: the probe fails as a timeout does
	h.rag.Status.Building = h.rag.Status.Index.DeepCopy()
	h.rag.Status.Building.Collection = "docs-next"
	before := h.rag.Status.Building.Collection

	res, handled, err := h.r.discardIfModelChanged(context.Background(), h.rag, h.em, jobStatusIndexed)

	if err != nil || !handled || res.RequeueAfter <= 0 {
		t.Fatalf("result %+v handled %v err %v, want it to wait and look again", res, handled, err)
	}
	if h.rag.Status.Building == nil || h.rag.Status.Building.Collection != before || len(h.rag.Status.RetiredCollections) != 0 {
		t.Errorf("the finished build was discarded: building %+v retired %v", h.rag.Status.Building, h.rag.Status.RetiredCollections)
	}
	if !strings.Contains(h.rag.Status.Message, "Waiting to confirm the embedding model") {
		t.Errorf("message = %q", h.rag.Status.Message)
	}
}

// A model that answers and embeds differently is still a change: its build is discarded.
func TestAModelThatChangedDuringTheBuildStillDiscardsIt(t *testing.T) {
	h, srv, _ := fingerprintHarness(t)
	srv.setTilt(0.5)
	h.rag.Status.Building = h.rag.Status.Index.DeepCopy()
	h.rag.Status.Building.Collection = "docs-next"

	_, handled, err := h.r.discardIfModelChanged(context.Background(), h.rag, h.em, jobStatusIndexed)

	f := h.rag.Status.IndexFailures
	if err != nil || !handled || f == nil || !strings.Contains(f.Reason, "no longer embeds") {
		t.Errorf("handled %v err %v failures %+v: a changed model must discard the build and say why", handled, err, f)
	}
}

// While the server runs its limit of builds the probe after a build waits for a slot and is not made.
func TestTheProbeAfterABuildWaitsForAFreeSlot(t *testing.T) {
	h, srv, _ := fingerprintHarness(t)
	h.r.ConfigCache = NewConfigCache()
	jobs := saturate(t, h.c, h.em, idxNS, int(FallbackMaxIndexBuildsPerServer))
	calls := srv.calls.Load()

	verdict, why := h.r.modelChangedDuringBuild(context.Background(), h.rag, h.em)

	if verdict != probeInconclusive || !strings.Contains(why, "index builds") {
		t.Fatalf("verdict %v %q, want inconclusive while the server is busy", verdict, why)
	}
	if srv.calls.Load() != calls {
		t.Error("the busy server was probed")
	}
	finish(t, h.c, jobs[0])
	if verdict, _ := h.r.modelChangedDuringBuild(context.Background(), h.rag, h.em); verdict != probeSame {
		t.Errorf("verdict = %v with a free slot, want the same model", verdict)
	}
}

// A build that waits to start because the probe could not finish does not ask for a new measurement:
// the model has not been shown to have changed.
func TestAProbeThatCannotFinishBeforeABuildOnlyWaits(t *testing.T) {
	h, srv, _ := fingerprintHarness(t)
	srv.Close()

	held, err := h.r.holdForFingerprint(context.Background(), h.rag, h.em)

	if err != nil || !held {
		t.Fatalf("held %v err %v, want the build to wait", held, err)
	}
	em := &kubemootv1alpha1.EmbeddingModel{}
	if err := h.c.Get(context.Background(), client.ObjectKeyFromObject(h.em), em); err != nil {
		t.Fatal(err)
	}
	if _, asked := em.Annotations[annotationRemeasure]; asked {
		t.Error("a probe that timed out asked for a new measurement of the model")
	}
	if len(h.jobs(componentIndexer)) != 0 {
		t.Error("a build started on an unanswered probe")
	}
}
