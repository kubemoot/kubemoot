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

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	rrNS      = "rr-ns"
	rrDocs    = "rr-docs"
	rrModel   = "BAAI/bge-reranker-v2-m3"
	rrVLLMURL = "http://vllm-rerank:8000"
	rrKey     = rrNS + "/" + rrDocs
)

// rrServer is a ModelServer in namespace ns that lists model, present or not, ready or not.
func rrServer(ns string, ready, present bool, model string) *kubemootv1alpha1.ModelServer {
	return &kubemootv1alpha1.ModelServer{
		ObjectMeta: metav1.ObjectMeta{Name: "s", Namespace: ns},
		Spec: kubemootv1alpha1.ModelServerSpec{
			Type:    kubemootv1alpha1.ServerTypeVLLM,
			Servers: []kubemootv1alpha1.VLLMServer{{Model: model, Endpoint: rrVLLMURL}},
		},
		Status: kubemootv1alpha1.ModelServerStatus{
			Ready:  ready,
			Models: []kubemootv1alpha1.CatalogModel{{Name: model, Present: present}},
		},
	}
}

func gateOn() RerankGate {
	return RerankGate{Enabled: true, Model: rrModel, Candidates: 30, RAGSources: map[string]bool{rrKey: true}}
}

func rerankReconciler(t *testing.T, gate RerankGate, cache *ConfigCache, objs ...client.Object) (*RAGSourceReconciler, *kubemootv1alpha1.RAGSource) {
	t.Helper()
	rs := &kubemootv1alpha1.RAGSource{ObjectMeta: metav1.ObjectMeta{Name: rrDocs, Namespace: rrNS}}
	c := fake.NewClientBuilder().WithObjects(objs...).WithScheme(rbacTestClient(t).Scheme()).Build()
	return &RAGSourceReconciler{Client: c, ConfigCache: cache, Rerank: gate}, rs
}

func goEngineCache() *ConfigCache {
	cache := NewConfigCache()
	cache.Update(&kubemootv1alpha1.KubemootConfig{Spec: kubemootv1alpha1.KubemootConfigSpec{
		QueryService: &kubemootv1alpha1.QueryServiceSettings{Engine: kubemootv1alpha1.QueryServiceEngineGo},
	}})
	return cache
}

func TestTheGateIsOffWithoutItsEnvironment(t *testing.T) {
	env := map[string]string{EnvRerankModel: rrModel, EnvRerankRAGSources: rrKey}
	got := RerankGateFromEnv(func(k string) string { return env[k] })
	if got.Enabled || got.Applies(rrNS, rrDocs) {
		t.Errorf("gate = %+v, want off", got)
	}
	env[EnvRerankEnabled] = "false"
	if RerankGateFromEnv(func(k string) string { return env[k] }).Enabled {
		t.Error("enabled=false turned the gate on")
	}
}

func TestTheGateReadsItsEnvironment(t *testing.T) {
	env := map[string]string{
		EnvRerankEnabled: "true", EnvRerankModel: " " + rrModel + " ", EnvRerankCandidates: "5000",
		EnvRerankRAGSources: rrKey + ", other/src ,,",
	}
	got := RerankGateFromEnv(func(k string) string { return env[k] })
	if !got.Enabled || got.Model != rrModel || got.Candidates != maxRegistryTopK || len(got.RAGSources) != 2 {
		t.Errorf("gate = %+v", got)
	}
	if !got.Applies(rrNS, rrDocs) || !got.Applies("other", "src") || got.Applies(rrNS, "unlisted") {
		t.Errorf("Applies is wrong for %+v", got.RAGSources)
	}
	env[EnvRerankCandidates] = "many"
	if got = RerankGateFromEnv(func(k string) string { return env[k] }); got.Candidates != defaultRerankCandidates {
		t.Errorf("malformed candidates = %d, want the default", got.Candidates)
	}
}

func TestTheGateNeedsAModelToApply(t *testing.T) {
	gate := gateOn()
	gate.Model = ""
	if gate.Applies(rrNS, rrDocs) {
		t.Error("a gate with no model applies")
	}
}

func TestGateOffRunsNoRerankPath(t *testing.T) {
	// A served reranker exists, and the source is even listed, but the gate is off.
	off := gateOn()
	off.Enabled = false
	r, rs := rerankReconciler(t, off, goEngineCache(), rrServer(rrNS, true, true, rrModel))
	if got := r.registryRerank(context.Background(), rs); got != nil {
		t.Errorf("rerank with the gate off = %+v", got)
	}
	setRerankCondition(rs, metav1.ConditionFalse, rerankReasonNotServed, "left over")
	r.setRerankConditions(context.Background(), rs)
	if meta.FindStatusCondition(rs.Status.Conditions, conditionRerankResolved) != nil {
		t.Error("the gate off left a RerankResolved condition")
	}
}

func TestAnUnlistedSourceIsNotReranked(t *testing.T) {
	r, rs := rerankReconciler(t, gateOn(), goEngineCache(), rrServer(rrNS, true, true, rrModel))
	rs.Name = "unlisted"
	if r.registryRerank(context.Background(), rs) != nil {
		t.Error("a source the gate does not list is reranked")
	}
	r.setRerankConditions(context.Background(), rs)
	if meta.FindStatusCondition(rs.Status.Conditions, conditionRerankResolved) != nil {
		t.Error("an unlisted source has a RerankResolved condition")
	}
}

func TestGateOnWithAServedModelReranks(t *testing.T) {
	r, rs := rerankReconciler(t, gateOn(), goEngineCache(), rrServer(rrNS, true, true, rrModel))
	got := r.registryRerank(context.Background(), rs)
	if got == nil || got.Endpoint != rrVLLMURL || got.Model != rrModel || got.Protocol != rerankProtocolVLLM || got.Candidates != 30 {
		t.Fatalf("rerank = %+v", got)
	}
	r.setRerankConditions(context.Background(), rs)
	if c := meta.FindStatusCondition(rs.Status.Conditions, conditionRerankResolved); c == nil || c.Status != metav1.ConditionTrue || c.Reason != rerankReasonServed {
		t.Errorf("RerankResolved = %+v", c)
	}
}

func TestTheOperatorNamespaceServesTheRerankerWhenTheSourcesDoesNot(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", "kubemoot-system")
	r, rs := rerankReconciler(t, gateOn(), goEngineCache(), rrServer("kubemoot-system", true, true, rrModel))
	if r.registryRerank(context.Background(), rs) == nil {
		t.Error("a reranker served in the operator's namespace is not found")
	}
	r2, rs2 := rerankReconciler(t, gateOn(), goEngineCache(), rrServer("another-tenant", true, true, rrModel))
	if r2.registryRerank(context.Background(), rs2) != nil {
		t.Error("another tenant's server serves the reranker")
	}
}

func TestGateOnWithTheModelNotServedFallsBackAndSaysSo(t *testing.T) {
	cases := map[string][]client.Object{
		"no server":        nil,
		"server not ready": {rrServer(rrNS, false, true, rrModel)},
		"model not there":  {rrServer(rrNS, true, false, rrModel)},
		"another model":    {rrServer(rrNS, true, true, "other/model")},
	}
	for name, objs := range cases {
		t.Run(name, func(t *testing.T) {
			r, rs := rerankReconciler(t, gateOn(), goEngineCache(), objs...)
			if got := r.registryRerank(context.Background(), rs); got != nil {
				t.Errorf("rerank = %+v, want vector order", got)
			}
			r.setRerankConditions(context.Background(), rs)
			c := meta.FindStatusCondition(rs.Status.Conditions, conditionRerankResolved)
			if c == nil || c.Status != metav1.ConditionFalse || c.Reason != rerankReasonNotServed {
				t.Errorf("RerankResolved = %+v, want False NotServed", c)
			}
		})
	}
}

func TestThePythonEngineIsServedInVectorOrderWithTheGateOn(t *testing.T) {
	r, rs := rerankReconciler(t, gateOn(), pythonEngineCache(), rrServer(rrNS, true, true, rrModel))
	r.setRerankConditions(context.Background(), rs)
	if c := meta.FindStatusCondition(rs.Status.Conditions, conditionRerankResolved); c == nil || c.Status != metav1.ConditionFalse || c.Reason != rerankReasonPython {
		t.Errorf("RerankResolved = %+v", c)
	}
}

func TestAServerChangeWakesTheListedSources(t *testing.T) {
	r, _ := rerankReconciler(t, gateOn(), goEngineCache())
	reqs := r.ragSourcesOfRerankServer(context.Background(), nil)
	if len(reqs) != 1 || reqs[0].Namespace != rrNS || reqs[0].Name != rrDocs {
		t.Errorf("requests = %+v", reqs)
	}
}

func TestMalformedAndZeroCandidatesFallBackToTheDefault(t *testing.T) {
	for _, v := range []string{"", "many", "0", "-3", "1.5"} {
		env := map[string]string{EnvRerankEnabled: "true", EnvRerankCandidates: v}
		if got := RerankGateFromEnv(func(k string) string { return env[k] }); got.Candidates != defaultRerankCandidates {
			t.Errorf("candidates %q = %d, want the default", v, got.Candidates)
		}
	}
}

func TestTheLegacyRerankConditionsAreRemovedWithTheGateOnAndOff(t *testing.T) {
	off := gateOn()
	off.Enabled = false
	for name, gate := range map[string]RerankGate{"on": gateOn(), "off": off} {
		t.Run(name, func(t *testing.T) {
			r, rs := rerankReconciler(t, gate, goEngineCache(), rrServer(rrNS, true, true, rrModel))
			for _, kind := range []string{conditionRerankReadyLegacy, conditionRerankUnsupportedLegacy} {
				meta.SetStatusCondition(&rs.Status.Conditions, metav1.Condition{Type: kind, Status: metav1.ConditionTrue, Reason: "Old", Message: "seeded"})
			}
			r.setRerankConditions(context.Background(), rs)
			for _, kind := range []string{conditionRerankReadyLegacy, conditionRerankUnsupportedLegacy} {
				if meta.FindStatusCondition(rs.Status.Conditions, kind) != nil {
					t.Errorf("legacy condition %s survived", kind)
				}
			}
		})
	}
}
