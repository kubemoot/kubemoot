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

// ragsource_rerank.go is the reranking feature gate: a cross-encoder orders the candidates of a
// search before the best are returned. Reranking is unmeasured, so it is no part of the API: the
// gate is set only in the operator's own configuration (chart value featureGates.rerank), off by
// default, and names the served model and the RAGSources it applies to. With the gate off no code
// here runs and no condition is set. With it on, the model is resolved by name from the ModelServer
// catalogs the way a chat model is, and a reranker that is not served leaves the RAGSource serving
// vector order, which RerankResolved says.
package controller

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// conditionRerankResolved is False when the reranker the gate names is not served, set only
	// while the gate is on and applies to the RAGSource.
	conditionRerankResolved = "RerankResolved"
	// defaultRerankCandidates is how many passages are fetched for the reranker when the gate says none.
	defaultRerankCandidates = 20

	// The operator environment the chart's featureGates.rerank values arrive in.
	EnvRerankEnabled    = "KUBEMOOT_RERANK_ENABLED"
	EnvRerankModel      = "KUBEMOOT_RERANK_MODEL"
	EnvRerankCandidates = "KUBEMOOT_RERANK_CANDIDATES"
	EnvRerankRAGSources = "KUBEMOOT_RERANK_RAG_SOURCES"

	// The rerank protocols the Go query service speaks: vLLM's /v1/rerank and Text Embeddings
	// Inference's /rerank.
	rerankProtocolVLLM = "vllm"
	rerankProtocolTEI  = "tei"

	rerankReasonNotServed = "NotServed"
	rerankReasonServed    = "Served"

	// The conditions of the earlier RerankModel API, removed on every reconcile.
	conditionRerankReadyLegacy       = "RerankReady"
	conditionRerankUnsupportedLegacy = "RerankUnsupported"
	rerankReasonPython               = "PythonEngine"
)

// RerankGate is the operator-wide reranking switch. The zero value is off.
type RerankGate struct {
	Enabled    bool
	Model      string
	Candidates int
	// RAGSources are the "namespace/name" keys of the RAGSources the gate applies to.
	RAGSources map[string]bool
}

// RerankGateFromEnv reads the gate from the operator's environment. Anything but "true" for the
// enabled variable is off; a malformed candidates count falls back to the default.
func RerankGateFromEnv(getenv func(string) string) RerankGate {
	if getenv(EnvRerankEnabled) != "true" {
		return RerankGate{}
	}
	gate := RerankGate{Enabled: true, Model: strings.TrimSpace(getenv(EnvRerankModel)), Candidates: defaultRerankCandidates, RAGSources: map[string]bool{}}
	if n, err := strconv.Atoi(strings.TrimSpace(getenv(EnvRerankCandidates))); err == nil && n > 0 {
		gate.Candidates = min(n, maxRegistryTopK)
	}
	for _, key := range strings.Split(getenv(EnvRerankRAGSources), ",") {
		if key = strings.TrimSpace(key); key != "" {
			gate.RAGSources[key] = true
		}
	}
	return gate
}

// Applies reports whether the gate is on for the RAGSource: it names a model and lists the source.
func (g RerankGate) Applies(namespace, name string) bool {
	return g.Enabled && g.Model != "" && g.RAGSources[namespace+"/"+name]
}

// queryRegistryRerank says how a source's candidates are reranked.
type queryRegistryRerank struct {
	Endpoint   string `json:"endpoint"`
	Model      string `json:"model"`
	Protocol   string `json:"protocol"`
	Candidates int    `json:"candidates"`
}

// resolveRerank finds the ready ModelServer that serves the gate's model: the asking namespace's
// servers first, then the operator's, by name within each. It returns nil when none serves it.
func (r *RAGSourceReconciler) resolveRerank(ctx context.Context, namespace string) (*queryRegistryRerank, error) {
	for _, ns := range catalogNamespaces(namespace) {
		var servers kubemootv1alpha1.ModelServerList
		if err := r.List(ctx, &servers, client.InNamespace(ns)); err != nil {
			return nil, fmt.Errorf("listing ModelServers: %w", err)
		}
		sort.Slice(servers.Items, func(i, j int) bool { return servers.Items[i].Name < servers.Items[j].Name })
		for i := range servers.Items {
			if rr := r.rerankOnServer(&servers.Items[i]); rr != nil {
				return rr, nil
			}
		}
	}
	return nil, nil
}

// rerankOnServer is the rerank entry for the gate's model on one server, nil when the server is not
// ready or does not serve it now.
func (r *RAGSourceReconciler) rerankOnServer(s *kubemootv1alpha1.ModelServer) *queryRegistryRerank {
	model := r.Rerank.Model
	if !s.Status.Ready || !s.OffersModel(model) || !servesNow(s, model) {
		return nil
	}
	endpoint := s.EndpointFor(model)
	if endpoint == "" {
		return nil
	}
	protocol := rerankProtocolTEI
	if s.Spec.Type == kubemootv1alpha1.ServerTypeVLLM {
		protocol = rerankProtocolVLLM
	}
	return &queryRegistryRerank{Endpoint: endpoint, Model: model, Protocol: protocol, Candidates: r.Rerank.Candidates}
}

// servesNow is true when the server's catalog lists the model as present.
func servesNow(s *kubemootv1alpha1.ModelServer, model string) bool {
	for _, e := range s.Status.Models {
		if e.Name == model && e.Present {
			return true
		}
	}
	return false
}

// registryRerank is the rerank part of the registry entry of a RAGSource: nil when the gate is off
// for it or its reranker is not served.
func (r *RAGSourceReconciler) registryRerank(ctx context.Context, rs *kubemootv1alpha1.RAGSource) *queryRegistryRerank {
	if !r.Rerank.Applies(rs.Namespace, rs.Name) {
		return nil
	}
	// A lookup error drops reranking from this entry (vector order) and is not returned: the
	// RerankResolved condition, set by setRerankConditions in the same reconcile, carries the error.
	rr, _ := r.resolveRerank(ctx, rs.Namespace)
	return rr
}

// setRerankConditions records whether the gate's reranker is served, on the status the reconcile
// writes. Off, or not applying to this source, it leaves no condition.
func (r *RAGSourceReconciler) setRerankConditions(ctx context.Context, rs *kubemootv1alpha1.RAGSource) {
	meta.RemoveStatusCondition(&rs.Status.Conditions, conditionRerankReadyLegacy)
	meta.RemoveStatusCondition(&rs.Status.Conditions, conditionRerankUnsupportedLegacy)
	if !r.Rerank.Applies(rs.Namespace, rs.Name) {
		meta.RemoveStatusCondition(&rs.Status.Conditions, conditionRerankResolved)
		return
	}
	if r.queryEngine() != kubemootv1alpha1.QueryServiceEngineGo {
		setRerankCondition(rs, metav1.ConditionFalse, rerankReasonPython,
			"The Python query service does not rerank: this RAGSource is served in vector order")
		return
	}
	rr, err := r.resolveRerank(ctx, rs.Namespace)
	switch {
	case err != nil:
		setRerankCondition(rs, metav1.ConditionFalse, phaseError, fmt.Sprintf("The rerank model cannot be looked up: %v; searches are served in vector order", err))
	case rr == nil:
		setRerankCondition(rs, metav1.ConditionFalse, rerankReasonNotServed,
			fmt.Sprintf("No ready ModelServer serves the rerank model %s; searches are served in vector order", r.Rerank.Model))
	default:
		setRerankCondition(rs, metav1.ConditionTrue, rerankReasonServed, fmt.Sprintf("Searches are reranked by %s", rr.Model))
	}
}

func setRerankCondition(rs *kubemootv1alpha1.RAGSource, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&rs.Status.Conditions, metav1.Condition{
		Type: conditionRerankResolved, Status: status, Reason: reason, Message: message, ObservedGeneration: rs.Generation,
	})
}

// ragSourcesOfRerankServer maps a ModelServer change to the RAGSources the gate applies to.
func (r *RAGSourceReconciler) ragSourcesOfRerankServer(_ context.Context, _ client.Object) []reconcile.Request {
	reqs := make([]reconcile.Request, 0, len(r.Rerank.RAGSources))
	for key := range r.Rerank.RAGSources {
		if ns, name, ok := strings.Cut(key, "/"); ok {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKey{Namespace: ns, Name: name}})
		}
	}
	return reqs
}

// rerankServerPredicate passes a ModelServer update that changes whether it is ready or what it serves.
func rerankServerPredicate() predicate.Predicate {
	return predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			o, ok1 := e.ObjectOld.(*kubemootv1alpha1.ModelServer)
			n, ok2 := e.ObjectNew.(*kubemootv1alpha1.ModelServer)
			return !ok1 || !ok2 || embeddingRelevantChange(o, n) || !reflect.DeepEqual(o.Status.Models, n.Status.Models)
		},
	}
}
