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
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

const (
	staleModelName = "nomic-embed-text"
	resumeTestHash = "h1"
	genNS          = "crew-gen"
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
		ObjectMeta: metav1.ObjectMeta{Name: "gen-server-tools", Namespace: genNS, Labels: map[string]string{labelManagedBy: managedByValue}},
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
	// A RAGSource a person made is still the model the crew's own sources use.
	mine := generated.DeepCopy()
	mine.Name, mine.Labels, mine.Spec.EmbeddingModelRef = "crew-own-source", nil, "house-embed"
	cl2 := fake.NewClientBuilder().WithScheme(agentReconcileScheme(t)).WithObjects(generated, mine).Build()
	r2 := &AgentReconciler{Client: cl2, ConfigCache: configWithDefault(testNomicEmbed)}
	if got, _ := r2.resumeEmbeddingModel(context.Background(), coord, testCrewA); got != "house-embed" {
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
