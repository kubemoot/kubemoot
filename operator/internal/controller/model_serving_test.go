package controller

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	servingModel = "serving-model"
	servingRev   = "abc1234"
)

func TestDeclaredModelServingReadsTheAnnotationAndParsesTheQuantizationText(t *testing.T) {
	got := parseDeclaredModels(`[{"name":"a","quantization":"awq-int4","maxConcurrentSequences":4,"kvCachePrecision":"fp8"},{"name":"b","quantization":"garbage"},{"name":"c"}]`)
	s := got["a"].serving()
	if s == nil || s.MaxConcurrentSequences != 4 || s.KVCachePrecision != aiv1alpha1.KVCacheFP8 ||
		s.Quantization == nil || *s.Quantization != (aiv1alpha1.QuantizationScheme{Method: aiv1alpha1.QuantizationAWQ, Bits: 4}) {
		t.Errorf("serving = %+v", s)
	}
	if got["b"].serving() != nil || got["c"].serving() != nil {
		t.Error("unparsable text and no declaration declare no serving")
	}
}

func TestModelOverlaysTheEnginesDeclaredServingFieldByField(t *testing.T) {
	declared := &aiv1alpha1.ModelServing{MaxConcurrentSequences: 4, KVCachePrecision: aiv1alpha1.KVCacheAuto,
		Quantization: &aiv1alpha1.QuantizationScheme{Method: aiv1alpha1.QuantizationAWQ, Bits: 4}}
	m := &aiv1alpha1.Model{Spec: aiv1alpha1.ModelSpec{KVCachePrecision: aiv1alpha1.KVCacheFP8, Quantization: "fp8"}}
	got := overlayServing(declared, m)
	if got.MaxConcurrentSequences != 4 || got.KVCachePrecision != aiv1alpha1.KVCacheFP8 || got.Quantization.Method != aiv1alpha1.QuantizationFP8 {
		t.Errorf("serving = %+v", got)
	}
	if declared.KVCachePrecision != aiv1alpha1.KVCacheAuto {
		t.Error("the engine's declaration must not be modified")
	}
	if overlayServing(nil, &aiv1alpha1.Model{}) != nil {
		t.Error("nothing declared anywhere is no serving")
	}
	if g := overlayServing(nil, &aiv1alpha1.Model{Spec: aiv1alpha1.ModelSpec{MaxConcurrentSequences: 2}}); g == nil || g.MaxConcurrentSequences != 2 {
		t.Errorf("a Model alone declares serving, got %+v", g)
	}
}

func TestBuildCatalogCarriesServing(t *testing.T) {
	facts := []catalogFacts{{Name: servingModel, Present: true, Serving: &aiv1alpha1.ModelServing{MaxConcurrentSequences: 4}}}
	m := &aiv1alpha1.Model{Spec: aiv1alpha1.ModelSpec{Model: servingModel, MaxConcurrentSequences: 8}}
	got := buildCatalog(catServerObj(aiv1alpha1.ServerTypeVLLM), facts, map[string]*aiv1alpha1.Model{servingModel: m})
	if e := catEntry(t, got, servingModel); e.Serving == nil || e.Serving.MaxConcurrentSequences != 8 {
		t.Errorf("serving = %+v, want the Model's 8", e.Serving)
	}
}

func TestServerStatePublishesServingAndUsesItAsTheSlotCount(t *testing.T) {
	s := &aiv1alpha1.ModelServer{ObjectMeta: metav1.ObjectMeta{Name: "s"}, Spec: aiv1alpha1.ModelServerSpec{Type: aiv1alpha1.ServerTypeVLLM}}
	if st := buildServerState(s); st.ModelServing != nil || st.MaxParallel != 256 {
		t.Errorf("nothing declared: serving %+v, maxParallel %d; want none and the engine default 256", st.ModelServing, st.MaxParallel)
	}
	s.Status.Models = []aiv1alpha1.CatalogModel{
		{Name: "a", Serving: &aiv1alpha1.ModelServing{MaxConcurrentSequences: 4, KVCachePrecision: aiv1alpha1.KVCacheFP8}},
		{Name: "b", Serving: &aiv1alpha1.ModelServing{MaxConcurrentSequences: 16}},
		{Name: "c"},
	}
	st := buildServerState(s)
	if len(st.ModelServing) != 2 || st.ModelServing["a"].KVCachePrecision != aiv1alpha1.KVCacheFP8 {
		t.Errorf("serving = %+v, want a and b", st.ModelServing)
	}
	if st.MaxParallel != 16 {
		t.Errorf("maxParallel = %d, want the largest declared, 16", st.MaxParallel)
	}
	s.Spec.Type = aiv1alpha1.ServerTypeOllama
	s.Status.Models = []aiv1alpha1.CatalogModel{{Name: "a"}}
	if st := buildServerState(s); st.MaxParallel != 1 {
		t.Errorf("an undeclared Ollama server publishes %d, want 1", st.MaxParallel)
	}
}

func TestFixedServerKeepsTheFixedModelsServingOnly(t *testing.T) {
	st := &ServerState{FixedModel: "a", ModelServing: map[string]aiv1alpha1.ModelServing{
		"a": {MaxConcurrentSequences: 4}, "b": {MaxConcurrentSequences: 2}}}
	restrictToFixedModel(st)
	if len(st.ModelServing) != 1 || st.ModelServing["a"].MaxConcurrentSequences != 4 {
		t.Errorf("serving = %+v", st.ModelServing)
	}
}

func TestBuildKeyUsesTheOneQuantizationNormalizerAndTheStructuredFallback(t *testing.T) {
	b := &aiv1alpha1.ModelBuild{Repo: "A/B", Revision: servingRev, Quantization: " AWQ-Int4 "}
	if id := buildID(b); id != "hf:a/b@"+servingRev+"#awq-int4" {
		t.Errorf("id = %q", id)
	}
	m := &aiv1alpha1.Model{Spec: aiv1alpha1.ModelSpec{
		Source:             &aiv1alpha1.ModelSource{HuggingFace: &aiv1alpha1.HuggingFaceSource{Repo: "a/b", Revision: servingRev}},
		QuantizationScheme: &aiv1alpha1.QuantizationScheme{Method: aiv1alpha1.QuantizationGPTQ, Bits: 8}}}
	if got := overlayBuild(nil, m); got == nil || got.ID != "hf:a/b@"+servingRev+"#gptq-int8" {
		t.Errorf("a structured declaration alone keys the build, got %+v", got)
	}
}
