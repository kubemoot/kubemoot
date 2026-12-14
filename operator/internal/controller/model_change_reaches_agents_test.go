package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"
)

const (
	changeModelOld = "qwen3:8b"
	changeModelNew = "phi4-mini:latest"
)

// modelChangeFixture is one Agent bound to one Model on one Ready server, reconciled once.
type modelChangeFixture struct {
	t     *testing.T
	cli   client.Client
	r     *AgentReconciler
	model types.NamespacedName
	req   ctrl.Request
}

func newModelChangeFixture(t *testing.T) *modelChangeFixture {
	t.Helper()
	scheme := gatewayScheme(t)
	agent := &kubemootv1alpha1.Agent{
		ObjectMeta: metav1.ObjectMeta{Name: "a1", Namespace: testNS1, Labels: map[string]string{labelCrew: "crew1"}},
		Spec:       kubemootv1alpha1.AgentSpec{Capabilities: []string{testReasoning}},
	}
	server := &kubemootv1alpha1.ModelServer{
		ObjectMeta: metav1.ObjectMeta{Name: "prov1", Namespace: testNS1},
		Spec:       kubemootv1alpha1.ModelServerSpec{Type: kubemootv1alpha1.ServerTypeOllama, Endpoint: "http://prov1:11434"},
		Status:     kubemootv1alpha1.ModelServerStatus{Ready: true},
	}
	model := &kubemootv1alpha1.Model{
		ObjectMeta: metav1.ObjectMeta{Name: "m1", Namespace: testNS1},
		Spec:       kubemootv1alpha1.ModelSpec{Model: changeModelOld, ServerRef: "prov1"},
		Status:     kubemootv1alpha1.ModelStatus{Ready: true},
	}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(agent, server, model).
		WithStatusSubresource(agent, server, model).Build()
	f := &modelChangeFixture{t: t, cli: cli, model: client.ObjectKeyFromObject(model),
		r:   &AgentReconciler{Client: cli, Scheme: scheme, ConfigCache: NewConfigCache()},
		req: ctrl.Request{NamespacedName: types.NamespacedName{Name: "a1", Namespace: testNS1}}}
	f.reconcile()
	return f
}

func (f *modelChangeFixture) reconcile() {
	f.t.Helper()
	if _, err := f.r.Reconcile(context.Background(), f.req); err != nil {
		f.t.Fatalf("reconcile: %v", err)
	}
}

// editModel applies a change to the Model's spec and, separately, its status, as the Model
// controller would write it after the edit.
func (f *modelChangeFixture) editModel(spec func(*kubemootv1alpha1.ModelSpec), status func(*kubemootv1alpha1.ModelStatus)) {
	f.t.Helper()
	m := &kubemootv1alpha1.Model{}
	if err := f.cli.Get(context.Background(), f.model, m); err != nil {
		f.t.Fatal(err)
	}
	if spec != nil {
		spec(&m.Spec)
		if err := f.cli.Update(context.Background(), m); err != nil {
			f.t.Fatal(err)
		}
	}
	if status != nil {
		status(&m.Status)
		if err := f.cli.Status().Update(context.Background(), m); err != nil {
			f.t.Fatal(err)
		}
	}
}

// boundModel is the model the Agent's policy ConfigMap binds the running agent to.
func (f *modelChangeFixture) boundModel() string {
	f.t.Helper()
	cm := &corev1.ConfigMap{}
	if err := f.cli.Get(context.Background(), types.NamespacedName{Name: "a1-policy", Namespace: testNS1}, cm); err != nil {
		f.t.Fatal(err)
	}
	var values map[string]string
	if err := json.Unmarshal([]byte(cm.Data[keyModelBinding]), &values); err != nil {
		f.t.Fatalf("binding %q: %v", cm.Data[keyModelBinding], err)
	}
	return values[envModelModel]
}

func TestModelEditReachesTheRunningAgent(t *testing.T) {
	f := newModelChangeFixture(t)
	if got := f.boundModel(); got != changeModelOld {
		t.Fatalf("first binding = %q, want %q", got, changeModelOld)
	}

	f.editModel(func(s *kubemootv1alpha1.ModelSpec) { s.Model = changeModelNew }, nil)
	f.reconcile()

	if got := f.boundModel(); got != changeModelNew {
		t.Errorf("after the Model was edited the agent is bound to %q, want %q", got, changeModelNew)
	}
}

func TestModelEditWaitsForTheNewModelAndThenReachesTheAgent(t *testing.T) {
	f := newModelChangeFixture(t)

	// The edit lands and the Model controller starts the pull: the new model is not ready.
	f.editModel(func(s *kubemootv1alpha1.ModelSpec) { s.Model = changeModelNew },
		func(s *kubemootv1alpha1.ModelStatus) { s.Ready = false; s.State = "Pulling" })
	f.reconcile()
	if got := f.boundModel(); got != changeModelOld {
		t.Errorf("while the new model pulls the agent keeps %q, got %q", changeModelOld, got)
	}

	// The pull finishes.
	f.editModel(nil, func(s *kubemootv1alpha1.ModelStatus) { s.Ready = true; s.State = "Available" })
	f.reconcile()
	if got := f.boundModel(); got != changeModelNew {
		t.Errorf("once the new model is ready the agent is bound to %q, want %q", got, changeModelNew)
	}
}

// catalogFixture is an Agent of a crew with no Models of its own, so it selects from the
// catalog of a Ready server that lists the given models, each present.
func newCatalogFixture(t *testing.T, models ...string) (*modelChangeFixture, *kubemootv1alpha1.ModelServer) {
	t.Helper()
	scheme := gatewayScheme(t)
	agent := &kubemootv1alpha1.Agent{
		ObjectMeta: metav1.ObjectMeta{Name: "a1", Namespace: testNS1, Labels: map[string]string{labelCrew: "crew1"}},
		Spec:       kubemootv1alpha1.AgentSpec{Capabilities: []string{testReasoning}},
	}
	server := &kubemootv1alpha1.ModelServer{
		ObjectMeta: metav1.ObjectMeta{Name: "prov1", Namespace: testNS1},
		Spec:       kubemootv1alpha1.ModelServerSpec{Type: kubemootv1alpha1.ServerTypeOllama, Endpoint: "http://prov1:11434"},
		Status:     kubemootv1alpha1.ModelServerStatus{Ready: true, Models: catalogOf(models...)},
	}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(agent, server).
		WithStatusSubresource(agent, server).Build()
	f := &modelChangeFixture{t: t, cli: cli,
		r:   &AgentReconciler{Client: cli, Scheme: scheme, ConfigCache: NewConfigCache()},
		req: ctrl.Request{NamespacedName: types.NamespacedName{Name: "a1", Namespace: testNS1}}}
	f.reconcile()
	return f, server
}

func catalogOf(models ...string) []kubemootv1alpha1.CatalogModel {
	out := make([]kubemootv1alpha1.CatalogModel, 0, len(models))
	for _, m := range models {
		out = append(out, kubemootv1alpha1.CatalogModel{Name: m, Present: true, Source: kubemootv1alpha1.CatalogSourceNone})
	}
	return out
}

func TestCatalogChangeReachesTheRunningAgent(t *testing.T) {
	f, server := newCatalogFixture(t, changeModelOld)
	if got := f.boundModel(); got != changeModelOld {
		t.Fatalf("first binding = %q, want %q", got, changeModelOld)
	}

	// The old model leaves the catalog (the Model that declared it was deleted or disabled).
	got := &kubemootv1alpha1.ModelServer{}
	if err := f.cli.Get(context.Background(), client.ObjectKeyFromObject(server), got); err != nil {
		t.Fatal(err)
	}
	got.Status.Models = catalogOf(changeModelNew)
	if err := f.cli.Status().Update(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	f.reconcile()

	if b := f.boundModel(); b != changeModelNew {
		t.Errorf("after the catalog changed the agent is bound to %q, want %q", b, changeModelNew)
	}
}

// A Model written without a tag (phi4-mini) is the model Ollama lists as phi4-mini:latest.
// Before, the reconciler pulled it, never found the listed name, and stayed Pulling.
func TestUntaggedModelFindsItsDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case testPathAPITags:
			_, _ = w.Write([]byte(`{"models":[{"name":"phi4-mini:latest","size":1}]}`))
		case "/api/ps":
			_, _ = w.Write([]byte(`{"models":[{"name":"phi4-mini:latest"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	r := &ModelReconciler{}
	ctx := context.Background()

	for _, name := range []string{"phi4-mini", "phi4-mini:latest"} {
		if info, err := r.getOllamaModelInfo(ctx, srv.Client(), srv.URL, name); err != nil || info == nil {
			t.Errorf("getOllamaModelInfo(%q) = %v, %v: the download must be found", name, info, err)
		}
		if ok, err := r.isModelLoaded(ctx, srv.Client(), srv.URL, name); err != nil || !ok {
			t.Errorf("isModelLoaded(%q) = %v, %v: the loaded model must be found", name, ok, err)
		}
	}
	if info, _ := r.getOllamaModelInfo(ctx, srv.Client(), srv.URL, "phi4"); info != nil {
		t.Errorf("phi4 is not phi4-mini:latest, got %+v", info)
	}
	if info, _ := r.getOllamaModelInfo(ctx, srv.Client(), srv.URL, "phi4-mini:q4"); info != nil {
		t.Errorf("a different tag is a different model, got %+v", info)
	}
}

func TestUntaggedModelJoinsTheCatalogEntryOllamaListsForIt(t *testing.T) {
	server := catServerObj(kubemootv1alpha1.ServerTypeOllama)
	m := &kubemootv1alpha1.Model{Spec: kubemootv1alpha1.ModelSpec{Model: "phi4-mini", ContextLength: 8192}}
	facts := []catalogFacts{{Name: "phi4-mini:latest", Present: true, Source: kubemootv1alpha1.CatalogSourceNone}}

	got := buildCatalog(server, facts, map[string]*kubemootv1alpha1.Model{"phi4-mini": m})

	if len(got) != 1 || got[0].Name != "phi4-mini:latest" || !got[0].Present || got[0].ContextLength != 8192 {
		t.Errorf("entries = %+v, want one present phi4-mini:latest carrying the Model's context", got)
	}
}

func TestUntaggedModelNotYetDownloadedIsListedOnceAsWritten(t *testing.T) {
	server := catServerObj(kubemootv1alpha1.ServerTypeOllama)
	m := &kubemootv1alpha1.Model{Spec: kubemootv1alpha1.ModelSpec{Model: "phi4-mini"}}

	got := buildCatalog(server, nil, map[string]*kubemootv1alpha1.Model{"phi4-mini": m})

	if len(got) != 1 || got[0].Present {
		t.Errorf("entries = %+v, want one entry that is not present yet", got)
	}
}

func TestVLLMModelNamesAreNeverTagged(t *testing.T) {
	server := catServerObj(kubemootv1alpha1.ServerTypeVLLM)
	m := &kubemootv1alpha1.Model{Spec: kubemootv1alpha1.ModelSpec{Model: "Qwen/Qwen3-8B"}}
	facts := []catalogFacts{{Name: "Qwen/Qwen3-8B", Present: true, Source: kubemootv1alpha1.CatalogSourceNone}}

	got := buildCatalog(server, facts, map[string]*kubemootv1alpha1.Model{"Qwen/Qwen3-8B": m})

	if len(got) != 1 || got[0].Name != "Qwen/Qwen3-8B" || got[0].ModelRef == "" {
		t.Errorf("entries = %+v, a served name keeps its spelling and joins its Model", got)
	}
}

func TestModelWrittenExactlyAsListedWinsOverASpellingOfIt(t *testing.T) {
	server := catServerObj(kubemootv1alpha1.ServerTypeOllama)
	exact := &kubemootv1alpha1.Model{Spec: kubemootv1alpha1.ModelSpec{Model: "phi4-mini:latest", ContextLength: 1000}}
	bare := &kubemootv1alpha1.Model{Spec: kubemootv1alpha1.ModelSpec{Model: "phi4-mini", ContextLength: 2000}}
	facts := []catalogFacts{{Name: "phi4-mini:latest", Present: true, Source: kubemootv1alpha1.CatalogSourceNone}}
	for range 20 { // map order must not decide
		got := buildCatalog(server, facts, map[string]*kubemootv1alpha1.Model{"phi4-mini": bare, "phi4-mini:latest": exact})
		if len(got) != 1 || got[0].ContextLength != 1000 {
			t.Fatalf("entries = %+v, want the Model written as listed", got)
		}
	}
}

// The watch on Models: an edit to a Model's spec passes the predicate and the mapper enqueues
// the Agents of the Model's namespace, and no Agent of another namespace.
func TestEditedModelEnqueuesTheAgentsThatUseIt(t *testing.T) {
	scheme := gatewayScheme(t)
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		mkAgent("a1", testNS1, "crew1"), mkAgent("a2", testNS1, "crew1"), mkAgent("b1", "elsewhere", "crew2"),
	).Build()
	before := mkModel("m1", testNS1)
	after := before.DeepCopy()
	after.Spec.Model = changeModelNew

	if !modelBindingChanged().Update(event.UpdateEvent{ObjectOld: before, ObjectNew: after}) {
		t.Fatal("an edit to the Model's spec must pass the watch predicate")
	}
	reqs := namespaceAgentRequests[*kubemootv1alpha1.Model](context.Background(), cli, "Model", after)

	got := map[string]bool{}
	for _, r := range reqs {
		got[r.Namespace+"/"+r.Name] = true
	}
	if len(got) != 2 || !got[testNS1+"/a1"] || !got[testNS1+"/a2"] {
		t.Errorf("enqueued %v, want the two agents of %s only", reqs, testNS1)
	}
}
