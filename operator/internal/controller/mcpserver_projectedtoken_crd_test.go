/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The MCPServer CRD in envtest: a projected ServiceAccount token has no Secret beside it.
var _ = Describe("MCPServer registry.projectedToken", func() {
	create := func(name string, reg *kubemootv1alpha1.RegistryConfig) error {
		s := &kubemootv1alpha1.MCPServer{ObjectMeta: metav1.ObjectMeta{
			Name: name + "-" + time.Now().Format("150405.000"), Namespace: "default"}}
		s.Spec.Transport = "http"
		s.Spec.ExternalEndpoint = "http://example.invalid/mcp"
		s.Spec.Registry = reg
		err := k8sClient.Create(ctx, s)
		if err == nil {
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, s) })
		}
		return err
	}
	token := &kubemootv1alpha1.ProjectedTokenSource{Audience: "kubemoot-peers/ns"}

	It("takes a token source alone, with the default lifetime", func() {
		Expect(create("sat-ok", &kubemootv1alpha1.RegistryConfig{ProjectedToken: token})).To(Succeed())
	})

	It("refuses a token source beside a Secret", func() {
		err := create("sat-both", &kubemootv1alpha1.RegistryConfig{ProjectedToken: token, AuthSecretRef: "s"})
		Expect(err).To(MatchError(ContainSubstring("mutually exclusive")))
	})

	It("refuses an empty audience and a lifetime out of bounds", func() {
		Expect(create("sat-aud", &kubemootv1alpha1.RegistryConfig{
			ProjectedToken: &kubemootv1alpha1.ProjectedTokenSource{}})).NotTo(Succeed())
		short := int64(60)
		Expect(create("sat-short", &kubemootv1alpha1.RegistryConfig{
			ProjectedToken: &kubemootv1alpha1.ProjectedTokenSource{Audience: "a", ExpirationSeconds: &short}})).NotTo(Succeed())
	})
})
