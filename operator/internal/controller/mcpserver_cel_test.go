/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The MCPServer CRD rejects more than one of image, externalEndpoint, and
// kubemootImage, and a tool argument rule whose pattern is not valid RE2, at the
// API server, so the rules hold even where the admission webhook is not installed.
var _ = Describe("MCPServer admission validation", func() {
	create := func(name string, spec kubemootv1alpha1.MCPServerSpec) error {
		ms := &kubemootv1alpha1.MCPServer{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
			Spec:       spec,
		}
		err := k8sClient.Create(ctx, ms)
		if err == nil {
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, ms) })
		}
		return err
	}

	It("accepts kubemootImage alone", func() {
		Expect(create("cel-kubemoot-only", kubemootv1alpha1.MCPServerSpec{
			KubemootImage: kubemootv1alpha1.KubemootImageWorkspaceAccess,
		})).To(Succeed())
	})

	It("rejects kubemootImage with image", func() {
		err := create("cel-image-and-kubemoot", kubemootv1alpha1.MCPServerSpec{
			Image:         "registry/mcp:1",
			KubemootImage: kubemootv1alpha1.KubemootImageWorkspaceAccess,
		})
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
		Expect(err.Error()).To(ContainSubstring("mutually exclusive"))
	})

	It("rejects kubemootImage with externalEndpoint", func() {
		err := create("cel-external-and-kubemoot", kubemootv1alpha1.MCPServerSpec{
			ExternalEndpoint: "http://external:9000",
			KubemootImage:    kubemootv1alpha1.KubemootImageWorkspaceAccess,
		})
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
	})

	It("rejects a kubemootImage name the operator does not know", func() {
		err := create("cel-unknown-name", kubemootv1alpha1.MCPServerSpec{KubemootImage: unknownImage})
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
	})

	argumentRules := func(rules ...kubemootv1alpha1.ToolArgumentRule) kubemootv1alpha1.MCPServerSpec {
		return kubemootv1alpha1.MCPServerSpec{
			KubemootImage: kubemootv1alpha1.KubemootImageWorkspaceAccess,
			ToolOverrides: []kubemootv1alpha1.ToolOverride{{
				Name: "resources_list",
				Parameters: map[string]kubemootv1alpha1.ToolParameterOverride{
					"fieldSelector": {Description: "a selector", Rules: rules},
				},
			}},
		}
	}

	It("accepts tool argument rules whose patterns are valid RE2", func() {
		Expect(create("cel-rules-valid", argumentRules(
			kubemootv1alpha1.ToolArgumentRule{Reject: "(^|,)[^=,]+(,|$)", Message: "m"},
			kubemootv1alpha1.ToolArgumentRule{Reject: "(?i)=~|!~|[<>]", Message: "m"},
		))).To(Succeed())
	})

	It("rejects a tool argument rule whose pattern does not compile", func() {
		for i, bad := range []string{"(", "[a-", "*x", "a{2,1}", "a**", `\1`} {
			err := create(fmt.Sprintf("cel-rules-bad-%d", i), argumentRules(
				kubemootv1alpha1.ToolArgumentRule{Reject: bad, Message: "m"}))
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "pattern %q: %v", bad, err)
			Expect(err.Error()).To(ContainSubstring("valid RE2"), "pattern %q", bad)
		}
	})

	It("rejects an empty rule message and more than 16 rules on one parameter", func() {
		Expect(create("cel-rules-nomsg", argumentRules(
			kubemootv1alpha1.ToolArgumentRule{Reject: "x"}))).NotTo(Succeed())
		many := make([]kubemootv1alpha1.ToolArgumentRule, 17)
		for i := range many {
			many[i] = kubemootv1alpha1.ToolArgumentRule{Reject: "x", Message: "m"}
		}
		Expect(create("cel-rules-many", argumentRules(many...))).NotTo(Succeed())
	})
})

var _ = Describe("MCPServer isolatedExecution validation", func() {
	create := func(name string, spec kubemootv1alpha1.MCPServerSpec) error {
		ms := &kubemootv1alpha1.MCPServer{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"}, Spec: spec}
		err := k8sClient.Create(ctx, ms)
		if err == nil {
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, ms) })
		}
		return err
	}
	isolated := func(token bool, account string, transport kubemootv1alpha1.MCPTransport) kubemootv1alpha1.MCPServerSpec {
		return kubemootv1alpha1.MCPServerSpec{
			Image: "registry/sandbox:1", Transport: transport, ServiceAccountName: account,
			IsolatedExecution: &kubemootv1alpha1.IsolatedExecution{ClusterAccess: token},
		}
	}

	It("refuses a caller credential beside the operator's caller key", func() {
		registries := []*kubemootv1alpha1.RegistryConfig{
			{AuthSecretRef: "mine"},
			{ProjectedToken: &kubemootv1alpha1.ProjectedTokenSource{Audience: "a"}},
			{CallerCredential: &kubemootv1alpha1.CallerCredential{Mode: kubemootv1alpha1.CallerCredentialRequired, Verifier: "v"}},
		}
		for i, registry := range registries {
			spec := isolated(false, "", kubemootv1alpha1.TransportHTTP)
			spec.Registry = registry
			Expect(create(fmt.Sprintf("cel-isolated-credential-%d", i), spec)).
				To(MatchError(ContainSubstring("caller key")))
		}
	})

	It("accepts it over http, with or without the token", func() {
		Expect(create("cel-isolated", isolated(false, "", kubemootv1alpha1.TransportHTTP))).To(Succeed())
		Expect(create("cel-isolated-token", isolated(true, "reader", kubemootv1alpha1.TransportHTTP))).To(Succeed())
	})

	It("rejects it over stdio", func() {
		err := create("cel-isolated-stdio", isolated(false, "", kubemootv1alpha1.TransportStdio))
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
		Expect(err.Error()).To(ContainSubstring("needs transport http"))
	})

	It("rejects the token without a ServiceAccount", func() {
		err := create("cel-isolated-no-account", isolated(true, "", kubemootv1alpha1.TransportHTTP))
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
		Expect(err.Error()).To(ContainSubstring("needs serviceAccountName"))
	})

	It("refuses callsTools beside it, and default or an external endpoint with callsTools", func() {
		spec := isolated(false, "", kubemootv1alpha1.TransportHTTP)
		spec.CallsTools = []string{"everything/echo"}
		Expect(create("cel-isolated-calls", spec)).To(MatchError(ContainSubstring("cannot be set with isolatedExecution")))
		Expect(create("cel-calls-default", kubemootv1alpha1.MCPServerSpec{Image: "registry/mcp:1",
			ServiceAccountName: "default", CallsTools: []string{"echo"}})).To(MatchError(ContainSubstring("never default")))
		Expect(create("cel-calls-external", kubemootv1alpha1.MCPServerSpec{ExternalEndpoint: "http://external:9000",
			CallsTools: []string{"echo"}})).To(MatchError(ContainSubstring("not externalEndpoint")))
	})
})
