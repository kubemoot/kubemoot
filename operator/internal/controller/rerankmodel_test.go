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

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	rrRevision = "rr0rev1"
	rrAbsent   = "rr-absent"
	rrDocs     = "rr-docs"
	rrNotFound = "not found"
	rrNotReady = "not ready"
	rrNS       = "rr-ns"
	rrModel    = "BAAI/bge-reranker-v2-m3"
	rrName     = "reranker"
	rrVLLMURL  = "http://vllm-rerank:8000"
)

func rrServer(name string, ready bool, models ...string) *kubemootv1alpha1.ModelServer {
	s := &kubemootv1alpha1.ModelServer{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: rrNS},
		Spec:       kubemootv1alpha1.ModelServerSpec{Type: kubemootv1alpha1.ServerTypeVLLM},
		Status:     kubemootv1alpha1.ModelServerStatus{Ready: ready},
	}
	for _, m := range models {
		s.Spec.Servers = append(s.Spec.Servers, kubemootv1alpha1.VLLMServer{Model: m, Endpoint: rrVLLMURL})
	}
	return s
}

func rerankModel(spec kubemootv1alpha1.RerankModelSpec) *kubemootv1alpha1.RerankModel {
	return &kubemootv1alpha1.RerankModel{ObjectMeta: metav1.ObjectMeta{Name: rrName, Namespace: rrNS}, Spec: spec}
}

func reconcileRerank(t *testing.T, rm *kubemootv1alpha1.RerankModel, servers ...client.Object) *kubemootv1alpha1.RerankModel {
	t.Helper()
	scheme := rbacTestClient(t).Scheme()
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(append(servers, rm)...).WithStatusSubresource(rm).Build()
	r := &RerankModelReconciler{Client: c, Scheme: scheme}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: rrNS, Name: rrName}}); err != nil {
		t.Fatal(err)
	}
	got := &kubemootv1alpha1.RerankModel{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: rrNS, Name: rrName}, got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestARerankModelBindsToAReadyVLLMServerThatServesIt(t *testing.T) {
	got := reconcileRerank(t, rerankModel(kubemootv1alpha1.RerankModelSpec{Model: rrModel}),
		rrServer("b-other", true, "other-model"), rrServer("a-rerank", true, rrModel), rrServer("c-rerank", true, rrModel))
	if !got.Status.Ready || got.Status.BoundServer != "a-rerank" || got.Status.Endpoint != rrVLLMURL || got.Status.Protocol != kubemootv1alpha1.RerankProtocolVLLM {
		t.Errorf("status = %+v", got.Status)
	}
}

func TestARerankModelRecordsItsDeclaredSourceAsIdentity(t *testing.T) {
	spec := kubemootv1alpha1.RerankModelSpec{Model: rrModel, Source: &kubemootv1alpha1.ModelSource{
		HuggingFace: &kubemootv1alpha1.HuggingFaceSource{Repo: rrModel, Revision: rrRevision},
	}}
	got := reconcileRerank(t, rerankModel(spec), rrServer("v", true, rrModel))
	if id := got.Status.Identity; id == nil || id.Repo != rrModel || id.Revision != rrRevision {
		t.Errorf("identity = %+v", id)
	}
}

func TestARerankModelWaitsWhenNoServerCanServeIt(t *testing.T) {
	cases := map[string]struct {
		spec    kubemootv1alpha1.RerankModelSpec
		servers []client.Object
		message string
	}{
		"no server lists the model":    {kubemootv1alpha1.RerankModelSpec{Model: rrModel}, []client.Object{rrServer("v", true, "other")}, "No ready vLLM ModelServer"},
		"the only server is not ready": {kubemootv1alpha1.RerankModelSpec{Model: rrModel}, []client.Object{rrServer("v", false, rrModel)}, "No ready vLLM ModelServer"},
		"serverRef names no server":    {kubemootv1alpha1.RerankModelSpec{Model: rrModel, ServerRef: rrAbsent}, nil, rrNotFound},
		"serverRef is not ready":       {kubemootv1alpha1.RerankModelSpec{Model: rrModel, ServerRef: "v"}, []client.Object{rrServer("v", false, rrModel)}, "Waiting for ModelServer"},
		"serverRef does not serve it":  {kubemootv1alpha1.RerankModelSpec{Model: rrModel, ServerRef: "v"}, []client.Object{rrServer("v", true, "other")}, "does not serve"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := reconcileRerank(t, rerankModel(c.spec), c.servers...)
			if got.Status.Ready || got.Status.State != statePending || !strings.Contains(got.Status.Message, c.message) || got.Status.Endpoint != "" {
				t.Errorf("status = %+v, want pending with %q", got.Status, c.message)
			}
		})
	}
}

func TestTheRerankProtocolFollowsTheDeclarationThenTheServer(t *testing.T) {
	tei := kubemootv1alpha1.RerankProtocolTEI
	got := reconcileRerank(t, rerankModel(kubemootv1alpha1.RerankModelSpec{Model: rrModel, ServerRef: "v", Protocol: tei}), rrServer("v", true, rrModel))
	if got.Status.Protocol != tei {
		t.Errorf("declared protocol lost: %q", got.Status.Protocol)
	}
	ollamaLike := rrServer("o", true)
	ollamaLike.Spec.Type, ollamaLike.Spec.Endpoint = kubemootv1alpha1.ServerTypeOllama, "http://tei:80"
	got = reconcileRerank(t, rerankModel(kubemootv1alpha1.RerankModelSpec{Model: rrModel, ServerRef: "o"}), ollamaLike)
	if got.Status.Protocol != tei || got.Status.Endpoint != "http://tei:80" {
		t.Errorf("a server that is not vLLM: protocol %q endpoint %q", got.Status.Protocol, got.Status.Endpoint)
	}
}

func rerankRAG(t *testing.T, engineCache *ConfigCache, rr *kubemootv1alpha1.RerankConfig, objs ...client.Object) (*RAGSourceReconciler, *kubemootv1alpha1.RAGSource) {
	rs := &kubemootv1alpha1.RAGSource{ObjectMeta: metav1.ObjectMeta{Name: rrDocs, Namespace: rrNS}, Spec: kubemootv1alpha1.RAGSourceSpec{Rerank: rr}}
	c := fake.NewClientBuilder().WithObjects(objs...).WithScheme(rbacTestClient(t).Scheme()).Build()
	return &RAGSourceReconciler{Client: c, ConfigCache: engineCache}, rs
}

func TestAReadyRerankerIsInTheRegistryEntryWithItsCandidates(t *testing.T) {
	rm := rerankModel(kubemootv1alpha1.RerankModelSpec{Model: rrModel})
	rm.Status = kubemootv1alpha1.RerankModelStatus{Ready: true, Endpoint: rrVLLMURL, Protocol: kubemootv1alpha1.RerankProtocolVLLM}
	rs := &kubemootv1alpha1.RAGSource{Spec: kubemootv1alpha1.RAGSourceSpec{Rerank: &kubemootv1alpha1.RerankConfig{ModelRef: rrName, Candidates: 30}}}

	got := registryRerank(rs, rm)

	if got == nil || got.Endpoint != rrVLLMURL || got.Model != rrModel || got.Protocol != string(kubemootv1alpha1.RerankProtocolVLLM) || got.Candidates != 30 {
		t.Errorf("rerank = %+v", got)
	}
	rs.Spec.Rerank.Candidates = 0
	if got = registryRerank(rs, rm); got.Candidates != defaultRerankCandidates {
		t.Errorf("default candidates = %d", got.Candidates)
	}
	rs.Spec.Rerank.Candidates = 5000
	if got = registryRerank(rs, rm); got.Candidates != maxRegistryTopK {
		t.Errorf("candidates beyond what a search may fetch = %d", got.Candidates)
	}
}

func TestNoRerankerIsInTheEntryWhenNoneIsAskedForOrReady(t *testing.T) {
	rs := &kubemootv1alpha1.RAGSource{}
	if registryRerank(rs, nil) != nil {
		t.Error("a RAGSource that asks for no rerank has one")
	}
	rs.Spec.Rerank = &kubemootv1alpha1.RerankConfig{ModelRef: rrName}
	notReady := rerankModel(kubemootv1alpha1.RerankModelSpec{Model: rrModel})
	for name, rm := range map[string]*kubemootv1alpha1.RerankModel{rrAbsent: nil, rrNotReady: notReady} {
		if registryRerank(rs, rm) != nil {
			t.Errorf("%s: a reranker that cannot answer is in the entry", name)
		}
	}
}

func rerankCondition(rs *kubemootv1alpha1.RAGSource, kind string) *metav1.Condition {
	return meta.FindStatusCondition(rs.Status.Conditions, kind)
}

func TestThePythonEngineSetsRerankUnsupportedAndServesWithoutRerank(t *testing.T) {
	r, rs := rerankRAG(t, pythonEngineCache(), &kubemootv1alpha1.RerankConfig{ModelRef: rrName})
	r.setRerankConditions(context.Background(), rs)
	if c := rerankCondition(rs, conditionRerankUnsupported); c == nil || c.Status != metav1.ConditionTrue || !strings.Contains(c.Message, "does not rerank") {
		t.Errorf("RerankUnsupported = %+v", c)
	}
	if rerankCondition(rs, conditionRerankReady) != nil {
		t.Error("the Python engine claims a reranker is ready")
	}
}

func TestTheGoEngineSaysWhetherTheRerankerIsReady(t *testing.T) {
	rm := rerankModel(kubemootv1alpha1.RerankModelSpec{Model: rrModel})
	cases := map[string]struct {
		objs   []client.Object
		status metav1.ConditionStatus
		reason string
	}{
		"not found": {nil, metav1.ConditionFalse, "NotFound"},
		rrNotReady:  {[]client.Object{rm}, metav1.ConditionFalse, "NotReady"},
	}
	ready := rm.DeepCopy()
	ready.Status = kubemootv1alpha1.RerankModelStatus{Ready: true, Endpoint: rrVLLMURL}
	cases["ready"] = struct {
		objs   []client.Object
		status metav1.ConditionStatus
		reason string
	}{[]client.Object{ready}, metav1.ConditionTrue, phaseReady}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r, rs := rerankRAG(t, goEngineCache(), &kubemootv1alpha1.RerankConfig{ModelRef: rrName}, c.objs...)
			r.setRerankConditions(context.Background(), rs)
			got := rerankCondition(rs, conditionRerankReady)
			if got == nil || got.Status != c.status || got.Reason != c.reason {
				t.Errorf("RerankReady = %+v, want %s %s", got, c.status, c.reason)
			}
			if rerankCondition(rs, conditionRerankUnsupported) != nil {
				t.Error("the Go engine says rerank is unsupported")
			}
		})
	}
}

func TestWithoutRerankNoRerankCondition(t *testing.T) {
	r, rs := rerankRAG(t, goEngineCache(), nil)
	setRerankCondition(rs, conditionRerankReady, metav1.ConditionTrue, "Ready", "left over")
	r.setRerankConditions(context.Background(), rs)
	if rerankCondition(rs, conditionRerankReady) != nil {
		t.Error("a RAGSource that no longer asks for rerank keeps its condition")
	}
}

func goEngineCache() *ConfigCache {
	cache := NewConfigCache()
	cache.Update(&kubemootv1alpha1.KubemootConfig{Spec: kubemootv1alpha1.KubemootConfigSpec{
		QueryService: &kubemootv1alpha1.QueryServiceSettings{Engine: kubemootv1alpha1.QueryServiceEngineGo},
	}})
	return cache
}
