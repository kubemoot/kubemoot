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

// ragsource_rerank.go wires a RAGSource's spec.rerank to the Go query service: the registry entry
// carries where to reach the reranker and in which protocol, and two conditions say what is so. Only
// the Go engine reranks; with the Python engine (kept for one more release) the RAGSource is served
// without reranking and RerankUnsupported says so. A reranker that is not ready leaves the source
// serving vector order, and RerankReady says so.
package controller

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// conditionRerankReady is True when the source's reranker is ready and in the registry.
	conditionRerankReady = "RerankReady"
	// conditionRerankUnsupported is True when the query service the cluster runs cannot rerank.
	conditionRerankUnsupported = "RerankUnsupported"
	// defaultRerankCandidates is how many passages are fetched for the reranker when the spec says none.
	defaultRerankCandidates = 20
)

// queryRegistryRerank says how a source's candidates are reranked.
type queryRegistryRerank struct {
	Endpoint   string `json:"endpoint"`
	Model      string `json:"model"`
	Protocol   string `json:"protocol"`
	Candidates int    `json:"candidates"`
}

// findRerankModel finds the RerankModel by name in the namespace, else anywhere in the cluster; nil
// without an error when there is none.
func findRerankModel(ctx context.Context, c client.Reader, namespace, name string) (*kubemootv1alpha1.RerankModel, error) {
	rm := &kubemootv1alpha1.RerankModel{}
	err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, rm)
	if err == nil {
		return rm, nil
	}
	if !errors.IsNotFound(err) {
		return nil, err
	}
	var list kubemootv1alpha1.RerankModelList
	if err := c.List(ctx, &list); err != nil {
		return nil, err
	}
	for i := range list.Items {
		if list.Items[i].Name == name {
			return &list.Items[i], nil
		}
	}
	return nil, nil
}

// registryRerank is the rerank part of the registry entry of a RAGSource: nil when it asks for none or
// its reranker is not ready.
func registryRerank(rs *kubemootv1alpha1.RAGSource, rm *kubemootv1alpha1.RerankModel) *queryRegistryRerank {
	if rs.Spec.Rerank == nil || rm == nil || !rm.Status.Ready || rm.Status.Endpoint == "" {
		return nil
	}
	candidates := int(rs.Spec.Rerank.Candidates)
	if candidates <= 0 {
		candidates = defaultRerankCandidates
	}
	return &queryRegistryRerank{
		Endpoint: rm.Status.Endpoint, Model: rm.Spec.Model, Protocol: string(rm.Status.Protocol), Candidates: min(candidates, maxRegistryTopK),
	}
}

// setRerankConditions records whether the RAGSource's reranking works, on the status the reconcile
// writes.
func (r *RAGSourceReconciler) setRerankConditions(ctx context.Context, rs *kubemootv1alpha1.RAGSource) {
	if rs.Spec.Rerank == nil {
		meta.RemoveStatusCondition(&rs.Status.Conditions, conditionRerankReady)
		meta.RemoveStatusCondition(&rs.Status.Conditions, conditionRerankUnsupported)
		return
	}
	if r.queryEngine() != kubemootv1alpha1.QueryServiceEngineGo {
		meta.RemoveStatusCondition(&rs.Status.Conditions, conditionRerankReady)
		setRerankCondition(rs, conditionRerankUnsupported, metav1.ConditionTrue, "PythonEngine",
			"The Python query service does not rerank: this RAGSource is served in vector order. Set spec.queryService.engine to go in the KubemootConfig to rerank")
		return
	}
	meta.RemoveStatusCondition(&rs.Status.Conditions, conditionRerankUnsupported)
	rm, err := findRerankModel(ctx, r.Client, rs.Namespace, rs.Spec.Rerank.ModelRef)
	status, reason, message := rerankState(rs, rm, err)
	setRerankCondition(rs, conditionRerankReady, status, reason, message)
}

// rerankState says whether the reranker of a source is usable.
func rerankState(rs *kubemootv1alpha1.RAGSource, rm *kubemootv1alpha1.RerankModel, err error) (metav1.ConditionStatus, string, string) {
	name := rs.Spec.Rerank.ModelRef
	switch {
	case err != nil:
		return metav1.ConditionFalse, phaseError, fmt.Sprintf("RerankModel '%s' cannot be read: %v; searches are served in vector order", name, err)
	case rm == nil:
		return metav1.ConditionFalse, "NotFound", fmt.Sprintf("RerankModel '%s' not found; searches are served in vector order", name)
	case !rm.Status.Ready:
		return metav1.ConditionFalse, "NotReady", fmt.Sprintf("RerankModel '%s' is not ready (%s); searches are served in vector order", name, rm.Status.Message)
	}
	return metav1.ConditionTrue, "Ready", fmt.Sprintf("Searches are reranked by %s", rm.Spec.Model)
}

func setRerankCondition(rs *kubemootv1alpha1.RAGSource, kind string, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&rs.Status.Conditions, metav1.Condition{
		Type: kind, Status: status, Reason: reason, Message: message, ObservedGeneration: rs.Generation,
	})
}

// ragSourcesOfRerankModel maps a RerankModel to the RAGSources that rerank with it.
func (r *RAGSourceReconciler) ragSourcesOfRerankModel(ctx context.Context, obj client.Object) []reconcile.Request {
	var list kubemootv1alpha1.RAGSourceList
	if err := r.List(ctx, &list); err != nil {
		return nil
	}
	var reqs []reconcile.Request
	for i := range list.Items {
		if rr := list.Items[i].Spec.Rerank; rr != nil && rr.ModelRef == obj.GetName() {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
		}
	}
	return reqs
}

// rerankModelPredicate passes a RerankModel update that changes whether it is ready or where it is served.
func rerankModelPredicate() predicate.Predicate {
	return predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			o, ok1 := e.ObjectOld.(*kubemootv1alpha1.RerankModel)
			n, ok2 := e.ObjectNew.(*kubemootv1alpha1.RerankModel)
			return !ok1 || !ok2 || o.Status.Ready != n.Status.Ready || o.Status.Endpoint != n.Status.Endpoint ||
				o.Status.Protocol != n.Status.Protocol || o.Spec.Model != n.Spec.Model
		},
	}
}
