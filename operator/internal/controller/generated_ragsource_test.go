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
	"errors"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

const (
	staleModelName     = "nomic-embed-text"
	resumeTestHash     = "h1"
	registryTypeCustom = "custom"
	registryURL        = "http://r"
	personModel        = "house-embed"
	genNS              = "crew-gen"
)

// writeCounter counts the patches and updates a client is asked to make.
type writeCounter struct{ writes int }

func (w *writeCounter) funcs() interceptor.Funcs {
	return interceptor.Funcs{
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, p client.Patch, opts ...client.PatchOption) error {
			w.writes++
			return c.Patch(ctx, obj, p, opts...)
		},
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			w.writes++
			return c.Update(ctx, obj, opts...)
		},
	}
}

func configWithDefault(model string) *ConfigCache {
	cc := NewConfigCache()
	cc.Update(&kubemootv1alpha1.KubemootConfig{
		ObjectMeta: metav1.ObjectMeta{Name: DefaultKubemootConfigName},
		Spec: kubemootv1alpha1.KubemootConfigSpec{
			Defaults:    kubemootv1alpha1.DefaultConfig{EmbeddingModel: model},
			VectorStore: &kubemootv1alpha1.VectorStoreSettings{Endpoint: "pg.db:5432/vectors"},
		},
	})
	return cc
}

func getRAG(t *testing.T, c client.Client, ns, name string) *kubemootv1alpha1.RAGSource {
	t.Helper()
	rs := &kubemootv1alpha1.RAGSource{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: name}, rs); err != nil {
		t.Fatal(err)
	}
	return rs
}

// ---- the tool index of an MCPServer ----

func toolIndexedServer() *kubemootv1alpha1.MCPServer {
	return &kubemootv1alpha1.MCPServer{
		ObjectMeta: metav1.ObjectMeta{Name: "gen-server", Namespace: genNS, UID: types.UID("s1")},
		Spec:       kubemootv1alpha1.MCPServerSpec{Port: 3000},
	}
}

func TestAChangedDefaultUpdatesAnExistingMCPServerToolIndex(t *testing.T) {
	srv := toolIndexedServer()
	cc := configWithDefault(staleModelName)
	var w writeCounter
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithInterceptorFuncs(w.funcs()).Build()
	r := &MCPServerReconciler{Client: cl, Scheme: gatewayScheme(t), ConfigCache: cc}
	ctx := context.Background()
	if err := r.ensureToolIndexed(ctx, srv); err != nil {
		t.Fatal(err)
	}
	name := boundedName(srv.Name + "-tools")
	if got := getRAG(t, cl, genNS, name).Spec.EmbeddingModelRef; got != staleModelName {
		t.Fatalf("created with %q", got)
	}
	// Something else sets a field the generator does not own; the update must leave it.
	rs := getRAG(t, cl, genNS, name)
	rs.Spec.Rerank = &kubemootv1alpha1.RerankConfig{ModelRef: "r"}
	if err := cl.Update(ctx, rs); err != nil {
		t.Fatal(err)
	}

	r.ConfigCache = configWithDefault(testNomicEmbed)
	if err := r.ensureToolIndexed(ctx, srv); err != nil {
		t.Fatal(err)
	}
	got := getRAG(t, cl, genNS, name)
	if got.Spec.EmbeddingModelRef != testNomicEmbed {
		t.Errorf("embeddingModelRef = %q, want it to follow the changed default %q", got.Spec.EmbeddingModelRef, testNomicEmbed)
	}
	if got.Spec.Rerank == nil || got.Spec.Rerank.ModelRef != "r" {
		t.Errorf("the update overwrote a field the generator does not own: %+v", got.Spec.Rerank)
	}
}

func TestAnUnchangedDefaultLeavesAnMCPServerToolIndexUntouched(t *testing.T) {
	srv := toolIndexedServer()
	var w writeCounter
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithInterceptorFuncs(w.funcs()).Build()
	r := &MCPServerReconciler{Client: cl, Scheme: gatewayScheme(t), ConfigCache: configWithDefault(testNomicEmbed)}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if err := r.ensureToolIndexed(ctx, srv); err != nil {
			t.Fatal(err)
		}
	}
	if w.writes != 0 {
		t.Errorf("%d writes to an unchanged tool index, want none", w.writes)
	}
}

// ---- the tool index of an MCPGateway ----

func TestAChangedDefaultUpdatesAnExistingGatewayToolIndex(t *testing.T) {
	gw := toolIndexGateway("", "")
	var w writeCounter
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithInterceptorFuncs(w.funcs()).Build()
	r := &MCPGatewayReconciler{Client: cl, Scheme: gatewayScheme(t), ConfigCache: configWithDefault(staleModelName)}
	ctx := context.Background()
	if _, err := r.ensureToolIndexRAGSource(ctx, gw); err != nil {
		t.Fatal(err)
	}
	name := gw.Name + "-tools"
	if got := getRAG(t, cl, gwEmbedNS, name).Spec.EmbeddingModelRef; got != staleModelName {
		t.Fatalf("created with %q", got)
	}
	r.ConfigCache = configWithDefault(testNomicEmbed)
	if _, err := r.ensureToolIndexRAGSource(ctx, gw); err != nil {
		t.Fatal(err)
	}
	if got := getRAG(t, cl, gwEmbedNS, name).Spec.EmbeddingModelRef; got != testNomicEmbed {
		t.Errorf("embeddingModelRef = %q, want %q", got, testNomicEmbed)
	}
	w.writes = 0
	for i := 0; i < 3; i++ {
		if _, err := r.ensureToolIndexRAGSource(ctx, gw); err != nil {
			t.Fatal(err)
		}
	}
	if w.writes != 0 {
		t.Errorf("%d writes to an unchanged gateway tool index, want none", w.writes)
	}
}

// ---- the resume index of a crew ----

func genScope() crewscope.Scope {
	scope, err := crewscope.New(genNS, "x")
	if err != nil {
		panic(err)
	}
	return scope
}

func resumeSpecWith(model string) kubemootv1alpha1.RAGSourceSpec {
	return buildResumeRAGSourceSpec(genScope(), resumeTestHash, model)
}

func TestAChangedDefaultUpdatesAnExistingResumeRAGSourceAndAnUnchangedOneIsLeftAlone(t *testing.T) {
	scheme := agentReconcileScheme(t)
	coord := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: testCoord, Namespace: genNS, UID: types.UID("c1")}}
	var w writeCounter
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(coord).WithInterceptorFuncs(w.funcs()).Build()
	r := &AgentReconciler{Client: cl, Scheme: scheme}
	ctx := context.Background()
	if !r.createOrUpdateResumeRAGSource(ctx, coord, "crew-x-resumes", testCrewA, resumeSpecWith(staleModelName)) {
		t.Fatal("create failed")
	}
	rs := getRAG(t, cl, genNS, "crew-x-resumes")
	rs.Spec.QueryService = &kubemootv1alpha1.QueryServiceConfig{Replicas: 3} // a field the generator does not own
	if err := cl.Update(ctx, rs); err != nil {
		t.Fatal(err)
	}

	if !r.createOrUpdateResumeRAGSource(ctx, coord, "crew-x-resumes", testCrewA, resumeSpecWith(testNomicEmbed)) {
		t.Fatal("update failed")
	}
	got := getRAG(t, cl, genNS, "crew-x-resumes")
	if got.Spec.EmbeddingModelRef != testNomicEmbed {
		t.Errorf("embeddingModelRef = %q, want the changed default", got.Spec.EmbeddingModelRef)
	}
	if got.Spec.QueryService == nil || got.Spec.QueryService.Replicas != 3 {
		t.Errorf("the update overwrote a field the generator does not own: %+v", got.Spec.QueryService)
	}

	w.writes = 0
	for i := 0; i < 3; i++ {
		r.createOrUpdateResumeRAGSource(ctx, coord, "crew-x-resumes", testCrewA, resumeSpecWith(testNomicEmbed))
	}
	if w.writes != 0 {
		t.Errorf("%d writes to an unchanged resume RAGSource, want none", w.writes)
	}
}

func TestResumesAreNotSkippedWhenOnlyTheEmbeddingModelChanged(t *testing.T) {
	scope := genScope()
	spec := resumeSpecWith(staleModelName)
	cl := fake.NewClientBuilder().WithScheme(agentReconcileScheme(t)).WithObjects(&kubemootv1alpha1.RAGSource{
		ObjectMeta: metav1.ObjectMeta{Name: "crew-x-resumes", Namespace: genNS}, Spec: spec,
	}).Build()
	r := &AgentReconciler{Client: cl}
	// No NATS configured: the record check is skipped, so only the spec decides.
	if !r.resumesUnchanged(context.Background(), genNS, "crew-x-resumes", resumeTestHash, staleModelName, scope) {
		t.Error("the same hash and model must be unchanged")
	}
	if r.resumesUnchanged(context.Background(), genNS, "crew-x-resumes", resumeTestHash, testNomicEmbed, scope) {
		t.Error("a changed embedding model must not be skipped as unchanged")
	}
}

func TestTheResumeModelIsTheInstallationDefaultNotACopyOfAGeneratedRAGSource(t *testing.T) {
	coord := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: testCoord, Namespace: genNS}}
	generated := &kubemootv1alpha1.RAGSource{
		ObjectMeta: metav1.ObjectMeta{Name: "gen-server-tools", Namespace: genNS, Labels: map[string]string{labelManagedBy: managedByValue, labelComponent: componentToolIndex}},
		Spec: kubemootv1alpha1.RAGSourceSpec{
			Source:            kubemootv1alpha1.SourceConfig{Type: kubemootv1alpha1.RAGSourceTypeMCPRegistry},
			EmbeddingModelRef: staleModelName,
		},
	}
	cl := fake.NewClientBuilder().WithScheme(agentReconcileScheme(t)).WithObjects(generated).Build()
	r := &AgentReconciler{Client: cl, ConfigCache: configWithDefault(testNomicEmbed)}
	if got, ok := r.resumeEmbeddingModel(context.Background(), coord, testCrewA); !ok || got != testNomicEmbed {
		t.Errorf("got %q %v, want the installation default %q: a generated RAGSource's model is not copied", got, ok, testNomicEmbed)
	}
	// A RAGSource the operator manages for another reason (no generated component) is not skipped.
	managed := generated.DeepCopy()
	managed.Name, managed.Labels = "operator-managed-docs", map[string]string{labelManagedBy: managedByValue, labelComponent: npDocs}
	managed.Spec.EmbeddingModelRef = "managed-embed"
	cl3 := fake.NewClientBuilder().WithScheme(agentReconcileScheme(t)).WithObjects(generated, managed).Build()
	r3 := &AgentReconciler{Client: cl3, ConfigCache: configWithDefault(testNomicEmbed)}
	if got, _ := r3.resumeEmbeddingModel(context.Background(), coord, testCrewA); got != "managed-embed" {
		t.Errorf("got %q, want the model of the operator-managed, not generated, RAGSource", got)
	}
	// A RAGSource a person made is still the model the crew's own sources use.
	mine := generated.DeepCopy()
	mine.Name, mine.Labels, mine.Spec.EmbeddingModelRef = "crew-own-source", nil, personModel
	cl2 := fake.NewClientBuilder().WithScheme(agentReconcileScheme(t)).WithObjects(generated, mine).Build()
	r2 := &AgentReconciler{Client: cl2, ConfigCache: configWithDefault(testNomicEmbed)}
	if got, _ := r2.resumeEmbeddingModel(context.Background(), coord, testCrewA); got != personModel {
		t.Errorf("got %q, want the model of the crew's own RAGSource", got)
	}
}

// A new model makes the index build beside the serving one and switch over: the producer
// comparison the RAGSource controller already uses sees a different model.
func TestAChangedModelIsARebuildForTheExistingPath(t *testing.T) {
	serving := kubemootv1alpha1.IndexProvenance{Model: staleModelName, Server: "s", Dimensions: 768}
	want := kubemootv1alpha1.IndexProvenance{Model: testNomicEmbed, Server: "s", Dimensions: 768}
	if sameProducer(serving, want) || rebuildReason(serving, want) != rebuildForModel {
		t.Errorf("a different model must be a rebuild for the model, got %q", rebuildReason(serving, want))
	}
}

// With no RAGSource to copy and no KubemootConfig default cached the resume has no model; with a
// default it is that default, pinned to defaults.embeddingModel and not to a fixed name.
func TestTheResumeFallbackIsKubemootConfigDefaultsEmbeddingModel(t *testing.T) {
	coord := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: testCoord, Namespace: genNS}}
	cl := fake.NewClientBuilder().WithScheme(agentReconcileScheme(t)).Build()
	for _, model := range []string{testNomicEmbed, personModel} {
		r := &AgentReconciler{Client: cl, ConfigCache: configWithDefault(model)}
		if got, ok := r.resumeEmbeddingModel(context.Background(), coord, testCrewA); !ok || got != model {
			t.Errorf("got %q %v, want the configured default %q", got, ok, model)
		}
	}
}

// ---- a RAGSource a person made under the generated name is never written ----

func personMade(ns, name string, model string) *kubemootv1alpha1.RAGSource {
	return &kubemootv1alpha1.RAGSource{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Spec: kubemootv1alpha1.RAGSourceSpec{
			Source:            kubemootv1alpha1.SourceConfig{Type: kubemootv1alpha1.RAGSourceTypeGit},
			EmbeddingModelRef: model,
		},
	}
}

func assertUntouchedAndReported(t *testing.T, w *writeCounter, cl client.Client, ns, name string, rec *events.FakeRecorder) {
	t.Helper()
	if w.writes != 0 {
		t.Errorf("%d writes to a RAGSource a person made", w.writes)
	}
	if got := getRAG(t, cl, ns, name); got.Spec.EmbeddingModelRef != personModel || got.Spec.Source.Type != kubemootv1alpha1.RAGSourceTypeGit {
		t.Errorf("the person's RAGSource was changed: %+v", got.Spec)
	}
	select {
	case ev := <-rec.Events:
		if !strings.Contains(ev, reasonRAGSourceNotGenerated) {
			t.Errorf("event %q does not carry the reason %s", ev, reasonRAGSourceNotGenerated)
		}
	default:
		t.Error("the conflict was not put on the owner as an event")
	}
}

func TestAPersonMadeRAGSourceWithTheToolIndexNameOfAnMCPServerIsUntouched(t *testing.T) {
	srv := toolIndexedServer()
	var w writeCounter
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(personMade(genNS, boundedName(srv.Name+"-tools"), personModel)).WithInterceptorFuncs(w.funcs()).Build()
	rec := events.NewFakeRecorder(4)
	r := &MCPServerReconciler{Client: cl, Scheme: gatewayScheme(t), ConfigCache: configWithDefault(testNomicEmbed), Recorder: rec}
	if err := r.ensureToolIndexed(context.Background(), srv); err != nil {
		t.Fatal(err)
	}
	assertUntouchedAndReported(t, &w, cl, genNS, boundedName(srv.Name+"-tools"), rec)
}

func TestAPersonMadeRAGSourceWithTheToolIndexNameOfAnMCPGatewayIsUntouched(t *testing.T) {
	gw := toolIndexGateway("", "")
	var w writeCounter
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(personMade(gwEmbedNS, gw.Name+"-tools", personModel)).WithInterceptorFuncs(w.funcs()).Build()
	rec := events.NewFakeRecorder(4)
	r := &MCPGatewayReconciler{Client: cl, Scheme: gatewayScheme(t), ConfigCache: configWithDefault(testNomicEmbed), Recorder: rec}
	if _, err := r.ensureToolIndexRAGSource(context.Background(), gw); err != nil {
		t.Fatal(err)
	}
	assertUntouchedAndReported(t, &w, cl, gwEmbedNS, gw.Name+"-tools", rec)
}

func TestAPersonMadeRAGSourceWithTheResumeNameOfACrewIsUntouched(t *testing.T) {
	scheme := agentReconcileScheme(t)
	coord := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: testCoord, Namespace: genNS, UID: types.UID("c1")}}
	var w writeCounter
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(coord, personMade(genNS, "crew-x-resumes", personModel)).WithInterceptorFuncs(w.funcs()).Build()
	rec := events.NewFakeRecorder(4)
	r := &AgentReconciler{Client: cl, Scheme: scheme, Recorder: rec}
	if !r.createOrUpdateResumeRAGSource(context.Background(), coord, "crew-x-resumes", testCrewA, resumeSpecWith(testNomicEmbed)) {
		t.Fatal("a conflict is reported, not failed")
	}
	assertUntouchedAndReported(t, &w, cl, genNS, "crew-x-resumes", rec)
}

// ---- the helper and the apply functions ----

func generatedRS(owner client.Object) *kubemootv1alpha1.RAGSource {
	rs := &kubemootv1alpha1.RAGSource{
		ObjectMeta: metav1.ObjectMeta{Name: "gen", Namespace: genNS, Labels: map[string]string{labelManagedBy: managedByValue, labelComponent: componentToolIndex}},
	}
	rs.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(owner, kubemootv1alpha1.GroupVersion.WithKind("MCPServer"))}
	return rs
}

func TestPatchGeneratedRAGSourceWritesOnlyAChange(t *testing.T) {
	owner := toolIndexedServer()
	rs := generatedRS(owner)
	var w writeCounter
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(rs).WithInterceptorFuncs(w.funcs()).Build()
	ctx := context.Background()
	apply := func(spec *kubemootv1alpha1.RAGSourceSpec) { applyEmbeddingModel(spec, testNomicEmbed) }
	live := getRAG(t, cl, genNS, "gen")
	if changed, err := patchGeneratedRAGSource(ctx, cl, nil, owner, live, apply); !changed || err != nil || w.writes != 1 {
		t.Fatalf("first apply: changed=%v err=%v writes=%d, want one write", changed, err, w.writes)
	}
	live = getRAG(t, cl, genNS, "gen")
	if changed, err := patchGeneratedRAGSource(ctx, cl, nil, owner, live, apply); changed || err != nil || w.writes != 1 {
		t.Errorf("second apply: changed=%v err=%v writes=%d, want no further write", changed, err, w.writes)
	}
}

func TestPatchGeneratedRAGSourceReportsAPatchError(t *testing.T) {
	owner := toolIndexedServer()
	boom := errors.New("api down")
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(generatedRS(owner)).WithInterceptorFuncs(interceptor.Funcs{
		Patch: func(context.Context, client.WithWatch, client.Object, client.Patch, ...client.PatchOption) error {
			return boom
		},
	}).Build()
	live := getRAG(t, cl, genNS, "gen")
	_, err := patchGeneratedRAGSource(context.Background(), cl, nil, owner, live, func(spec *kubemootv1alpha1.RAGSourceSpec) { applyEmbeddingModel(spec, testNomicEmbed) })
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want the patch error", err)
	}
}

func TestIsGeneratedRAGSource(t *testing.T) {
	owner := toolIndexedServer()
	other := &kubemootv1alpha1.MCPServer{ObjectMeta: metav1.ObjectMeta{Name: testMismatchName, UID: types.UID("o1")}}
	labelled := &kubemootv1alpha1.RAGSource{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{labelManagedBy: managedByValue, labelComponent: componentResumeRAG}}}
	wrongComponent := &kubemootv1alpha1.RAGSource{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{labelManagedBy: managedByValue, labelComponent: npDocs}}}
	notOperator := &kubemootv1alpha1.RAGSource{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{labelManagedBy: testHelmManager, labelComponent: componentToolIndex}}}
	for name, tc := range map[string]struct {
		rs   *kubemootv1alpha1.RAGSource
		want bool
	}{
		"controlled by the owner":                  {generatedRS(owner), true},
		"controlled by another owner but labelled": {generatedRS(other), true},
		"labelled for a generated component":       {labelled, true},
		"labelled for another component":           {wrongComponent, false},
		"managed by something else":                {notOperator, false},
		"no labels, no owner":                      {&kubemootv1alpha1.RAGSource{}, false},
	} {
		if got := isGeneratedRAGSource(owner, tc.rs); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func TestApplyHelpersIgnoreANilWant(t *testing.T) {
	var spec kubemootv1alpha1.RAGSourceSpec
	applyMCPRegistrySource(&spec, nil)
	applyNatsKVSource(&spec, nil)
	applyChunkSizes(&spec, nil)
	if spec.Source.MCPRegistry != nil || spec.Source.NatsKV != nil || spec.Chunking != nil || spec.Source.Type != "" {
		t.Errorf("a nil want must change nothing: %+v", spec)
	}
}

func TestApplyHelpersAllocateANilSubStruct(t *testing.T) {
	var spec kubemootv1alpha1.RAGSourceSpec
	applyMCPRegistrySource(&spec, &kubemootv1alpha1.RAGMCPRegistrySource{URL: registryURL, Type: registryTypeCustom})
	if spec.Source.MCPRegistry == nil || spec.Source.MCPRegistry.URL != registryURL {
		t.Errorf("the registry source was not allocated and set: %+v", spec.Source)
	}
	applyNatsKVSource(&spec, &kubemootv1alpha1.NatsKVSource{Bucket: "b", Key: "k", ContentHash: "h"})
	if spec.Source.NatsKV == nil || spec.Source.NatsKV.Key != "k" {
		t.Errorf("the key-value source was not allocated and set: %+v", spec.Source)
	}
	applyChunkSizes(&spec, &kubemootv1alpha1.ChunkingConfig{ChunkSize: 10, ChunkOverlap: 2})
	if spec.Chunking == nil || spec.Chunking.ChunkSize != 10 || spec.Chunking.ChunkOverlap != 2 {
		t.Errorf("the chunking was not allocated and set: %+v", spec.Chunking)
	}
}

func TestApplyMCPRegistrySourceClearsAFilterTheGeneratorNoLongerWants(t *testing.T) {
	spec := kubemootv1alpha1.RAGSourceSpec{Source: kubemootv1alpha1.SourceConfig{MCPRegistry: &kubemootv1alpha1.RAGMCPRegistrySource{
		URL: registryURL, Filter: &kubemootv1alpha1.RAGMCPRegistryFilter{Categories: []string{"a"}}, AuthSecretRef: oldText,
	}}}
	applyMCPRegistrySource(&spec, &kubemootv1alpha1.RAGMCPRegistrySource{URL: "http://r2", Type: registryTypeCustom})
	got := spec.Source.MCPRegistry
	if got.Filter != nil || got.AuthSecretRef != "" || got.URL != "http://r2" {
		t.Errorf("the filter and credential must follow the generator, got %+v", got)
	}
}

func TestApplyChunkSizesKeepsTheOtherChunkingFields(t *testing.T) {
	spec := kubemootv1alpha1.RAGSourceSpec{Chunking: &kubemootv1alpha1.ChunkingConfig{ChunkSize: 1}}
	before := *spec.Chunking
	applyChunkSizes(&spec, &kubemootv1alpha1.ChunkingConfig{ChunkSize: 5})
	before.ChunkSize = 5
	if *spec.Chunking != before {
		t.Errorf("chunking = %+v, want only the sizes changed: %+v", *spec.Chunking, before)
	}
}
