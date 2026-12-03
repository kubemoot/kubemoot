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

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	extNS   = "ext-ns"
	extName = "ext-docs"
	extURL  = "https://retrieval.example.org/mcp"
)

type fakeChecker struct {
	err  error
	url  string
	tool string
}

func (f *fakeChecker) Check(_ context.Context, url, tool string) error {
	f.url, f.tool = url, tool
	return f.err
}

func externalRAG(tool string) *kubemootv1alpha1.RAGSource {
	return &kubemootv1alpha1.RAGSource{
		ObjectMeta: metav1.ObjectMeta{Name: extName, Namespace: extNS, Finalizers: []string{ragSourceFinalizer}},
		Spec: kubemootv1alpha1.RAGSourceSpec{Engine: &kubemootv1alpha1.RAGEngineConfig{
			External: &kubemootv1alpha1.ExternalEngine{URL: extURL, Tool: tool},
		}},
	}
}

func reconcileExternalRAG(t *testing.T, rs *kubemootv1alpha1.RAGSource, checker ExternalEngineChecker) (*RAGSourceReconciler, *kubemootv1alpha1.RAGSource) {
	t.Helper()
	scheme := rbacTestClient(t).Scheme()
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(rs).WithStatusSubresource(rs).Build()
	// No vector store and no EmbeddingModel exist: an external RAGSource needs neither.
	r := &RAGSourceReconciler{Client: c, Scheme: scheme, ConfigCache: goEngineCache(), ExternalEngines: checker}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: extNS, Name: extName}}); err != nil {
		t.Fatal(err)
	}
	got := &kubemootv1alpha1.RAGSource{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: extNS, Name: extName}, got); err != nil {
		t.Fatal(err)
	}
	return r, got
}

func TestAnExternalEngineThatMeetsTheContractIsReadyWithItsEndpoint(t *testing.T) {
	checker := &fakeChecker{}
	_, got := reconcileExternalRAG(t, externalRAG(""), checker)

	if !got.Status.Ready || got.Status.Phase != phaseReady || got.Status.QueryEndpoint != extURL {
		t.Errorf("status = %+v", got.Status)
	}
	if checker.url != extURL || checker.tool != extName+"_search" {
		t.Errorf("checked %s through %s, want the URL and the contract's tool name", checker.url, checker.tool)
	}
	if !strings.Contains(got.Status.Message, "owns its embeddings") {
		t.Errorf("message %q does not say the engine owns its embeddings", got.Status.Message)
	}
}

func TestADeclaredToolIsTheOneChecked(t *testing.T) {
	checker := &fakeChecker{}
	reconcileExternalRAG(t, externalRAG("kb_lookup"), checker)
	if checker.tool != "kb_lookup" {
		t.Errorf("tool = %q", checker.tool)
	}
}

func TestAnExternalEngineThatFallsShortIsNotReadyAndHasNoEndpoint(t *testing.T) {
	_, got := reconcileExternalRAG(t, externalRAG(""), &fakeChecker{err: errors.New("the engine lists no tool named \"ext-docs_search\"")})

	if got.Status.Ready || got.Status.QueryEndpoint != "" {
		t.Errorf("status = %+v, want not ready and no endpoint", got.Status)
	}
	if !strings.Contains(got.Status.Message, "retrieval contract") || !strings.Contains(got.Status.Message, "lists no tool") {
		t.Errorf("message = %q", got.Status.Message)
	}
	if c := meta.FindStatusCondition(got.Status.Conditions, conditionTypeReady); c == nil || c.Status != metav1.ConditionFalse {
		t.Errorf("condition = %+v", c)
	}
}

func TestAnExternalRAGSourceCreatesNoQueryServiceIndexerOrStore(t *testing.T) {
	r, _ := reconcileExternalRAG(t, externalRAG(""), &fakeChecker{})
	if n := countKind(t, r, "Deployment") + countKind(t, r, "Job"); n != 0 {
		t.Errorf("%d workloads were made for an external engine", n)
	}
	if secretExistsAt(t, r, extNS) {
		t.Error("a vector store Secret was made for an external engine")
	}
}

func TestAnExternalRAGSourceOffersItsSearchToolAtTheEnginesEndpoint(t *testing.T) {
	r, _ := reconcileExternalRAG(t, externalRAG(""), &fakeChecker{})
	server := &kubemootv1alpha1.MCPServer{}
	if err := r.Get(context.Background(), types.NamespacedName{Namespace: extNS, Name: ragSearchServerName(extName)}, server); err != nil {
		t.Fatalf("no search MCPServer: %v", err)
	}
	if server.Spec.ExternalEndpoint != extURL {
		t.Errorf("endpoint = %q, want the engine's", server.Spec.ExternalEndpoint)
	}
}

func TestExternalEngineHelpers(t *testing.T) {
	rs := externalRAG("")
	if !isExternalEngine(rs) || queryServiceEnabled(rs) {
		t.Error("an external RAGSource runs a query service")
	}
	if isExternalEngine(&kubemootv1alpha1.RAGSource{}) {
		t.Error("a RAGSource with no engine is external")
	}
	if got := externalTool(rs); got != extName+"_search" {
		t.Errorf("default tool = %q", got)
	}
	if ragSearchEndpoint(kubemootv1alpha1.QueryServiceEngineGo, rs) != extURL {
		t.Error("the search tool does not point at the engine")
	}
}

func TestWithoutACheckerAnExternalEngineWaits(t *testing.T) {
	_, got := reconcileExternalRAG(t, externalRAG(""), nil)
	if got.Status.Ready || got.Status.QueryEndpoint != "" {
		t.Errorf("status = %+v", got.Status)
	}
}

func countKind(t *testing.T, r *RAGSourceReconciler, kind string) int {
	t.Helper()
	switch kind {
	case "Deployment":
		var l appsv1.DeploymentList
		if err := r.List(context.Background(), &l); err != nil {
			t.Fatal(err)
		}
		return len(l.Items)
	default:
		var l batchv1.JobList
		if err := r.List(context.Background(), &l); err != nil {
			t.Fatal(err)
		}
		return len(l.Items)
	}
}

func secretExistsAt(t *testing.T, r *RAGSourceReconciler, ns string) bool {
	t.Helper()
	return secretExists(context.Background(), r.Client, vectorStoreSecretName, ns)
}
