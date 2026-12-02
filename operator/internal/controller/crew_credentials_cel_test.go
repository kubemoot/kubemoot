/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// askExpertsTool names the tool the tool requirement tests use.
const askExpertsTool = "ask_experts"

// The Moot and MCPServer CRDs hold the rules of the per-person fields at the API server, so
// they hold where the admission webhook is not installed, and every field is optional.
var _ = Describe("Per-person access admission validation", func() {
	createObj := func(obj client.Object) error {
		err := k8sClient.Create(ctx, obj)
		if err == nil {
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, obj) })
		}
		return err
	}
	// A namespace holds one Moot, so each case is a Moot in a namespace of its own; the namespace of
	// the last case is kept for the ones that read it back.
	var lastNamespace string
	mootIn := func(door *kubemootv1alpha1.MootDoor) error {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "per-person-"}}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		lastNamespace = ns.Name
		return createObj(&kubemootv1alpha1.Moot{
			ObjectMeta: metav1.ObjectMeta{Name: kubemootv1alpha1.MootName, Namespace: ns.Name},
			Spec:       kubemootv1alpha1.MootSpec{Door: door},
		})
	}
	crewWith := func(_ string, access *kubemootv1alpha1.DiscussionAccess) error {
		return mootIn(&kubemootv1alpha1.MootDoor{Access: access})
	}
	hashKey := &kubemootv1alpha1.HashKeySecretRef{Name: "hash"}
	verifier := func(mutate func(*kubemootv1alpha1.ServiceTokenVerifier)) *kubemootv1alpha1.DiscussionAccess {
		v := kubemootv1alpha1.ServiceTokenVerifier{Name: "oreilly", VerifyURL: credVerifyURL, SubjectClaim: "upstream_claims.sub"}
		mutate(&v)
		return &kubemootv1alpha1.DiscussionAccess{ServiceTokens: []kubemootv1alpha1.ServiceTokenVerifier{v}, HashKeySecretRef: hashKey}
	}
	invalid := func(err error, substring string) {
		GinkgoHelper()
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
		Expect(err.Error()).To(ContainSubstring(substring))
	}

	Describe("Moot spec.door.identity", func() {
		crewWithIdentity := func(_ string, access *kubemootv1alpha1.DiscussionAccess, expose bool) error {
			return mootIn(&kubemootv1alpha1.MootDoor{
				Access: access, Identity: &kubemootv1alpha1.DiscussionIdentity{ExposeToAgents: expose}})
		}

		It("accepts exposeToAgents with access, and leaves it off by default", func() {
			Expect(crewWithIdentity("cel-id-on", &kubemootv1alpha1.DiscussionAccess{}, true)).To(Succeed())
			Expect(crewWithIdentity("cel-id-off", nil, false)).To(Succeed())
			got := &kubemootv1alpha1.Moot{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: lastNamespace, Name: kubemootv1alpha1.MootName}, got)).To(Succeed())
			Expect(got.Spec.Door.Identity.ExposeToAgents).To(BeFalse())
		})

		It("accepts exposeToAgents on a Moot with no access block: identity is required by default", func() {
			Expect(crewWithIdentity("cel-id-noaccess", nil, true)).To(Succeed())
		})
	})

	Describe("Moot spec.door.access.serviceTokens", func() {
		It("is optional: a crew with no access, or access with no verifier, is accepted as before", func() {
			Expect(crewWith("cel-st-none", nil)).To(Succeed())
			Expect(crewWith("cel-st-empty", &kubemootv1alpha1.DiscussionAccess{})).To(Succeed())
		})

		It("defaults a verifier to McpInitialize, 300 seconds, AnyAccepted, and no pass to tools", func() {
			Expect(crewWith("cel-st-defaults", verifier(func(*kubemootv1alpha1.ServiceTokenVerifier) {}))).To(Succeed())
			got := &kubemootv1alpha1.Moot{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: lastNamespace, Name: kubemootv1alpha1.MootName}, got)).To(Succeed())
			v := got.Spec.Door.Access.ServiceTokens[0]
			Expect(v.VerifyMethod).To(Equal("McpInitialize"))
			Expect(v.MaxCacheSeconds).To(Equal(int32(300)))
			Expect(v.Authorize).To(Equal("AnyAccepted"))
			Expect(v.PassToTools).To(BeFalse())
			Expect(got.Spec.Door.Access.HashKeySecretRef.Key).To(Equal("hash-key"))
		})

		It("accepts the full form", func() {
			Expect(crewWith("cel-st-full", verifier(func(v *kubemootv1alpha1.ServiceTokenVerifier) {
				v.PassToTools = true
				v.MaxCacheSeconds = 900
				v.Audiences = []string{"a"}
				v.Authorize = "Subjects"
				v.Subjects = []string{"u1"}
			}))).To(Succeed())
		})

		It("rejects a verifyURL that is not https", func() {
			invalid(crewWith("cel-st-http", verifier(func(v *kubemootv1alpha1.ServiceTokenVerifier) {
				v.VerifyURL = "http://api.example.com/mcp"
			})), "verifyURL")
		})

		It("rejects a name that is not a DNS label, and the Kubernetes issuer", func() {
			invalid(crewWith("cel-st-name", verifier(func(v *kubemootv1alpha1.ServiceTokenVerifier) { v.Name = "O'Reilly" })), "name")
			invalid(crewWith("cel-st-k8s", verifier(func(v *kubemootv1alpha1.ServiceTokenVerifier) { v.Name = credKubernetesName })), "issuer")
		})

		It("rejects a duplicate name", func() {
			access := verifier(func(v *kubemootv1alpha1.ServiceTokenVerifier) { v.Audiences = []string{"a"} })
			access.ServiceTokens = append(access.ServiceTokens, access.ServiceTokens[0])
			err := crewWith("cel-st-dup", access)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
			Expect(err.Error()).To(ContainSubstring("Duplicate"))
		})

		It("rejects a claim path that is not dotted words", func() {
			invalid(crewWith("cel-st-claim", verifier(func(v *kubemootv1alpha1.ServiceTokenVerifier) {
				v.SubjectClaim = "upstream_claims..sub"
			})), "subjectClaim")
		})

		It("rejects a cache bound outside 1 to 900", func() {
			invalid(crewWith("cel-st-cache", verifier(func(v *kubemootv1alpha1.ServiceTokenVerifier) { v.MaxCacheSeconds = 901 })), "maxCacheSeconds")
		})

		It("rejects Subjects with no subject, and subjects without Subjects", func() {
			invalid(crewWith("cel-st-subj1", verifier(func(v *kubemootv1alpha1.ServiceTokenVerifier) {
				v.Authorize = "Subjects"
			})), "at least one subject")
			invalid(crewWith("cel-st-subj2", verifier(func(v *kubemootv1alpha1.ServiceTokenVerifier) {
				v.Subjects = []string{"u1"}
			})), "only used with authorize Subjects")
		})

		It("rejects verifiers without the hash key Secret", func() {
			access := verifier(func(*kubemootv1alpha1.ServiceTokenVerifier) {})
			access.HashKeySecretRef = nil
			invalid(crewWith("cel-st-nokey", access), "hashKeySecretRef")
		})

		It("rejects two verifiers when one has no audiences", func() {
			access := verifier(func(v *kubemootv1alpha1.ServiceTokenVerifier) { v.Audiences = []string{"a"} })
			second := access.ServiceTokens[0]
			second.Name = "second"
			second.Audiences = nil
			access.ServiceTokens = append(access.ServiceTokens, second)
			invalid(crewWith("cel-st-aud", access), "audiences")
		})
	})

	Describe("MCPServer spec.registry.callerCredential", func() {
		serverWith := func(name string, cc *kubemootv1alpha1.CallerCredential) error {
			return createObj(&kubemootv1alpha1.MCPServer{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: credNamespace},
				Spec: kubemootv1alpha1.MCPServerSpec{
					ExternalEndpoint: credExternalURL,
					Registry:         &kubemootv1alpha1.RegistryConfig{CallerCredential: cc},
				},
			})
		}
		required := func(mutate func(*kubemootv1alpha1.CallerCredential)) *kubemootv1alpha1.CallerCredential {
			cc := &kubemootv1alpha1.CallerCredential{Mode: kubemootv1alpha1.CallerCredentialRequired, Verifier: "oreilly"}
			mutate(cc)
			return cc
		}

		It("is optional and defaults to Off with no relay", func() {
			Expect(serverWith("cel-cc-none", nil)).To(Succeed())
			Expect(serverWith("cel-cc-empty", &kubemootv1alpha1.CallerCredential{})).To(Succeed())
			got := &kubemootv1alpha1.MCPServer{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: credNamespace, Name: "cel-cc-empty"}, got)).To(Succeed())
			Expect(got.Spec.Registry.CallerCredential.Mode).To(Equal(kubemootv1alpha1.CallerCredentialOff))
			Expect(got.Spec.Registry.CallerCredential.RelayContext).To(BeFalse())
		})

		It("accepts https fallbacks and loopback http", func() {
			Expect(serverWith("cel-cc-ok", required(func(cc *kubemootv1alpha1.CallerCredential) {
				cc.OnForbidden = []string{credVerifyURL, "http://localhost:8080/mcp", "http://127.0.0.1/mcp", "http://[::1]:9/mcp"}
			}))).To(Succeed())
		})

		It("rejects an onForbidden endpoint that is plain http to a non-loopback host", func() {
			for i, bad := range []string{"http://api.example.com/mcp", "http://localhost.evil.example/mcp", "ftp://x", "http://127.0.0.1.evil.example/mcp"} {
				cc := required(func(cc *kubemootv1alpha1.CallerCredential) { cc.OnForbidden = []string{bad} })
				invalid(serverWith("cel-cc-bad-"+string(rune('a'+i)), cc), "https")
			}
		})

		It("rejects more than four fallbacks", func() {
			cc := required(func(cc *kubemootv1alpha1.CallerCredential) {
				cc.OnForbidden = []string{"https://a", "https://b", "https://c", "https://d", "https://e"}
			})
			Expect(apierrors.IsInvalid(serverWith("cel-cc-many", cc))).To(BeTrue())
		})

		It("accepts toolRequirements with an account and rejects them without one", func() {
			reqs := []kubemootv1alpha1.ToolRequirement{{Tool: askExpertsTool, Scopes: []string{"expert"}}}
			ok := &kubemootv1alpha1.CallerCredential{
				Mode: kubemootv1alpha1.CallerCredentialRequired, Account: "library", ToolRequirements: reqs}
			Expect(serverWith("cel-cc-req-ok", ok)).To(Succeed())
			bad := required(func(cc *kubemootv1alpha1.CallerCredential) { cc.ToolRequirements = reqs })
			invalid(serverWith("cel-cc-req-verifier", bad), "toolRequirements needs account")
		})

		It("rejects a toolRequirement with no scopes or an empty scope", func() {
			for i, scopes := range [][]string{nil, {}, {""}, {"two words"}} {
				cc := &kubemootv1alpha1.CallerCredential{Mode: kubemootv1alpha1.CallerCredentialRequired, Account: "library",
					ToolRequirements: []kubemootv1alpha1.ToolRequirement{{Tool: "t", Scopes: scopes}}}
				Expect(apierrors.IsInvalid(serverWith("cel-cc-req-bad-"+string(rune('a'+i)), cc))).To(BeTrue())
			}
		})

		It("rejects mode Required with no verifier", func() {
			invalid(serverWith("cel-cc-nover", &kubemootv1alpha1.CallerCredential{Mode: kubemootv1alpha1.CallerCredentialRequired}), "verifier")
		})

		It("rejects mode Required on a transport other than http", func() {
			err := createObj(&kubemootv1alpha1.MCPServer{
				ObjectMeta: metav1.ObjectMeta{Name: "cel-cc-sse", Namespace: credNamespace},
				Spec: kubemootv1alpha1.MCPServerSpec{
					ExternalEndpoint: credExternalURL, Transport: kubemootv1alpha1.TransportSSE,
					Registry: &kubemootv1alpha1.RegistryConfig{CallerCredential: required(func(*kubemootv1alpha1.CallerCredential) {})},
				},
			})
			invalid(err, "transport http")
		})

		It("rejects a mode that is not Off or Required", func() {
			Expect(apierrors.IsInvalid(serverWith("cel-cc-mode", &kubemootv1alpha1.CallerCredential{Mode: "Sometimes"}))).To(BeTrue())
		})
	})
})
