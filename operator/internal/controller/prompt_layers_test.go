package controller

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/promptlayers"
)

const (
	layerNS      = "moot-ns"
	layerAgent   = "writer"
	ratifyBase   = "---\nuse: turn\n---\nbase ratify"
	ratifyCrew   = "---\nuse: turn\n---\ncrew ratify"
	promptFileMD = "ratify.md"
)

func layered(ns, name, layer, file, content string) *kubemootv1alpha1.PromptModule {
	pm := module(ns, name, 10, content)
	pm.Spec.File = file
	pm.Labels = map[string]string{labelLayer: layer}
	return pm
}

func layerReconciler(t *testing.T, objs ...client.Object) *AgentReconciler {
	t.Helper()
	t.Setenv("OPERATOR_NAMESPACE", testOpNS)
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	b := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).WithStatusSubresource(&kubemootv1alpha1.Agent{})
	return &AgentReconciler{Client: b.Build(), Scheme: scheme}
}

func layerAgentObj(refs ...string) *kubemootv1alpha1.Agent {
	a := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: layerAgent, Namespace: layerNS}}
	a.Spec.PromptRefs = refs
	return a
}

func TestLayersMergeAcrossNamespacesAndLabels(t *testing.T) {
	agent := layerAgentObj("crew-persona")
	r := layerReconciler(t, agent,
		layered(testOpNS, "base-ratify", "base", promptFileMD, ratifyBase),
		layered(testOpNS, "base-other-ns", "moot", "ignored.md", "a moot module in the operator namespace is not the agent's"),
		layered(layerNS, "moot-rules", "moot", "moot.md", "moot rules"),
		layered(layerNS, "crew-persona", "", "persona.md", "crew persona"),
		layered(layerNS, "other-agent-only", "agent", "other.md", "for another agent"),
		withAgentLabel(layered(layerNS, "writer-only", "agent", "writer.md", "for the writer"), layerAgent),
		withAgentLabel(layered(layerNS, "other-agent", "agent", "other.md", "for the other"), "other"),
	)
	got, err := r.assemblePolicyPrompts(context.Background(), agent)
	if err != nil {
		t.Fatal(err)
	}
	if want := "moot rules\n\ncrew persona\n\nfor the writer"; got[keySystemTxt] != want {
		t.Fatalf("system.txt = %q, want %q", got[keySystemTxt], want)
	}
	if got[promptFileMD] != "base ratify" {
		t.Fatalf("the base turn file is written under its own key: %v", got)
	}
}

func withAgentLabel(pm *kubemootv1alpha1.PromptModule, agent string) *kubemootv1alpha1.PromptModule {
	pm.Labels[labelAgent] = agent
	return pm
}

func TestACrewFileReplacesTheBaseFileOfTheSameName(t *testing.T) {
	agent := layerAgentObj("my-ratify")
	r := layerReconciler(t, agent,
		layered(testOpNS, "base-ratify", "base", promptFileMD, ratifyBase),
		layered(layerNS, "my-ratify", "crew", promptFileMD, ratifyCrew))
	got, err := r.assemblePolicyPrompts(context.Background(), agent)
	if err != nil || got[promptFileMD] != "crew ratify" {
		t.Fatalf("got %v, err %v", got, err)
	}
	if !strings.Contains(got[promptlayers.LayersKey], `"module":"my-ratify"`) {
		t.Fatalf("layers.json = %s", got[promptlayers.LayersKey])
	}
}

func TestTwoModulesOfOneLayerGivingOneFileFail(t *testing.T) {
	agent := layerAgentObj("one", "two")
	r := layerReconciler(t, agent,
		layered(layerNS, "one", "crew", promptFileMD, ratifyCrew), layered(layerNS, "two", "crew", promptFileMD, ratifyCrew))
	if _, err := r.assemblePolicyPrompts(context.Background(), agent); err == nil {
		t.Fatal("a duplicate in one layer must fail, not pick one")
	}
	if err := r.syncBasePromptCondition(context.Background(), agent); err != nil {
		t.Fatal(err)
	}
	c := meta.FindStatusCondition(agent.Status.Conditions, ConditionBasePromptFiles)
	if c == nil || c.Reason != "PromptLayersInvalid" {
		t.Fatalf("condition = %+v", c)
	}
}

func TestEveryPromptFileIsInThePodHash(t *testing.T) {
	agent := layerAgentObj()
	base := layered(testOpNS, "base-ratify", "base", promptFileMD, ratifyBase)
	r := layerReconciler(t, agent, base)
	hash := func() string {
		got, err := r.assemblePolicyPrompts(context.Background(), agent)
		if err != nil {
			t.Fatal(err)
		}
		return promptHashOf(got)
	}
	before := hash()
	if hash() != before {
		t.Fatal("the hash must be stable")
	}
	base.Spec.Content = "---\nuse: turn\n---\nbase ratify, edited"
	if err := r.Update(context.Background(), base); err != nil {
		t.Fatal(err)
	}
	if hash() == before {
		t.Fatal("editing a turn file must change the hash, which rolls the pod")
	}
}

func TestAMissingBaseFileIsACondition(t *testing.T) {
	agent := layerAgentObj()
	r := layerReconciler(t, agent)
	ctx := context.Background()
	if err := r.syncBasePromptCondition(ctx, agent); err != nil {
		t.Fatal(err)
	}
	c := meta.FindStatusCondition(agent.Status.Conditions, ConditionBasePromptFiles)
	if c == nil || c.Reason != reasonBaseFileMissing || !strings.Contains(c.Message, "ratify.md") {
		t.Fatalf("condition = %+v", c)
	}
	for _, f := range requiredBaseFiles {
		use := "turn"
		if strings.HasSuffix(f, ".json") {
			use = "schema"
		}
		pm := layered(testOpNS, "b-"+strings.ReplaceAll(f, ".", "-"), "base", f, "x")
		pm.Spec.Use = use
		if err := r.Create(ctx, pm); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.syncBasePromptCondition(ctx, agent); err != nil {
		t.Fatal(err)
	}
	if meta.FindStatusCondition(agent.Status.Conditions, ConditionBasePromptFiles) != nil {
		t.Error("the condition must clear once every file is in some layer")
	}
}

func TestLegacyModulesAreUnchanged(t *testing.T) {
	agent := layerAgentObj("b", "a")
	r := layerReconciler(t, agent, module(layerNS, "a", 20, "A"), module(layerNS, "b", 10, "B"))
	got, err := r.assemblePolicyPrompts(context.Background(), agent)
	if err != nil || got[keySystemTxt] != "B\n\nA" {
		t.Fatalf("got %q, err %v", got[keySystemTxt], err)
	}
}

func TestPropagationFollowsTheLayer(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", testOpNS)
	mine, other := layerAgentObj(), layerAgentObj()
	other.Name, other.Namespace = "elsewhere", "other-ns"
	cases := map[string]struct {
		pm   *kubemootv1alpha1.PromptModule
		want int
	}{
		"base reaches every namespace":  {layered(testOpNS, "b", "base", promptFileMD, "x"), 2},
		"moot reaches its namespace":    {layered(layerNS, "m", "moot", "m.md", "x"), 1},
		"agent reaches the named agent": {withAgentLabel(layered(layerNS, "a", "agent", "a.md", "x"), layerAgent), 1},
		"agent naming nobody here":      {withAgentLabel(layered(layerNS, "a", "agent", "a.md", "x"), "nobody"), 0},
		"unlabelled and unreferenced":   {module(layerNS, "free", 1, "x"), 0},
	}
	for name, c := range cases {
		r := layerReconciler(t, mine.DeepCopy(), other.DeepCopy())
		if got := len(mapPromptModuleToAgentRequests(context.Background(), r.Client, c.pm)); got != c.want {
			t.Errorf("%s: %d requests, want %d", name, got, c.want)
		}
	}
}

// The files the runtime requires, and the system files that join every prompt, are the files the chart ships as the base layer.
func TestRequiredBaseFilesAreTheChartFiles(t *testing.T) {
	entries, err := os.ReadDir("../../chart/kubemoot-operator/prompts/kubemoot")
	if err != nil {
		t.Fatal(err)
	}
	shipped := make([]string, 0, len(entries))
	for _, e := range entries {
		shipped = append(shipped, e.Name())
	}
	want := append(slices.Clone(requiredBaseFiles), systemBaseFiles...)
	slices.Sort(want)
	slices.Sort(shipped)
	if !slices.Equal(want, shipped) {
		t.Fatalf("requiredBaseFiles = %v\nchart ships        = %v", want, shipped)
	}
}

// Every shipped file reads: its frontmatter parses, and it declares each placeholder its text
// uses and holds each marker it declares, so the webhook can compare an override with it.
func TestShippedBaseFilesDeclareWhatTheyUse(t *testing.T) {
	for _, name := range requiredBaseFiles {
		f := resolveShipped(t, name)
		for _, problem := range declarationProblems(f) {
			t.Errorf("%s: %s", name, problem)
		}
	}
}

func resolveShipped(t *testing.T, name string) promptlayers.File {
	t.Helper()
	raw, err := os.ReadFile("../../chart/kubemoot-operator/prompts/kubemoot/" + name)
	if err != nil {
		t.Fatal(err)
	}
	use := ""
	if strings.HasSuffix(name, ".json") {
		use = "schema"
	}
	f, err := promptlayers.Module{Name: name, File: name, Use: use, Content: string(raw)}.Resolve()
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return f
}

func declarationProblems(f promptlayers.File) []string {
	placeholder := regexp.MustCompile(`\$\{([A-Za-z][A-Za-z0-9_.]*)\}`)
	var problems []string
	for _, m := range placeholder.FindAllStringSubmatch(f.Body, -1) {
		if !slices.Contains(f.Meta.Placeholders, m[1]) {
			problems = append(problems, "uses ${"+m[1]+"} and does not declare it")
		}
	}
	for _, m := range f.Meta.Marker {
		if !strings.Contains(f.Body, m) {
			problems = append(problems, "declares the marker "+m+" and does not contain it")
		}
	}
	return problems
}

// One module of a Moot that cannot replace a base file is left out and named in a condition; the
// agent's other modules merge and the reconcile does not fail.
func TestARejectedOverrideIsAConditionAndTheRestMerge(t *testing.T) {
	agent := layerAgentObj("persona")
	baseRatify := "---\nuse: turn\nplaceholders: [asker]\nmarker: [\"[RATIFY]\"]\n---\n[RATIFY] ${asker} base"
	r := layerReconciler(t, agent,
		layered(testOpNS, "base-ratify", "base", promptFileMD, baseRatify),
		layered(layerNS, "bad-moot", "moot", promptFileMD, "---\nuse: turn\n---\nno marker, no placeholder"),
		layered(layerNS, "persona", "", "persona.md", "the persona"))
	ctx := context.Background()
	got, err := r.assemblePolicyPrompts(ctx, agent)
	if err != nil || got[keySystemTxt] != "the persona" || !strings.HasSuffix(got[promptFileMD], "base") {
		t.Fatalf("got %v, err %v", got, err)
	}
	if err := r.syncBasePromptCondition(ctx, agent); err != nil {
		t.Fatal(err)
	}
	c := meta.FindStatusCondition(agent.Status.Conditions, ConditionPromptOverrideRejected)
	if c == nil || c.Reason != reasonModuleRejected || !strings.Contains(c.Message, "bad-moot") {
		t.Fatalf("condition = %+v", c)
	}
	clearRejected(t, r, agent)
}

func clearRejected(t *testing.T, r *AgentReconciler, agent *kubemootv1alpha1.Agent) {
	t.Helper()
	ctx := context.Background()
	if err := r.Delete(ctx, layered(layerNS, "bad-moot", "moot", promptFileMD, "")); err != nil {
		t.Fatal(err)
	}
	if err := r.syncBasePromptCondition(ctx, agent); err != nil {
		t.Fatal(err)
	}
	if meta.FindStatusCondition(agent.Status.Conditions, ConditionPromptOverrideRejected) != nil {
		t.Error("the condition must clear once the module is gone")
	}
}
