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

	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/fingerprint"
	"github.com/kubemoot/kubemoot/operator/internal/vectorstore"
)

const (
	fpIdentityID = "fp-recorded"
	fpModelsNS   = "fp-models"
)

// fingerprintHarness is a RAGSource whose EmbeddingModel has a recorded fingerprint, measured
// against a model server the test can change.
func fingerprintHarness(t *testing.T) (*indexHarness, *modelServer, *memoryFingerprints) {
	t.Helper()
	srv := newModelServer(t)
	store := newMemoryFingerprints()
	h := newIndexHarness(t, idxOldServer, srv.URL, 3)
	measured, err := fingerprint.Measure(context.Background(), srv.Client(), srv.URL, idxModel)
	if err != nil {
		t.Fatal(err)
	}
	store.rows[idxNS+"/"+fpIdentityID] = vectorstore.Fingerprint{ID: fpIdentityID, ProbeSet: fingerprint.ProbeSet, Vectors: measured}
	fp := &kubemootv1alpha1.EmbeddingFingerprint{ID: fpIdentityID, ProbeSet: fingerprint.ProbeSet}
	h.em.Status.Fingerprint = fp
	h.rag.Status.Index.Fingerprint = fp.DeepCopy()
	if err := h.c.Status().Update(context.Background(), h.rag); err != nil {
		t.Fatal(err)
	}
	h.reload()
	h.r.Fingerprints, h.r.HTTPClient = store, srv.Client()
	h.rag.Generation = 2 // a spec change: the source is indexed again
	return h, srv, store
}

func TestABuildStartsWhenTheModelStillEmbedsAsRecorded(t *testing.T) {
	h, srv, _ := fingerprintHarness(t)
	srv.setTilt(0.002) // the same weights on another accelerator

	h.reconcile()

	if len(h.jobs(componentIndexer)) != 1 {
		t.Errorf("jobs = %d, want the build to start", len(h.jobs(componentIndexer)))
	}
}

func TestABuildWaitsAndAsksForAnotherMeasurementWhenTheModelHasChanged(t *testing.T) {
	h, srv, _ := fingerprintHarness(t)
	srv.setTilt(0.5) // other weights behind the same name

	h.reconcile()

	if len(h.jobs(componentIndexer)) != 0 {
		t.Fatal("an index was started under a model that no longer embeds as it was measured")
	}
	if !strings.Contains(h.rag.Status.Message, "no longer embeds") || h.rag.Status.Phase != phaseQueued {
		t.Errorf("phase %q message %q, want a wait that says why", h.rag.Status.Phase, h.rag.Status.Message)
	}
	got := &kubemootv1alpha1.EmbeddingModel{}
	if err := h.c.Get(context.Background(), client.ObjectKeyFromObject(h.em), got); err != nil {
		t.Fatal(err)
	}
	if got.Annotations[annotationRemeasure] == "" {
		t.Error("the EmbeddingModel was not asked to measure again")
	}
	if !h.rag.Status.Ready {
		t.Error("a RAGSource that serves an index stopped being ready while its model is measured again")
	}
}

func TestABuildWaitsWhenTheRecordedFingerprintCannotBeRead(t *testing.T) {
	h, _, store := fingerprintHarness(t)
	delete(store.rows, idxNS+"/"+fpIdentityID)

	h.reconcile()

	if len(h.jobs(componentIndexer)) != 0 || !strings.Contains(h.rag.Status.Message, "is gone") {
		t.Errorf("jobs %d message %q, want a wait for the missing fingerprint", len(h.jobs(componentIndexer)), h.rag.Status.Message)
	}
}

func TestAModelWithNoFingerprintIsNotHeld(t *testing.T) {
	h, _, _ := fingerprintHarness(t)
	h.em.Status.Fingerprint = nil

	h.reconcile()

	if len(h.jobs(componentIndexer)) != 1 {
		t.Error("a model with no fingerprint to compare against blocked the build")
	}
}

func TestAJobWhoseModelChangedWhileItRanFails(t *testing.T) {
	h, srv, _ := fingerprintHarness(t)
	h.reconcile()
	jobs := h.jobs(componentIndexer)
	if len(jobs) != 1 {
		t.Fatalf("jobs = %d, want 1", len(jobs))
	}
	h.finishJob(jobs[0].Name, true)
	srv.setTilt(0.5) // the weights changed under the running Job

	h.reconcile()

	if h.rag.Status.Ready && h.rag.Status.Phase == phaseReady && h.rag.Status.Message == "Indexed 0 documents (0 chunks) in 0s" {
		t.Error("the index of a Job whose model changed was accepted")
	}
	if h.rag.Status.IndexingStats != nil && h.rag.Status.IndexingStats.LastIndexed != nil && h.rag.Status.LastJobName == "" && h.rag.Status.Phase == phaseReady {
		t.Errorf("status %+v accepted the build", h.rag.Status)
	}
	if !strings.Contains(h.rag.Status.Message, "no longer embeds") {
		t.Errorf("message %q, want the reason the build was dropped", h.rag.Status.Message)
	}
}

func TestANewFingerprintRebuildsTheIndexBesideTheOldOne(t *testing.T) {
	h, _, _ := fingerprintHarness(t)
	h.rag.Generation = 1
	h.em.Status.Fingerprint = &kubemootv1alpha1.EmbeddingFingerprint{ID: "fp-new", ProbeSet: fingerprint.ProbeSet}

	h.reconcile()

	if h.rag.Status.Building == nil || h.rag.Status.Building.Fingerprint == nil || h.rag.Status.Building.Fingerprint.ID != "fp-new" {
		t.Fatalf("building = %+v, want a rebuild under the new fingerprint", h.rag.Status.Building)
	}
	if h.rag.Status.Index.Fingerprint.ID != fpIdentityID {
		t.Error("readers moved before the new index was complete")
	}
}

func TestChangedWeightsRebuildTheIndexBesideTheOldOne(t *testing.T) {
	h := newIndexHarness(t, idxOldServer, idxOldURL, 768)
	h.rag.Status.Index.Identity = &kubemootv1alpha1.ModelIdentity{SourceKind: kindOllama, Digest: "sha256:old"}
	h.em.Status.Identity = &kubemootv1alpha1.ModelIdentity{SourceKind: kindOllama, Digest: "sha256:new"}

	h.reconcile()

	jobs := h.jobs(componentIndexer)
	if len(jobs) != 1 || h.rag.Status.Building == nil || envOf(jobs[0], envVectorstoreCollection) == idxCollection {
		t.Errorf("jobs = %d building = %+v, want a build into a new collection", len(jobs), h.rag.Status.Building)
	}
}

func TestTheFingerprintIsSharedIntoTheNamespaceThatReadsIt(t *testing.T) {
	h, _, store := fingerprintHarness(t)
	h.em.Namespace = fpModelsNS // the EmbeddingModel is in another namespace than the RAGSource
	store.rows[fpModelsNS+"/"+fpIdentityID] = store.rows[idxNS+"/"+fpIdentityID]
	delete(store.rows, idxNS+"/"+fpIdentityID)

	if err := h.r.shareFingerprint(context.Background(), h.rag, h.em); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := store.GetFingerprint(context.Background(), idxNS, fpIdentityID); !found {
		t.Error("the query service's namespace has no copy of the fingerprint to read")
	}
}

func TestTheRegistryCarriesTheFingerprintOfTheServingIndex(t *testing.T) {
	h, _, _ := fingerprintHarness(t)
	entry, reason := registryEntry(h.rag, h.em, &storeLocation{})
	if reason != "" {
		t.Fatal(reason)
	}
	fp := entry.Embedding.Fingerprint
	if fp == nil || fp.ID != fpIdentityID || fp.ProbeSet != fingerprint.ProbeSet || len(fp.Texts) != len(fingerprint.Texts()) {
		t.Errorf("fingerprint in the registry = %+v", fp)
	}

	h.rag.Status.Index.Fingerprint = nil
	if entry, _ = registryEntry(h.rag, h.em, &storeLocation{}); entry.Embedding.Fingerprint != nil {
		t.Error("an index with no fingerprint was given one")
	}
	h.rag.Status.Index.Fingerprint = &kubemootv1alpha1.EmbeddingFingerprint{ID: "x", ProbeSet: "v0"}
	if entry, _ = registryEntry(h.rag, h.em, &storeLocation{}); entry.Embedding.Fingerprint != nil {
		t.Error("a fingerprint of probe texts this operator does not know was passed on")
	}
}
