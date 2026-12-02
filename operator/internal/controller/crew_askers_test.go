/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const (
	askersHop      = "liaison"
	askersHash     = "hash"
	askersNS       = "askers-ns"
	askersPDPHost  = "pdp.example.org"
	askersPDP      = "https://" + askersPDPHost + "/x"
	askersTokenKey = "pdp-token"
)

const malformedPEM = "-----BEGIN PUBLIC KEY-----\nMFkw\n-----END PUBLIC KEY-----\n"

func validHopKey(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func hopAccess(key string, rule *kubemootv1alpha1.AskerRule) *kubemootv1alpha1.DiscussionAccess {
	return &kubemootv1alpha1.DiscussionAccess{
		TokenReview:      ptr.To(false),
		TrustedHops:      []kubemootv1alpha1.TrustedHop{{Name: askersHop, PublicKeys: []string{key}}},
		Askers:           rule,
		HashKeySecretRef: &kubemootv1alpha1.HashKeySecretRef{Name: askersHash},
	}
}

func crewWithHops(access *kubemootv1alpha1.DiscussionAccess) *kubemootv1alpha1.Moot {
	return mootWithAccess(askersNS, access)
}

func authCondition(moot *kubemootv1alpha1.Moot) *metav1.Condition {
	reconcileAuthentication(moot, identity.PolicyHosts{askersPDPHost})
	return meta.FindStatusCondition(moot.Status.Conditions, kubemootv1alpha1.MootConditionAuthentication)
}

var anySignedIn = &kubemootv1alpha1.AskerRule{AnySignedIn: &kubemootv1alpha1.AnySignedInAskers{}}

func TestTrustedHopsAndTheRuleBecomeTheDoorsEnvironmentForTheNamespacesCrews(t *testing.T) {
	crew := crewWithHops(hopAccess(validHopKey(t), anySignedIn))
	env := gatewayTrustedHopEnv(mootDoor(crew), nil)
	raw, ok := envValue(env, identity.EnvTrustedHops)
	if !ok {
		t.Fatalf("no hop environment: %v", env)
	}
	hops, err := identity.ParseTrustedHops(raw)
	if err != nil || len(hops) != 1 || hops[0].Name != askersHop || hops[0].Audience != identity.HopDoorAudience(askersNS) {
		t.Fatalf("hops %+v, %v", hops, err)
	}
}

func TestTheRuleIsBoundToTheNamespacesCrewsAndCarriesTheHashKey(t *testing.T) {
	env := gatewayTrustedHopEnv(mootDoor(crewWithHops(hopAccess(validHopKey(t), anySignedIn))), nil)
	rule, _ := envValue(env, identity.EnvAskers)
	if parsed, err := identity.ParseAskers(rule); err != nil || parsed.Kind() != "anySignedIn" ||
		parsed.Namespace != askersNS || parsed.Crew != identity.AnyCrew {
		t.Errorf("rule %q, %v", rule, err)
	}
	if _, ok := envValue(env, identity.EnvHashKey); !ok {
		t.Error("a rule that is not kubernetesRBAC needs the hash key")
	}
}

func TestKubernetesRBACNeedsNoHashKeyAndOthersCarryOne(t *testing.T) {
	rbac := hopAccess(validHopKey(t), &kubemootv1alpha1.AskerRule{KubernetesRBAC: &kubemootv1alpha1.KubernetesRBACAskers{}})
	rbac.HashKeySecretRef = nil
	env := gatewayTrustedHopEnv(mootDoor(crewWithHops(rbac)), nil)
	if _, ok := envValue(env, identity.EnvHashKey); ok || len(env) != 2 {
		t.Errorf("env %v", env)
	}
	other := hopAccess(validHopKey(t), anySignedIn)
	other.HashKeySecretRef = nil
	if env := gatewayTrustedHopEnv(mootDoor(crewWithHops(other)), nil); env != nil {
		t.Errorf("a rule that needs the hash key got env %v", env)
	}
}

func TestADoorWithNoTrustedHopsGetsNoHopSettings(t *testing.T) {
	if env := gatewayTrustedHopEnv(mootDoor(crewWithHops(nil)), nil); len(env) != 0 {
		t.Errorf("env %v", env)
	}
	if env := gatewayTrustedHopEnv(mootDoor(crewWithHops(&kubemootv1alpha1.DiscussionAccess{})), nil); len(env) != 0 {
		t.Errorf("env %v", env)
	}
}

func TestOnlyTheKubernetesRBACKindGetsTheSubjectAccessReviewRight(t *testing.T) {
	key := validHopKey(t)
	rbac := gatewayAccessRules(hopAccess(key, &kubemootv1alpha1.AskerRule{KubernetesRBAC: &kubemootv1alpha1.KubernetesRBACAskers{}}))
	if len(rbac) != 1 || rbac[0].Resources[0] != "subjectaccessreviews" {
		t.Fatalf("rules %v", rbac)
	}
	for name, rule := range map[string]*kubemootv1alpha1.AskerRule{
		"any":      anySignedIn,
		"account":  {ConnectedAccount: celAccount},
		"groups":   {IssuerGroups: []string{"g"}},
		"external": {External: &kubemootv1alpha1.ExternalAskers{URL: askersPDP}},
	} {
		if rules := gatewayAccessRules(hopAccess(key, rule)); len(rules) != 0 {
			t.Errorf("%s: the asker is not a Kubernetes user, rules %v", name, rules)
		}
	}
}

func TestAuthenticationConditionNamesTheTrustedHopAndWhoMayAsk(t *testing.T) {
	for want, rule := range map[string]*kubemootv1alpha1.AskerRule{
		"get on the Crew":   {KubernetesRBAC: &kubemootv1alpha1.KubernetesRBACAskers{}},
		"one of the groups": {IssuerGroups: []string{"g"}},
		"external policy":   {External: &kubemootv1alpha1.ExternalAskers{URL: askersPDP}},
		"every person":      anySignedIn,
	} {
		c := authCondition(crewWithHops(hopAccess(validHopKey(t), rule)))
		if c == nil || c.Status != metav1.ConditionTrue || c.Reason != reasonRequired || !strings.Contains(c.Message, askersHop) {
			t.Fatalf("condition %+v", c)
		}
		if !strings.Contains(strings.ToLower(c.Message), strings.ToLower(want)) && want != "every person" {
			t.Errorf("%q not in %q", want, c.Message)
		}
	}
}

func TestAMalformedTrustedHopKeyIsReportedAndNoAssertionIsAccepted(t *testing.T) {
	crew := crewWithHops(hopAccess(malformedPEM, anySignedIn))
	c := authCondition(crew)
	if c == nil || c.Status != metav1.ConditionFalse || c.Reason != reasonInvalidTrustedHops ||
		!strings.Contains(c.Message, `"liaison"`) || !strings.Contains(c.Message, "publicKeys[0]") {
		t.Fatalf("condition %+v", c)
	}
	if env := gatewayTrustedHopEnv(mootDoor(crew), nil); env != nil {
		t.Errorf("a malformed key reached the gateway: %v", env)
	}
}

func TestAnInvalidAskersRuleIsReportedAndRefusesEveryone(t *testing.T) {
	key := validHopKey(t)
	cases := map[string]*kubemootv1alpha1.DiscussionAccess{
		"no rule":             hopAccess(key, nil),
		"no kind":             hopAccess(key, &kubemootv1alpha1.AskerRule{}),
		"two kinds":           hopAccess(key, &kubemootv1alpha1.AskerRule{AnySignedIn: &kubemootv1alpha1.AnySignedInAskers{}, ConnectedAccount: "x"}),
		"undeclared account":  hopAccess(key, &kubemootv1alpha1.AskerRule{ConnectedAccount: celAccount}),
		"http decision point": hopAccess(key, &kubemootv1alpha1.AskerRule{External: &kubemootv1alpha1.ExternalAskers{URL: "http://pdp"}}),
	}
	for name, access := range cases {
		crew := crewWithHops(access)
		c := authCondition(crew)
		if c == nil || c.Status != metav1.ConditionFalse || c.Reason != reasonInvalidTrustedHops {
			t.Errorf("%s: condition %+v", name, c)
		}
		if env := gatewayTrustedHopEnv(mootDoor(crew), nil); env != nil {
			t.Errorf("%s: env %v", name, env)
		}
	}
}

func TestADeclaredConnectedAccountIsAccepted(t *testing.T) {
	crew := crewWithHops(hopAccess(validHopKey(t), &kubemootv1alpha1.AskerRule{ConnectedAccount: celAccount}))
	crew.Spec.Door.ConnectedAccounts = []kubemootv1alpha1.ConnectedAccount{{Name: celAccount}}
	if c := authCondition(crew); c == nil || c.Status != metav1.ConditionTrue {
		t.Fatalf("condition %+v", c)
	}
}

func TestExternalDecisionPointTokenComesFromItsSecret(t *testing.T) {
	rule := &kubemootv1alpha1.AskerRule{External: &kubemootv1alpha1.ExternalAskers{
		URL: askersPDP, TokenSecretRef: &kubemootv1alpha1.SecretKeyReference{Name: "pdp", Key: askersTokenKey},
	}}
	env := gatewayTrustedHopEnv(mootDoor(crewWithHops(hopAccess(validHopKey(t), rule))), identity.PolicyHosts{askersPDPHost})
	for _, e := range env {
		if e.Name == identity.EnvAskersToken && e.ValueFrom.SecretKeyRef.Name == "pdp" && e.ValueFrom.SecretKeyRef.Key == askersTokenKey {
			return
		}
	}
	t.Errorf("env %v", env)
}

func externalRule() *kubemootv1alpha1.AskerRule {
	return &kubemootv1alpha1.AskerRule{External: &kubemootv1alpha1.ExternalAskers{URL: askersPDP}}
}

func TestAnExternalRuleWithAnUnlistedHostGetsNoGatewaySettingsAndIsReported(t *testing.T) {
	for name, hosts := range map[string]identity.PolicyHosts{"none listed": nil, "another host": {"other.example.org"}} {
		crew := crewWithHops(hopAccess(validHopKey(t), externalRule()))
		if env := gatewayTrustedHopEnv(mootDoor(crew), hosts); env != nil {
			t.Errorf("%s: the gateway was given %v, so it would send identities there", name, env)
		}
		reconcileAuthentication(crew, hosts)
		c := meta.FindStatusCondition(crew.Status.Conditions, kubemootv1alpha1.MootConditionAuthentication)
		if c == nil || c.Status != metav1.ConditionFalse || c.Reason != reasonUntrustedPolicyHost ||
			!strings.Contains(c.Message, AskerPolicyHostsEnv) {
			t.Errorf("%s: condition %+v", name, c)
		}
	}
}

func TestAnExternalRuleWithAListedHostReachesTheGatewayWithItsOwnHostOnly(t *testing.T) {
	hosts := identity.PolicyHosts{"pdp.example.org", "second.example.org"}
	crew := crewWithHops(hopAccess(validHopKey(t), externalRule()))
	env := gatewayTrustedHopEnv(mootDoor(crew), hosts)
	if got, _ := envValue(env, identity.EnvAskersPolicyHosts); got != askersPDPHost {
		t.Errorf("hosts env %q in %v", got, env)
	}
	reconcileAuthentication(crew, hosts)
	if c := meta.FindStatusCondition(crew.Status.Conditions, kubemootv1alpha1.MootConditionAuthentication); c == nil || c.Status != metav1.ConditionTrue {
		t.Errorf("condition %+v", c)
	}
}

func TestTheHostListMattersOnlyToTheExternalKind(t *testing.T) {
	crew := crewWithHops(hopAccess(validHopKey(t), anySignedIn))
	env := gatewayTrustedHopEnv(mootDoor(crew), nil)
	if _, ok := envValue(env, identity.EnvTrustedHops); !ok {
		t.Fatal("a rule that is not external was refused for want of a host list")
	}
	if _, ok := envValue(env, identity.EnvAskersPolicyHosts); ok {
		t.Error("the host list went to a gateway that has no external rule")
	}
}

func TestAskerPolicyHostsFromEnvSkipsWhatIsNotAHostName(t *testing.T) {
	get := func(string) string { return "pdp.example.org, https://x.example ,opa.example.org" }
	hosts, rejected := AskerPolicyHostsFromEnv(get)
	if len(hosts) != 2 || len(rejected) != 1 {
		t.Errorf("hosts %v rejected %v", hosts, rejected)
	}
}

func TestServiceTokenVerifiersAreBoundToTheNamespacesCrewsInTheGatewayEnvironment(t *testing.T) {
	crew := crewWithHops(&kubemootv1alpha1.DiscussionAccess{
		ServiceTokens: []kubemootv1alpha1.ServiceTokenVerifier{{Name: "svc", VerifyURL: "https://svc.example.org", SubjectClaim: "sub"}},
	})
	if got, _ := envValue(envForMoot("nats://n:4222", crew), identity.EnvCrew); got != askersNS+"/"+identity.AnyCrew {
		t.Errorf("ACCESS_CREW = %q", got)
	}
	if _, found := envValue(envForMoot("nats://n:4222", crewWithHops(nil)), identity.EnvCrew); found {
		t.Error("a crew with no verifier got ACCESS_CREW")
	}
}
