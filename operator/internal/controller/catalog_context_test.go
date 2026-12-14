package controller

import (
	"testing"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/engine/ollama"
)

const (
	ctxBase    = "qwen3:8b"
	ctxDerived = "qwen3:8b-kubemoot"
	ctxNative  = 40960
)

func ollamaFact(name string, native, numCtx int, parent string) catalogFacts {
	return catalogFacts{Name: name, Present: true, ContextLength: native, NumCtx: numCtx, Parent: parent,
		ServedAtServerWindow: true, Source: aiv1alpha1.CatalogSourceNone}
}

func serverWithContext(window int) *aiv1alpha1.ModelServer {
	s := catServerObj(aiv1alpha1.ServerTypeOllama)
	if window > 0 {
		s.Status.Capacity = &aiv1alpha1.DiscoveredCapacity{ContextLength: window}
	}
	return s
}

func TestServedContextOrder(t *testing.T) {
	for _, tc := range []struct {
		name   string
		server *aiv1alpha1.ModelServer
		fact   catalogFacts
		want   int
	}{
		{"no setting anywhere: Ollama's default, not the native window", serverWithContext(0), ollamaFact(ctxBase, ctxNative, 0, ""), ollamaDefaultContext},
		{"the server's OLLAMA_CONTEXT_LENGTH", serverWithContext(16384), ollamaFact(ctxBase, ctxNative, 0, ""), 16384},
		{"the model's own num_ctx beats the server's", serverWithContext(16384), ollamaFact(ctxBase, ctxNative, 8192, ""), 8192},
		{"never more than the native window", serverWithContext(131072), ollamaFact(ctxBase, ctxNative, 0, ""), ctxNative},
		{"a num_ctx above native is capped to native", serverWithContext(0), ollamaFact(ctxBase, ctxNative, 100000, ""), ctxNative},
		{"a native window unknown does not cap", serverWithContext(0), ollamaFact(ctxBase, 0, 0, ""), ollamaDefaultContext},
		{"a nil server falls to the default", nil, ollamaFact(ctxBase, ctxNative, 0, ""), ollamaDefaultContext},
		{"an engine that serves the native window states it", serverWithContext(0), catalogFacts{Name: "m", ContextLength: 32768}, 32768},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := servedContext(tc.server, tc.fact); got != tc.want {
				t.Errorf("servedContext = %d, want %d", got, tc.want)
			}
		})
	}
}

// The catalog never states a larger context than the server serves: whatever the
// settings, an Ollama entry is at most the server's window (or its default when none
// is set) and at most the native window.
func TestCatalogNeverStatesMoreThanTheServerServes(t *testing.T) {
	for _, window := range []int{0, 2048, 4096, 8192, 32768, 131072} {
		for _, numCtx := range []int{0, 1024, 8192, 262144} {
			server := serverWithContext(window)
			got := buildCatalog(server, []catalogFacts{ollamaFact(ctxBase, ctxNative, numCtx, "")}, nil)[0].ContextLength
			served := numCtx
			if served == 0 {
				served = window
			}
			if served == 0 {
				served = ollamaDefaultContext
			}
			if got > served || got > ctxNative {
				t.Errorf("window %d numCtx %d: catalog states %d, server serves %d (native %d)", window, numCtx, got, served, ctxNative)
			}
		}
	}
}

func TestBuildCatalogDiscoveredOllamaModelStatesTheServedWindow(t *testing.T) {
	got := buildCatalog(serverWithContext(0), []catalogFacts{ollamaFact(ctxBase, ctxNative, 0, "")}, nil)
	if len(got) != 1 || got[0].ContextLength != ollamaDefaultContext {
		t.Fatalf("entries = %+v, want the Ollama default window", got)
	}
	if got[0].Labels[aiv1alpha1.LabelContextTokens] != "4096" {
		t.Errorf("context label = %q, want 4096", got[0].Labels[aiv1alpha1.LabelContextTokens])
	}
}

func TestBuildCatalogModelObjectContextStillWins(t *testing.T) {
	m := &aiv1alpha1.Model{}
	m.Spec.ContextLength = 12000
	got := buildCatalog(serverWithContext(0), []catalogFacts{ollamaFact(ctxBase, ctxNative, 0, "")},
		map[string]*aiv1alpha1.Model{ctxBase: m})
	if got[0].ContextLength != 12000 {
		t.Errorf("context = %d, the Model's declared contextLength must win", got[0].ContextLength)
	}
}

func entryNames(entries []aiv1alpha1.CatalogModel) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name)
	}
	return out
}

func TestDerivedCopyWithDeclaredContextHidesItsParent(t *testing.T) {
	facts := []catalogFacts{ollamaFact(ctxBase, ctxNative, 0, ""), ollamaFact(ctxDerived, ctxNative, 8192, ctxBase)}
	got := buildCatalog(serverWithContext(0), facts, nil)
	if len(got) != 1 || got[0].Name != ctxDerived || got[0].ContextLength != 8192 {
		t.Fatalf("entries = %v, want only the derived copy at 8192", entryNames(got))
	}
}

func TestDerivedCopyHidesItsParentWithOrWithoutLatest(t *testing.T) {
	facts := []catalogFacts{ollamaFact("phi4-mini:latest", ctxNative, 0, ""), ollamaFact("phi4-mini-big", ctxNative, 8192, "phi4-mini")}
	if got := buildCatalog(serverWithContext(0), facts, nil); len(got) != 1 || got[0].Name != "phi4-mini-big" {
		t.Errorf("entries = %v, want the parent hidden despite the implicit :latest", entryNames(got))
	}
}

func TestDerivedCopyWithADeclaringModelObjectHidesItsParent(t *testing.T) {
	m := &aiv1alpha1.Model{}
	m.Spec.ContextLength = 16384
	facts := []catalogFacts{ollamaFact(ctxBase, ctxNative, 0, ""), ollamaFact(ctxDerived, ctxNative, 0, ctxBase)}
	got := buildCatalog(serverWithContext(0), facts, map[string]*aiv1alpha1.Model{ctxDerived: m})
	if len(got) != 1 || got[0].Name != ctxDerived {
		t.Errorf("entries = %v, want only the copy a Model declares", entryNames(got))
	}
}

func TestDerivedCopyWithoutADeclaredContextKeepsItsParent(t *testing.T) {
	facts := []catalogFacts{ollamaFact(ctxBase, ctxNative, 0, ""), ollamaFact(ctxDerived, ctxNative, 0, ctxBase)}
	if got := buildCatalog(serverWithContext(0), facts, nil); len(got) != 2 {
		t.Errorf("entries = %v, a copy that sets no context replaces nothing", entryNames(got))
	}
}

func TestParentThatIsNotDiscoveredHidesNothingAndDoesNotAppear(t *testing.T) {
	facts := []catalogFacts{ollamaFact(ctxDerived, ctxNative, 8192, "removed-parent")}
	if got := buildCatalog(serverWithContext(0), facts, nil); len(got) != 1 || got[0].Name != ctxDerived {
		t.Errorf("entries = %v, a parent no longer on the server is not listed", entryNames(got))
	}
}

func TestParentReturnsWhenTheCopyGoes(t *testing.T) {
	both := []catalogFacts{ollamaFact(ctxBase, ctxNative, 0, ""), ollamaFact(ctxDerived, ctxNative, 8192, ctxBase)}
	if got := buildCatalog(serverWithContext(0), both, nil); len(got) != 1 {
		t.Fatalf("entries = %v", entryNames(got))
	}
	if got := buildCatalog(serverWithContext(0), both[:1], nil); len(got) != 1 || got[0].Name != ctxBase {
		t.Errorf("entries = %v, the parent must return when the copy is removed", entryNames(got))
	}
}

func TestACopyThatIsItsOwnParentHidesNothing(t *testing.T) {
	facts := []catalogFacts{ollamaFact(ctxBase, ctxNative, 8192, ctxBase)}
	if got := buildCatalog(serverWithContext(0), facts, nil); len(got) != 1 {
		t.Errorf("entries = %v", entryNames(got))
	}
}

func TestFactsFromOllamaCarryTheServedWindowInputs(t *testing.T) {
	tag := ollama.ModelInfo{Name: ctxDerived}
	f := factsFromOllama(tag, ollama.ShowInfo{ContextLength: ctxNative, NumCtx: 8192, ParentModel: ctxBase}, true)
	if !f.ServedAtServerWindow || f.NumCtx != 8192 || f.Parent != ctxBase || f.ContextLength != ctxNative {
		t.Errorf("facts = %+v", f)
	}
	if f := factsFromOllama(tag, ollama.ShowInfo{}, false); !f.ServedAtServerWindow || f.NumCtx != 0 {
		t.Errorf("a model whose /api/show failed is still served at the server's window: %+v", f)
	}
}

func TestParentWithItsOwnModelObjectIsNotHidden(t *testing.T) {
	facts := []catalogFacts{ollamaFact(ctxBase, ctxNative, 0, ""), ollamaFact(ctxDerived, ctxNative, 8192, ctxBase)}
	got := buildCatalog(serverWithContext(0), facts, map[string]*aiv1alpha1.Model{ctxBase: {}})
	if len(got) != 2 {
		t.Errorf("entries = %v, a parent a Model names explicitly must stay", entryNames(got))
	}
}

func TestUntaggedModelObjectOnTheParentKeepsItAlongsideADerivedCopy(t *testing.T) {
	facts := []catalogFacts{ollamaFact("phi4-mini:latest", ctxNative, 0, ""), ollamaFact("phi4-mini-big", ctxNative, 8192, "phi4-mini")}
	models := map[string]*aiv1alpha1.Model{"phi4-mini": {}} // written without a tag, listed as phi4-mini:latest
	got := buildCatalog(serverWithContext(0), facts, models)
	if len(got) != 2 {
		t.Errorf("entries = %v, the parent's Model object names it, so it stays", entryNames(got))
	}
}
