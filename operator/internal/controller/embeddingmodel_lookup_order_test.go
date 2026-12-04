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

const (
	lookupModelName = "nomic-embed"
	lookupFirstNS   = "aaa"
	lookupMiddleNS  = "mmm"
)

func embeddingIn(ns string) *kubemootv1alpha1.EmbeddingModel {
	return &kubemootv1alpha1.EmbeddingModel{
		ObjectMeta: metav1.ObjectMeta{Name: lookupModelName, Namespace: ns},
		Spec:       kubemootv1alpha1.EmbeddingModelSpec{Model: embedTestModel},
	}
}

func lookupFrom(t *testing.T, asker string, objs ...client.Object) string {
	t.Helper()
	t.Setenv("OPERATOR_NAMESPACE", defaultOperatorNamespace)
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(objs...).Build()
	em, err := findEmbeddingModel(context.Background(), cl, asker, lookupModelName)
	if err != nil {
		t.Fatal(err)
	}
	if em == nil {
		return ""
	}
	return em.Namespace
}

func TestEmbeddingModelLookupOrder(t *testing.T) {
	cases := []struct {
		name  string
		asker string
		have  []string
		want  string
	}{
		{"the asking namespace's own model wins over the operator's", gwEmbedNS, []string{gwEmbedNS, defaultOperatorNamespace, lookupFirstNS}, gwEmbedNS},
		{"the operator's namespace is next", gwEmbedNS, []string{defaultOperatorNamespace, lookupFirstNS}, defaultOperatorNamespace},
		{"another tenant's model is never used, whatever its name sorts to", gwEmbedNS, []string{lookupFirstNS, lookupMiddleNS, selCrew}, ""},
		{"a namespace with no model and none in the operator's finds nothing", gwEmbedNS, nil, ""},
		{"the operator's own namespace asks and finds its model", defaultOperatorNamespace, []string{defaultOperatorNamespace, lookupFirstNS}, defaultOperatorNamespace},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var objs []client.Object
			for _, ns := range tc.have {
				objs = append(objs, embeddingIn(ns))
			}
			if got := lookupFrom(t, tc.asker, objs...); got != tc.want {
				t.Errorf("found the model in %q, want %q", got, tc.want)
			}
		})
	}
}

// A model in the asking namespace that is not ready is still the answer: the operator's
// default is not a fallback for it, so the RAGSource waits for its own model.
func TestAnOwnModelThatIsNotReadyDoesNotFallThroughToTheOperatorsNamespace(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", defaultOperatorNamespace)
	own, def := embeddingIn(gwEmbedNS), embeddingIn(defaultOperatorNamespace)
	def.Status.Ready = true
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(own, def).Build()
	r := &RAGSourceReconciler{Client: cl}
	rs := &kubemootv1alpha1.RAGSource{
		ObjectMeta: metav1.ObjectMeta{Name: "rs", Namespace: gwEmbedNS},
		Spec:       kubemootv1alpha1.RAGSourceSpec{EmbeddingModelRef: lookupModelName},
	}
	em, err := r.resolveEmbeddingModel(context.Background(), rs)
	if err != nil || em != nil {
		t.Errorf("got %v %v, want (nil, nil): found but not ready, so the RAGSource waits", em, err)
	}
}

func TestAMissingModelNamesBothNamespaces(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", defaultOperatorNamespace)
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(embeddingIn(lookupFirstNS)).Build()
	r := &RAGSourceReconciler{Client: cl}
	rs := &kubemootv1alpha1.RAGSource{
		ObjectMeta: metav1.ObjectMeta{Name: "rs", Namespace: gwEmbedNS},
		Spec:       kubemootv1alpha1.RAGSourceSpec{EmbeddingModelRef: lookupModelName},
	}
	_, err := r.resolveEmbeddingModel(context.Background(), rs)
	if err == nil || !strings.Contains(err.Error(), "'"+gwEmbedNS+"'") || !strings.Contains(err.Error(), "'"+defaultOperatorNamespace+"'") {
		t.Errorf("got %v, want an error that names both namespaces", err)
	}
}

func TestEmbeddingModelLookupIgnoresAnotherName(t *testing.T) {
	other := embeddingIn(defaultOperatorNamespace)
	other.Name = "something-else"
	t.Setenv("OPERATOR_NAMESPACE", defaultOperatorNamespace)
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(other).Build()
	if em, err := findEmbeddingModel(context.Background(), cl, gwEmbedNS, lookupModelName); err != nil || em != nil {
		t.Errorf("got %v %v, want no model: a different name is a different model", em, err)
	}
}
