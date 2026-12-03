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
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine/ollama"
	"github.com/kubemoot/kubemoot/operator/internal/fingerprint"
	"github.com/kubemoot/kubemoot/operator/internal/vectorstore"
)

const (
	fpModelName   = "fp-embed"
	fpModelID     = "fp-nomic"
	fpServer      = "fp-server"
	fpOtherServer = "fp-other-server"
	fpOtherRepo   = "fp-other-repo"
	fpRevision    = "fp0rev1"
	fpDigestA     = "sha256:fp-a"
	fpDigestOld   = "sha256:fp-old"
	fpDigestNew   = "sha256:fp-new"
	fpID1         = "fp-1"
	fpID2         = "fp-2"
	fpID9         = "fp-9"
	kindOllama    = "ollama"
)

// memoryFingerprints is a FingerprintStore in memory, by namespace and id.
type memoryFingerprints struct {
	rows map[string]vectorstore.Fingerprint
	puts int
	err  error
}

func newMemoryFingerprints() *memoryFingerprints {
	return &memoryFingerprints{rows: map[string]vectorstore.Fingerprint{}}
}

func (m *memoryFingerprints) PutFingerprint(_ context.Context, ns string, fp vectorstore.Fingerprint) error {
	m.puts++
	m.rows[ns+"/"+fp.ID] = fp
	return m.err
}

func (m *memoryFingerprints) GetFingerprint(_ context.Context, ns, id string) (vectorstore.Fingerprint, bool, error) {
	fp, ok := m.rows[ns+"/"+id]
	return fp, ok, m.err
}

// modelServer answers /v1/embeddings the way one model does: each text maps to a point that
// depends on the text and on the model's tilt, so a change of tilt is a change of model.
type modelServer struct {
	*httptest.Server
	tilt  atomic.Value // float64
	calls atomic.Int32
}

func newModelServer(t *testing.T) *modelServer {
	t.Helper()
	m := &modelServer{}
	m.tilt.Store(0.0)
	m.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.calls.Add(1)
		var req struct {
			Input string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		theta := float64(len(req.Input)) + m.tilt.Load().(float64)
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"embedding": []float64{math.Cos(theta), math.Sin(theta), 0}}}})
	}))
	t.Cleanup(m.Close)
	return m
}

func (m *modelServer) setTilt(v float64) { m.tilt.Store(v) }

func fpModel(endpoint string) *kubemootv1alpha1.EmbeddingModel {
	return &kubemootv1alpha1.EmbeddingModel{
		ObjectMeta: metav1.ObjectMeta{Name: fpModelName, Namespace: "ns"},
		Spec:       kubemootv1alpha1.EmbeddingModelSpec{Model: fpModelID},
		Status:     kubemootv1alpha1.EmbeddingModelStatus{Ready: false, BoundServer: fpServer, Endpoint: endpoint},
	}
}

func TestIdentityOfADeclaredHuggingFaceSource(t *testing.T) {
	declared := &kubemootv1alpha1.EmbeddingModel{Spec: kubemootv1alpha1.EmbeddingModelSpec{Source: &kubemootv1alpha1.ModelSource{
		HuggingFace: &kubemootv1alpha1.HuggingFaceSource{Repo: "nomic-ai/nomic-embed-text-v1.5", Revision: fpRevision, Quantization: "fp16"},
	}}}
	got := embeddingIdentity(declared, nil)
	if got == nil || got.SourceKind != "huggingFace" || got.Repo != "nomic-ai/nomic-embed-text-v1.5" || got.Revision != fpRevision || got.Quantization != "fp16" {
		t.Errorf("declared Hugging Face source: %+v", got)
	}

}

func TestIdentityIsWhatOllamaReportsAndADeclaredTagKeepsItsDigest(t *testing.T) {
	served := &ollama.ModelInfo{Name: "nomic-embed-text:latest", Digest: fpDigestA, Details: ollama.ModelDetails{QuantizationLevel: "F16", Format: "gguf"}}
	got := embeddingIdentity(&kubemootv1alpha1.EmbeddingModel{}, served)
	if got == nil || got.SourceKind != kindOllama || got.Digest != fpDigestA || got.Format != "gguf" || got.Quantization != "F16" {
		t.Errorf("what Ollama reports: %+v", got)
	}

	tagged := &kubemootv1alpha1.EmbeddingModel{Spec: kubemootv1alpha1.EmbeddingModelSpec{Source: &kubemootv1alpha1.ModelSource{Ollama: &kubemootv1alpha1.OllamaSource{Tag: "nomic:v1"}}}}
	if got = embeddingIdentity(tagged, served); got.Repo != "nomic:v1" || got.Digest != fpDigestA {
		t.Errorf("declared tag with the reported digest: %+v", got)
	}
}

func TestNothingKnownIsNoIdentity(t *testing.T) {
	if embeddingIdentity(&kubemootv1alpha1.EmbeddingModel{}, nil) != nil {
		t.Error("an identity was made of nothing")
	}
}

func TestIdentitiesDifferOnlyWhereBothSidesKnow(t *testing.T) {
	a := &kubemootv1alpha1.ModelIdentity{SourceKind: kindOllama, Repo: "m", Digest: "d1"}
	cases := []struct {
		name string
		b    *kubemootv1alpha1.ModelIdentity
		same bool
	}{
		{"identical", &kubemootv1alpha1.ModelIdentity{SourceKind: kindOllama, Repo: "m", Digest: "d1"}, true},
		{"another digest", &kubemootv1alpha1.ModelIdentity{SourceKind: kindOllama, Repo: "m", Digest: "d2"}, false},
		{"another revision", &kubemootv1alpha1.ModelIdentity{SourceKind: kindOllama, Repo: "m", Revision: "r"}, true},
		{"a digest newly known", &kubemootv1alpha1.ModelIdentity{SourceKind: kindOllama, Repo: "m"}, true},
		{"another repository", &kubemootv1alpha1.ModelIdentity{SourceKind: kindOllama, Repo: fpOtherRepo, Digest: "d1"}, false},
		{"nothing known", nil, true},
	}
	for _, c := range cases {
		if got := identitiesMatch(a, c.b); got != c.same {
			t.Errorf("%s: identitiesMatch = %v, want %v", c.name, got, c.same)
		}
	}
	if !identitiesMatch(nil, a) {
		t.Error("an index of unknown identity is a difference")
	}
}

func TestFingerprintsAreComparedByIDOnlyWithinOneProbeSet(t *testing.T) {
	a := &kubemootv1alpha1.EmbeddingFingerprint{ID: fpID1, ProbeSet: "v1"}
	if !fingerprintsMatch(a, &kubemootv1alpha1.EmbeddingFingerprint{ID: fpID1, ProbeSet: "v1"}) || fingerprintsMatch(a, &kubemootv1alpha1.EmbeddingFingerprint{ID: fpID2, ProbeSet: "v1"}) {
		t.Error("the same probe set is not compared by id")
	}
	if !fingerprintsMatch(a, &kubemootv1alpha1.EmbeddingFingerprint{ID: fpID9, ProbeSet: "v2"}) || !fingerprintsMatch(a, nil) {
		t.Error("measurements that cannot be compared are called different")
	}
}

func TestSameProducerSeesAChangedIdentityOrFingerprint(t *testing.T) {
	base := kubemootv1alpha1.IndexProvenance{Model: "m", Server: "s", Dimensions: 3,
		Identity: &kubemootv1alpha1.ModelIdentity{Digest: "d1"}, Fingerprint: &kubemootv1alpha1.EmbeddingFingerprint{ID: fpID1, ProbeSet: "v1"}}
	if !sameProducer(base, base) {
		t.Fatal("an index differs from itself")
	}
	newWeights := base
	newWeights.Identity = &kubemootv1alpha1.ModelIdentity{Digest: "d2"}
	newBehaviour := base
	newBehaviour.Fingerprint = &kubemootv1alpha1.EmbeddingFingerprint{ID: fpID2, ProbeSet: "v1"}
	if sameProducer(base, newWeights) || sameProducer(base, newBehaviour) {
		t.Error("new weights or a new fingerprint do not make another producer")
	}
}

func TestTheFingerprintIsMeasuredWhenTheModelBindsAndKeptWhileNothingChanges(t *testing.T) {
	srv := newModelServer(t)
	store := newMemoryFingerprints()
	r := &EmbeddingModelReconciler{Fingerprints: store, HTTPClient: srv.Client()}
	em := fpModel(srv.URL)

	r.recordFingerprint(context.Background(), em, false)

	fp := em.Status.Fingerprint
	if fp == nil || fp.ProbeSet != fingerprint.ProbeSet || fp.ID == "" {
		t.Fatalf("fingerprint = %+v", fp)
	}
	if _, found, _ := store.GetFingerprint(context.Background(), "ns", fp.ID); !found {
		t.Error("the vectors are not in the store under the id")
	}
	if c := meta.FindStatusCondition(em.Status.Conditions, conditionFingerprinted); c == nil || c.Status != metav1.ConditionTrue {
		t.Errorf("condition = %+v", c)
	}

	calls := srv.calls.Load()
	r.recordFingerprint(context.Background(), em, true)
	if srv.calls.Load() != calls {
		t.Error("an unchanged, ready model was probed again")
	}
}

func TestAModelThatEmbedsTheSameKeepsItsFingerprintAndAChangedOneGetsANewOne(t *testing.T) {
	srv := newModelServer(t)
	store := newMemoryFingerprints()
	r := &EmbeddingModelReconciler{Fingerprints: store, HTTPClient: srv.Client()}
	em := fpModel(srv.URL)
	r.recordFingerprint(context.Background(), em, false)
	first := em.Status.Fingerprint.ID

	// A rebind measures again; the same weights keep the id, within the tolerance.
	srv.setTilt(0.003)
	r.recordFingerprint(context.Background(), em, false)
	if em.Status.Fingerprint.ID != first {
		t.Errorf("the same weights (a tilt of 0.003 rad) got a new id %s", em.Status.Fingerprint.ID)
	}

	srv.setTilt(0.4)
	r.recordFingerprint(context.Background(), em, false)
	if em.Status.Fingerprint.ID == first {
		t.Error("a model that embeds differently kept the old id")
	}
	if _, found, _ := store.GetFingerprint(context.Background(), "ns", first); !found {
		t.Error("the old fingerprint's vectors were removed while an index may still be read against them")
	}
}

func TestAChangeOfServerEndpointIdentityOrARequestMeasuresAgain(t *testing.T) {
	srv := newModelServer(t)
	r := &EmbeddingModelReconciler{Fingerprints: newMemoryFingerprints(), HTTPClient: srv.Client()}
	em := fpModel(srv.URL)
	r.recordFingerprint(context.Background(), em, false)

	changes := map[string]func(){
		"another server":    func() { em.Status.BoundServer = fpOtherServer },
		"another identity":  func() { em.Status.Identity = &kubemootv1alpha1.ModelIdentity{Digest: fpDigestNew} },
		"a request for one": func() { em.Annotations = map[string]string{annotationRemeasure: "1"} },
	}
	for name, change := range changes {
		before := srv.calls.Load()
		r.recordFingerprint(context.Background(), em, true)
		if srv.calls.Load() != before {
			t.Fatalf("%s: probed before anything changed", name)
		}
		change()
		r.recordFingerprint(context.Background(), em, true)
		if srv.calls.Load() == before {
			t.Errorf("%s: the model was not measured again", name)
		}
	}
}

func TestAModelThatCannotBeProbedHasNoFingerprintYetAndKeepsTheOldOne(t *testing.T) {
	srv := newModelServer(t)
	r := &EmbeddingModelReconciler{Fingerprints: newMemoryFingerprints(), HTTPClient: srv.Client()}
	em := fpModel(srv.URL)
	r.recordFingerprint(context.Background(), em, false)
	kept := *em.Status.Fingerprint

	srv.Close()
	r.recordFingerprint(context.Background(), em, false)

	if em.Status.Fingerprint == nil || *em.Status.Fingerprint != kept {
		t.Errorf("fingerprint = %+v, want the old one kept", em.Status.Fingerprint)
	}
	if c := meta.FindStatusCondition(em.Status.Conditions, conditionFingerprinted); c == nil || c.Status != metav1.ConditionFalse || c.Reason != "ProbeFailed" {
		t.Errorf("condition = %+v", c)
	}
}

func TestWithoutAStoreTheModelHasAnIdentityAndNoFingerprint(t *testing.T) {
	em := fpModel("http://unused")
	(&EmbeddingModelReconciler{}).recordFingerprint(context.Background(), em, false)
	if em.Status.Fingerprint != nil {
		t.Errorf("fingerprint = %+v", em.Status.Fingerprint)
	}
	if c := meta.FindStatusCondition(em.Status.Conditions, conditionFingerprinted); c == nil || c.Reason != "NoVectorStore" {
		t.Errorf("condition = %+v", c)
	}
}
