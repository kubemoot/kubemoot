/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// These specs run against the real CRD in envtest: the schema refuses a malformed
// cluster-wide time scale and fills in the default of 1.
var _ = Describe("KubemootConfig spec.timeScale", func() {
	gvk := kubemootv1alpha1.GroupVersion.WithKind("KubemootConfig")
	ctx := context.Background()

	config := func(name string, spec map[string]any) *unstructured.Unstructured {
		u := &unstructured.Unstructured{Object: map[string]any{tierCRDSpec: spec}}
		u.SetGroupVersionKind(gvk)
		u.SetName(name)
		return u
	}

	DescribeTable("accepts",
		func(name, scale string) {
			u := config("ts-ok-"+name, map[string]any{"timeScale": scale})
			Expect(k8sClient.Create(ctx, u)).To(Succeed())
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, u) })
		},
		Entry("a whole number", "whole", "2"),
		Entry("a fraction", "fraction", "0.5"),
		Entry("a decimal", "decimal", "2.5"),
	)

	DescribeTable("refuses",
		func(scale string) {
			err := k8sClient.Create(ctx, config("ts-bad", map[string]any{"timeScale": scale}))
			Expect(err).To(HaveOccurred())
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), err.Error())
		},
		Entry("zero", "0"),
		Entry("a negative", "-2"),
		Entry("words", "fast"),
		Entry("an exponent", "1e2"),
		Entry("a comma", "1,5"),
	)

	It("defaults to 1 when left out", func() {
		u := config("ts-default", map[string]any{})
		Expect(k8sClient.Create(ctx, u)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, u) })
		got := &unstructured.Unstructured{}
		got.SetGroupVersionKind(gvk)
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: u.GetName()}, got)).To(Succeed())
		scale, _, _ := unstructured.NestedString(got.Object, "spec", "timeScale")
		Expect(scale).To(Equal("1"))
	})
})
