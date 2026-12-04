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
		{"the asking namespace's own model wins over the operator's and any other", gwEmbedNS, []string{gwEmbedNS, defaultOperatorNamespace, lookupFirstNS}, gwEmbedNS},
		{"the operator's namespace wins over any other namespace", gwEmbedNS, []string{defaultOperatorNamespace, lookupFirstNS, selCrew}, defaultOperatorNamespace},
		{"another namespace is the fallback, the first in sorted order, whatever order they were made in", gwEmbedNS, []string{selCrew, lookupMiddleNS, lookupFirstNS}, lookupFirstNS},
		{"a namespace with no model of that name and none elsewhere finds nothing", gwEmbedNS, nil, ""},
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

func TestEmbeddingModelLookupIgnoresAnotherName(t *testing.T) {
	other := embeddingIn(defaultOperatorNamespace)
	other.Name = "something-else"
	t.Setenv("OPERATOR_NAMESPACE", defaultOperatorNamespace)
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(other).Build()
	if em, err := findEmbeddingModel(context.Background(), cl, gwEmbedNS, lookupModelName); err != nil || em != nil {
		t.Errorf("got %v %v, want no model: a different name is a different model", em, err)
	}
}
