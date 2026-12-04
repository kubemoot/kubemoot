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

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const lookupRerankName = "bge-reranker"

func rerankIn(ns string, ready bool) *kubemootv1alpha1.RerankModel {
	rm := &kubemootv1alpha1.RerankModel{ObjectMeta: metav1.ObjectMeta{Name: lookupRerankName, Namespace: ns}}
	rm.Status.Ready = ready
	return rm
}

func rerankingSource() *kubemootv1alpha1.RAGSource {
	return &kubemootv1alpha1.RAGSource{
		ObjectMeta: metav1.ObjectMeta{Name: "rs", Namespace: gwEmbedNS},
		Spec:       kubemootv1alpha1.RAGSourceSpec{Rerank: &kubemootv1alpha1.RerankConfig{ModelRef: lookupRerankName}},
	}
}

func TestRerankModelLookupOrder(t *testing.T) {
	cases := []struct {
		name string
		have []client.Object
		want string
	}{
		{"the asking namespace's own model wins over the operator's", []client.Object{rerankIn(gwEmbedNS, true), rerankIn(defaultOperatorNamespace, true)}, gwEmbedNS},
		{"the operator's namespace is next", []client.Object{rerankIn(defaultOperatorNamespace, true), rerankIn(lookupFirstNS, true)}, defaultOperatorNamespace},
		{"another tenant's model is never used", []client.Object{rerankIn(lookupFirstNS, true), rerankIn(lookupMiddleNS, true)}, ""},
		{"no model anywhere finds nothing", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OPERATOR_NAMESPACE", defaultOperatorNamespace)
			cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(tc.have...).Build()
			rm, err := findRerankModel(context.Background(), cl, gwEmbedNS, lookupRerankName)
			got := ""
			if rm != nil {
				got = rm.Namespace
			}
			if err != nil || got != tc.want {
				t.Errorf("found the model in %q (%v), want %q", got, err, tc.want)
			}
		})
	}
}

// An own model that is not ready is the answer, so the source is served in vector order rather
// than by the operator's reranker.
func TestAnOwnRerankModelThatIsNotReadyDoesNotFallThroughToTheOperatorsNamespace(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", defaultOperatorNamespace)
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(rerankIn(gwEmbedNS, false), rerankIn(defaultOperatorNamespace, true)).Build()
	rm, err := findRerankModel(context.Background(), cl, gwEmbedNS, lookupRerankName)
	if err != nil || rm == nil || rm.Namespace != gwEmbedNS {
		t.Fatalf("found %v (%v), want the asking namespace's model", rm, err)
	}
	status, reason, _ := rerankState(rerankingSource(), rm, nil)
	if status != metav1.ConditionFalse || reason != "NotReady" {
		t.Errorf("state = %v %s, want False NotReady", status, reason)
	}
}

func TestAMissingRerankModelNamesBothNamespaces(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", defaultOperatorNamespace)
	status, reason, msg := rerankState(rerankingSource(), nil, nil)
	if status != metav1.ConditionFalse || reason != "NotFound" ||
		!strings.Contains(msg, "'"+gwEmbedNS+"'") || !strings.Contains(msg, "'"+defaultOperatorNamespace+"'") {
		t.Errorf("state = %v %s %q, want NotFound naming both namespaces", status, reason, msg)
	}
}
