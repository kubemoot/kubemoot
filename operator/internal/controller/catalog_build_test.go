package controller

import (
	"context"
	"fmt"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine"
	"github.com/kubemoot/kubemoot/operator/internal/engine/ollama"
	"github.com/kubemoot/kubemoot/operator/internal/engine/vllm"
)

const (
	buildRepo  = "acme/model-awq"
	buildOther = "other/model-awq"
	buildRev   = "0123abc"
	buildQuant = "awq"
	buildID1   = "hf:acme/model-awq@0123abc#awq"
	buildIDRev = "hf:acme/model-awq@0123abc"
	buildSHA   = "sha256:aa"
)

func TestVLLMBuildIsTheDeclarationWhenTheServerReportsTheSameRepository(t *testing.T) {
	got := vllmBuild(declaredModel{Repo: buildRepo, Revision: buildRev, Quantization: buildQuant}, "ACME/model-awq")
	if got == nil || got.Revision != buildRev || got.Quantization != buildQuant || got.ID != buildID1 {
		t.Errorf("build = %+v", got)
	}
}

func TestVLLMBuildFromDeclarationAloneWhenTheServerReportsNoRoot(t *testing.T) {
	got := vllmBuild(declaredModel{Repo: buildRepo, Revision: buildRev, Quantization: buildQuant}, "")
	if got == nil || got.ID != buildID1 {
		t.Errorf("build = %+v, want %s", got, buildID1)
	}
}

func TestVLLMBuildWithoutARevisionStillIdentifiesTheRepository(t *testing.T) {
	got := vllmBuild(declaredModel{Repo: buildRepo}, "")
	if got == nil || got.Revision != "" || got.ID != "hf:acme/model-awq@" {
		t.Errorf("build = %+v", got)
	}
}

func TestVLLMBuildKeepsOnlyTheReportedRepositoryWhenItDiffersFromTheDeclaration(t *testing.T) {
	got := vllmBuild(declaredModel{Repo: buildRepo, Revision: buildRev, Quantization: buildQuant}, buildOther)
	if got == nil || got.Repo != buildOther || got.Revision != "" || got.Quantization != "" {
		t.Errorf("build = %+v, want the reported repository with no declared revision or quantization", got)
	}
}

func TestVLLMBuildFromTheReportedRepositoryWhenNothingIsDeclared(t *testing.T) {
	got := vllmBuild(declaredModel{}, buildRepo)
	if got == nil || got.ID != "hf:acme/model-awq@" {
		t.Errorf("build = %+v", got)
	}
}

func TestVLLMBuildIgnoresARootThatIsNotARepository(t *testing.T) {
	for _, root := range []string{"/models/local", "./weights", "./models/llama", "../x/y", "noslash", "a/b/c",
		"models/llama/", "has space/x", "/", "a/", "/a", "a//b", "-a/b", "a/.."} {
		if got := vllmBuild(declaredModel{}, root); got != nil {
			t.Errorf("root %q: build = %+v, want none", root, got)
		}
		if got := vllmBuild(declaredModel{Repo: buildRepo, Revision: buildRev}, root); got == nil || got.Repo != buildRepo {
			t.Errorf("root %q: build = %+v, want the declaration", root, got)
		}
	}
}

func TestVLLMBuildNilWhenNothingIsDeclaredOrReported(t *testing.T) {
	if got := vllmBuild(declaredModel{Parameters: "14B"}, ""); got != nil {
		t.Errorf("build = %+v, want none", got)
	}
}

func TestOllamaBuildIsTheTagAndDigest(t *testing.T) {
	got := ollamaBuild(ollama.ModelInfo{Name: "m:8b", Digest: buildSHA, Details: ollama.ModelDetails{QuantizationLevel: "Q4_K_M"}})
	if got == nil || got.ID != "ollama:m:8b@sha256:aa" || got.Digest != buildSHA || got.Quantization != "Q4_K_M" {
		t.Errorf("build = %+v", got)
	}
	noDigest := ollamaBuild(ollama.ModelInfo{Name: "m:8b"})
	if noDigest == nil || noDigest.ID != "ollama:m:8b@" || noDigest.Digest != "" {
		t.Errorf("build with no digest = %+v", noDigest)
	}
	if ollamaBuild(ollama.ModelInfo{}) != nil {
		t.Error("a model with no name has no build")
	}
}

func hfModel(rev, quant string) *aiv1alpha1.Model {
	return catModel("m", "served", func(m *aiv1alpha1.Model) {
		m.Spec.Source = &aiv1alpha1.ModelSource{HuggingFace: &aiv1alpha1.HuggingFaceSource{Repo: buildRepo, Revision: rev, Quantization: quant}}
	})
}

func TestOverlayBuildFillsWhatTheEngineLeftOut(t *testing.T) {
	got := overlayBuild(vllmBuild(declaredModel{}, buildRepo), hfModel(buildRev, buildQuant))
	if got == nil || got.ID != buildID1 {
		t.Errorf("build = %+v, want %s", got, buildID1)
	}
}

func TestOverlayBuildIsTheModelSourceWhenTheEngineSaidNothing(t *testing.T) {
	got := overlayBuild(nil, hfModel(buildRev, ""))
	if got == nil || got.ID != buildIDRev {
		t.Errorf("build = %+v", got)
	}
}

func TestOverlayBuildNeverOverridesAReportedRepository(t *testing.T) {
	reported := vllmBuild(declaredModel{}, buildOther)
	got := overlayBuild(reported, hfModel(buildRev, buildQuant))
	if got.Repo != buildOther || got.Revision != "" {
		t.Errorf("build = %+v, want the reported repository alone", got)
	}
}

func TestOverlayBuildLeavesAModelWithoutASourceAlone(t *testing.T) {
	b := vllmBuild(declaredModel{Repo: buildRepo, Revision: buildRev}, "")
	if got := overlayBuild(b, catModel("m", "served", nil)); got != b {
		t.Errorf("build = %+v, want it unchanged", got)
	}
	if got := overlayBuild(nil, catModel("m", "served", nil)); got != nil {
		t.Errorf("build = %+v, want none", got)
	}
}

func TestOverlayBuildKeepsTheDeclaredRevisionOverTheModels(t *testing.T) {
	b := vllmBuild(declaredModel{Repo: buildRepo, Revision: buildRev}, "")
	if got := overlayBuild(b, hfModel("ffffff0", "")); got.Revision != buildRev {
		t.Errorf("revision = %q, want the chart's %q", got.Revision, buildRev)
	}
}

func TestBuildCatalogCarriesTheBuildAndTheModelFillsIt(t *testing.T) {
	facts := []catalogFacts{{Name: "served", Present: true, Build: vllmBuild(declaredModel{}, buildRepo)}, {Name: "plainmodel", Present: true}}
	m := hfModel(buildRev, buildQuant)
	got := buildCatalog(catServerObj(aiv1alpha1.ServerTypeVLLM), facts, map[string]*aiv1alpha1.Model{"served": m})
	if e := catEntry(t, got, "served"); e.Build == nil || e.Build.ID != buildID1 {
		t.Errorf("served build = %+v", e.Build)
	}
	if e := catEntry(t, got, "plainmodel"); e.Build != nil {
		t.Errorf("a model with no declaration has build %+v, want none", e.Build)
	}
}

func TestVLLMFactsNameTheBuildFromTheAnnotationAndTheReportedRepository(t *testing.T) {
	annotation := `[{"name":"qwen3:14b","repo":"acme/model-awq","revision":"0123abc","quantization":"` + buildQuant + `"},{"name":"nodecl"}]`
	for _, tc := range []struct {
		root string
		want string
	}{
		{buildRepo, buildID1},
		{buildOther, "hf:other/model-awq@"},
		{"", buildID1},
	} {
		srv := vllmServing(t, candModel14, tc.root, false)
		svc := refService1(8000)
		svc.Annotations = map[string]string{AnnotationVLLMModels: annotation}
		cli := fake.NewClientBuilder().WithScheme(refScheme(t)).WithObjects(svc).Build()
		p := refServer()
		p.Status.VLLMServers = []aiv1alpha1.VLLMServer{{Model: candModel14, Endpoint: fmt.Sprintf(refEndpoint, 8000)}}
		r := &ModelServerReconciler{Client: cli}
		facts := r.vllmFacts(context.Background(), servedRoots{8000: srv}.client(), p, engine.Snapshot{})
		if len(facts) != 1 || facts[0].Build == nil || facts[0].Build.ID != tc.want {
			t.Errorf("root %q: facts = %+v, want build %s", tc.root, facts, tc.want)
		}
	}
}

func TestParseDeclaredModelsReadsTheBuildFields(t *testing.T) {
	got := parseDeclaredModels(`[{"name":"a","repo":"r/x","revision":"abc1234","quantization":"` + buildQuant + `"}]`)
	if d := got["a"]; d.Repo != "r/x" || d.Revision != "abc1234" || d.Quantization != buildQuant {
		t.Errorf("declared = %+v", d)
	}
}

func TestServerStatePublishesTheBuildOfEachModelThatHasOne(t *testing.T) {
	s := &aiv1alpha1.ModelServer{ObjectMeta: metav1.ObjectMeta{Name: "s"}, Spec: aiv1alpha1.ModelServerSpec{Type: aiv1alpha1.ServerTypeOllama}}
	if got := buildServerState(s).ModelBuilds; got != nil {
		t.Errorf("builds = %+v, want none for an empty catalog", got)
	}
	s.Status.Models = []aiv1alpha1.CatalogModel{
		{Name: "a", Build: &aiv1alpha1.ModelBuild{ID: buildID1, Repo: buildRepo}},
		{Name: "b"},
	}
	got := buildServerState(s).ModelBuilds
	if len(got) != 1 || got["a"].ID != buildID1 {
		t.Errorf("builds = %+v, want only a", got)
	}
}

func TestBuildIDIsNormalized(t *testing.T) {
	for _, tc := range []struct {
		name string
		b    aiv1alpha1.ModelBuild
		want string
	}{
		{"quantization case", aiv1alpha1.ModelBuild{Repo: buildRepo, Revision: buildRev, Quantization: "AWQ"}, buildID1},
		{"quantization whitespace", aiv1alpha1.ModelBuild{Repo: buildRepo, Revision: buildRev, Quantization: " awq "}, buildID1},
		{"repository case", aiv1alpha1.ModelBuild{Repo: "ACME/Model-AWQ", Revision: buildRev, Quantization: buildQuant}, buildID1},
		{"blank quantization is absent", aiv1alpha1.ModelBuild{Repo: buildRepo, Revision: buildRev, Quantization: "  "}, buildIDRev},
		{"absent quantization", aiv1alpha1.ModelBuild{Repo: buildRepo, Revision: buildRev}, buildIDRev},
		{"ollama tag keeps its case", aiv1alpha1.ModelBuild{Tag: "M:8B", Digest: buildSHA}, "ollama:M:8B@sha256:aa"},
		{"nothing", aiv1alpha1.ModelBuild{}, ""},
	} {
		if got := buildID(&tc.b); got != tc.want {
			t.Errorf("%s: id = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestTheSameWeightsGetOneIDWhetherReportedOrDeclared(t *testing.T) {
	declared := declaredModel{Repo: "Acme/Model-AWQ", Revision: buildRev, Quantization: "AWQ"}
	a := vllmBuild(declared, "acme/model-awq") // the server reports it in lower case
	b := vllmBuild(declared, "")               // the server is down: the declaration alone
	c := vllmBuild(declared, "Acme/Model-AWQ")
	if a.ID != b.ID || b.ID != c.ID || a.ID != buildID1 {
		t.Errorf("ids = %q, %q, %q, want one: %s", a.ID, b.ID, c.ID, buildID1)
	}
}

func TestVLLMFactsOfAServerThatDoesNotAnswerStillHaveTheDeclaredBuild(t *testing.T) {
	svc := refService1(8000)
	svc.Annotations = map[string]string{AnnotationVLLMModels: `[{"name":"qwen3:14b","repo":"acme/model-awq","revision":"0123abc"}]`}
	cli := fake.NewClientBuilder().WithScheme(refScheme(t)).WithObjects(svc).Build()
	p := refServer()
	p.Status.VLLMServers = []aiv1alpha1.VLLMServer{{Model: candModel14, Endpoint: fmt.Sprintf(refEndpoint, 8000)}}
	r := &ModelServerReconciler{Client: cli}
	facts := r.vllmFacts(context.Background(), servedRoots{}.client(), p, engine.Snapshot{})
	if len(facts) != 1 || facts[0].Present || facts[0].Build == nil || facts[0].Build.ID != buildIDRev {
		t.Errorf("facts = %+v, want the declared build on a model that is not answering", facts)
	}
}

func TestServedIndexKeepsTheFirstEntryAndAnUnlistedNameIsEmpty(t *testing.T) {
	idx := servedIndex([]vllm.ServedModel{{ID: "a", Root: "x/first"}, {ID: "a", Root: "x/second"}})
	if idx["a"].Root != "x/first" || idx["missing"].Root != "" {
		t.Errorf("index = %+v", idx)
	}
}
