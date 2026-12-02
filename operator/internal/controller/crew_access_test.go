/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const (
	testIssuer          = "https://dex.example"
	testChatService     = "chat-service"
	wantKubernetesToken = "Kubernetes token"
	wantRequired        = "must present a verified identity"
	wantAnyoneMayAsk    = "anyone who can reach the door may ask"
)

func crewWithAccess(access *kubemootv1alpha1.DiscussionAccess) *kubemootv1alpha1.Moot {
	return mootWithAccess("ns", access)
}

// envForMoot is the environment of the door of the Moot; a nil Moot is a crew's own door in a
// namespace that has none.
func envForMoot(natsURL string, moot *kubemootv1alpha1.Moot) []corev1.EnvVar {
	if moot == nil {
		return gatewayEnv(natsURL, crewDoor(&kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: "c", Namespace: "ns"}}))
	}
	return gatewayEnv(natsURL, mootDoor(moot))
}

// An unconfigured door is told to enforce, with Kubernetes tokens checked and no
// anonymous caller: the default is identity required, and it is decided in one place.
func TestAnUnconfiguredCrewsGatewayEnforcesIdentity(t *testing.T) {
	for name, crew := range map[string]*kubemootv1alpha1.Moot{
		"no Moot":         nil,
		"no door":         {ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: kubemootv1alpha1.MootName}},
		"no access block": crewWithAccess(nil),
		"an empty access": crewWithAccess(&kubemootv1alpha1.DiscussionAccess{}),
	} {
		env := envForMoot("nats://n:4222", crew)
		for k, want := range map[string]string{
			identity.EnvEnforce: valueTrue, identity.EnvTokenReview: valueTrue, identity.EnvAllowAnonymous: valueFalse,
		} {
			if got, _ := envValue(env, k); got != want {
				t.Errorf("%s: %s = %q, want %q", name, k, got, want)
			}
		}
	}
	if rules := gatewayAccessRules(discussionAccess(crewWithAccess(nil))); len(rules) != 2 {
		t.Fatalf("the default gateway checks tokens and needs TokenReview and SubjectAccessReview: %v", rules)
	}
}

func TestAccessBecomesTheGatewaysEnvironmentAndRights(t *testing.T) {
	access := &kubemootv1alpha1.DiscussionAccess{TokenAudiences: []string{"a", "b"}}
	env := envForMoot("nats://n:4222", crewWithAccess(access))
	for name, want := range map[string]string{
		identity.EnvEnforce: valueTrue, identity.EnvTokenReview: valueTrue, identity.EnvAllowAnonymous: "false", identity.EnvTokenAudiences: "a,b",
	} {
		if got, _ := envValue(env, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if rules := gatewayAccessRules(access); len(rules) != 2 {
		t.Fatalf("a gateway that verifies tokens needs TokenReview and SubjectAccessReview: %v", rules)
	}
	off := &kubemootv1alpha1.DiscussionAccess{TokenReview: ptr.To(false), AllowAnonymous: ptr.To(true)}
	if got, _ := envValue(envForMoot("x", crewWithAccess(off)), identity.EnvAllowAnonymous); got != valueTrue {
		t.Errorf("allowAnonymous = %q", got)
	}
	if rules := gatewayAccessRules(off); len(rules) != 0 {
		t.Errorf("no review rights without token review: %v", rules)
	}
}

func envNamed(env []corev1.EnvVar, name string) []corev1.EnvVar {
	var out []corev1.EnvVar
	for _, e := range env {
		if e.Name == name {
			out = append(out, e)
		}
	}
	return out
}

func TestAuthenticationConditionFollowsWhatTheGatewayDoes(t *testing.T) {
	key := &kubemootv1alpha1.HashKeySecretRef{Name: "k"}
	oidc := &kubemootv1alpha1.OIDCVerifier{IssuerURL: testIssuer, Audience: "a"}
	svc := []kubemootv1alpha1.ServiceTokenVerifier{{Name: testChatService, VerifyURL: "https://chat.example/me"}}
	yes, no := ptr.To(true), ptr.To(false)
	cases := map[string]struct {
		access   *kubemootv1alpha1.DiscussionAccess
		status   metav1.ConditionStatus
		reason   string
		contains []string
	}{
		"absent access: identity required, with the way out": {nil, metav1.ConditionTrue, reasonRequired,
			[]string{wantRequired, wantKubernetesToken, "not set", "allowAnonymous: true"}},
		"empty access": {&kubemootv1alpha1.DiscussionAccess{}, metav1.ConditionTrue, reasonRequired,
			[]string{wantRequired, wantKubernetesToken}},
		"allowAnonymous only": {&kubemootv1alpha1.DiscussionAccess{AllowAnonymous: yes}, metav1.ConditionFalse, reasonAnonymous,
			[]string{wantAnyoneMayAsk, wantKubernetesToken}},
		"oidc only": {&kubemootv1alpha1.DiscussionAccess{TokenReview: no, OIDC: oidc, HashKeySecretRef: key},
			metav1.ConditionTrue, reasonRequired, []string{wantRequired, testIssuer}},
		"tokenReview only": {&kubemootv1alpha1.DiscussionAccess{TokenReview: yes}, metav1.ConditionTrue, reasonRequired,
			[]string{wantKubernetesToken}},
		"serviceTokens only": {&kubemootv1alpha1.DiscussionAccess{TokenReview: no, ServiceTokens: svc, HashKeySecretRef: key},
			metav1.ConditionTrue, reasonRequired, []string{wantRequired, testChatService}},
		"oidc plus allowAnonymous": {&kubemootv1alpha1.DiscussionAccess{TokenReview: no, OIDC: oidc, HashKeySecretRef: key, AllowAnonymous: yes},
			metav1.ConditionFalse, reasonAnonymous, []string{wantAnyoneMayAsk, testIssuer}},
		"no token review, anonymous allowed: verifies nothing": {
			&kubemootv1alpha1.DiscussionAccess{TokenReview: no, AllowAnonymous: yes}, metav1.ConditionFalse, reasonAnonymous,
			[]string{wantAnyoneMayAsk}},
		"nothing verifiable and no anonymous: unreachable": {&kubemootv1alpha1.DiscussionAccess{TokenReview: no},
			metav1.ConditionFalse, reasonClosed, []string{"refuses every request", "unreachable"}},
	}
	for name, tc := range cases {
		moot := crewWithAccess(tc.access)
		reconcileAuthentication(moot, nil)
		c := meta.FindStatusCondition(moot.Status.Conditions, kubemootv1alpha1.MootConditionAuthentication)
		if c == nil || c.Status != tc.status || c.Reason != tc.reason {
			t.Errorf("%s: %+v", name, c)
			continue
		}
		for _, want := range tc.contains {
			if !strings.Contains(c.Message, want) {
				t.Errorf("%s: %q not in %q", name, want, c.Message)
			}
		}
	}
}

// Only an absent access block gets the hint to set one: a crew that chose its access does
// not need telling.
func TestOnlyAnAbsentAccessBlockIsToldToSetOne(t *testing.T) {
	declared := crewWithAccess(&kubemootv1alpha1.DiscussionAccess{})
	reconcileAuthentication(declared, nil)
	if c := meta.FindStatusCondition(declared.Status.Conditions, kubemootv1alpha1.MootConditionAuthentication); strings.Contains(c.Message, "not set") {
		t.Errorf("a declared access block is told to set one: %q", c.Message)
	}
}

// The refusal matrix of the door the operator configures: whatever the Crew says, a request
// with no token is refused unless allowAnonymous is set, and a typo that drops a field leaves
// the default, which refuses.
func TestTheDoorRefusesACallerWithNoTokenUnlessAnonymousIsAllowed(t *testing.T) {
	client := func() (kubernetes.Interface, error) { return fake.NewSimpleClientset(), nil }
	yes, no := ptr.To(true), ptr.To(false)
	for name, tc := range map[string]struct {
		access  *kubemootv1alpha1.DiscussionAccess
		refused bool
	}{
		"no value":           {nil, true},
		"empty":              {&kubemootv1alpha1.DiscussionAccess{}, true},
		"tokenReview only":   {&kubemootv1alpha1.DiscussionAccess{TokenReview: yes}, true},
		"nothing verifiable": {&kubemootv1alpha1.DiscussionAccess{TokenReview: no}, true},
		"allowAnonymous":     {&kubemootv1alpha1.DiscussionAccess{AllowAnonymous: yes}, false},
		"allowAnonymous off": {&kubemootv1alpha1.DiscussionAccess{AllowAnonymous: no}, true},
	} {
		env := envForMoot("nats://n:4222", crewWithAccess(tc.access))
		s, err := identity.FromEnv(func(n string) string { v, _ := envValue(env, n); return v }, client)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_, err = s.Authenticator.Authenticate(httptest.NewRequest("GET", "/", nil))
		if refused := err != nil; refused != tc.refused {
			t.Errorf("%s: refused = %v, want %v (%v)", name, refused, tc.refused, err)
		}
	}
}

// The operator writes the environment and the gateway reads it with FromEnv: a round trip
// proves the two agree on every name, so a rename cannot leave a gateway running open.
func TestTheGatewayEnvironmentRoundTripsThroughFromEnv(t *testing.T) {
	client := func() (kubernetes.Interface, error) { return fake.NewSimpleClientset(), nil }
	getenv := func(access *kubemootv1alpha1.DiscussionAccess) func(string) string {
		env := envForMoot("nats://n:4222", crewWithAccess(access))
		return func(name string) string { v, _ := envValue(env, name); return v }
	}
	def, err := identity.FromEnv(getenv(nil), client)
	if err != nil || !def.Authenticator.Enforcing() || def.Authorizer == nil {
		t.Fatalf("an unconfigured crew must verify callers: %+v, %v", def, err)
	}
	set, err := identity.FromEnv(getenv(&kubemootv1alpha1.DiscussionAccess{TokenAudiences: []string{"gw"}}), client)
	if err != nil || !set.Authenticator.Enforcing() || set.Authorizer == nil {
		t.Fatalf("a configured crew must verify: %+v, %v", set, err)
	}
	if _, err := set.Authenticator.Authenticate(httptest.NewRequest("GET", "/", nil)); err == nil {
		t.Fatal("a request with no token must be refused when anonymous is not allowed")
	}
	closed, err := identity.FromEnv(getenv(&kubemootv1alpha1.DiscussionAccess{TokenReview: ptr.To(false)}), client)
	if err != nil || !closed.Authenticator.Enforcing() {
		t.Fatalf("a closed crew still enforces: %+v, %v", closed, err)
	}
}
