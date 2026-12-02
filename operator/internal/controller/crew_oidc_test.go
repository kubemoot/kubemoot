/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"encoding/json"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const oidcGroups = "groups"

func oidcAccess() *kubemootv1alpha1.DiscussionAccess {
	return &kubemootv1alpha1.DiscussionAccess{
		TokenReview: ptr.To(false),
		OIDC: &kubemootv1alpha1.OIDCVerifier{
			IssuerURL: "https://dex.example/dex", Audience: "door", UsernameClaim: "email", GroupsClaim: oidcGroups,
			CABundle: "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n",
		},
		HashKeySecretRef: &kubemootv1alpha1.HashKeySecretRef{Name: "hash"},
	}
}

func TestGatewayOIDCEnvRendersTheIssuerTheCrewsAndTheKey(t *testing.T) {
	crew := crewWithHops(oidcAccess())
	env := gatewayAccessEnv(mootDoor(crew), crew.Spec.Door.Access)
	raw := envNamed(env, identity.EnvOIDC)
	if len(raw) != 1 {
		t.Fatalf("%s declared %d times, want once", identity.EnvOIDC, len(raw))
	}
	cfg, err := identity.ParseOIDC(raw[0].Value)
	want := identity.OIDCConfig{
		IssuerURL: "https://dex.example/dex", Audience: "door", UsernameClaim: "email", GroupsClaim: oidcGroups,
		CABundle: oidcAccess().OIDC.CABundle,
	}
	if err != nil || *cfg != want {
		t.Fatalf("the gateway reads %+v (%v), want %+v", cfg, err, want)
	}
	if c := envNamed(env, identity.EnvCrew); len(c) != 1 || c[0].Value != askersNS+"/"+identity.AnyCrew {
		t.Fatalf("%s = %v, want the namespace's crews", identity.EnvCrew, c)
	}
	if k := envNamed(env, identity.EnvHashKey); len(k) != 1 || k[0].ValueFrom == nil || k[0].ValueFrom.SecretKeyRef.Key != defaultHashKeySecretKey {
		t.Fatalf("%s = %v, want the Secret's default key", identity.EnvHashKey, k)
	}
}

func TestGatewayOIDCEnvDeclaresEachVariableOnceWithServiceTokens(t *testing.T) {
	access := oidcAccess()
	access.ServiceTokens = []kubemootv1alpha1.ServiceTokenVerifier{{Name: svcName, VerifyURL: "https://svc.example/mcp", SubjectClaim: oidcGroups}}
	crew := crewWithHops(access)
	env := gatewayAccessEnv(mootDoor(crew), access)
	for _, name := range []string{identity.EnvCrew, identity.EnvHashKey, identity.EnvOIDC} {
		if got := envNamed(env, name); len(got) != 1 {
			t.Errorf("%s declared %d times, want once", name, len(got))
		}
	}
}

func TestGatewayOIDCEnvIsEmptyWithoutOIDC(t *testing.T) {
	access := &kubemootv1alpha1.DiscussionAccess{}
	if env := gatewayOIDCEnv(mootDoor(crewWithHops(access)), access); env != nil {
		t.Fatalf("env = %v, want none", env)
	}
	if env := gatewayOIDCEnv(mootDoor(crewWithHops(nil)), nil); env != nil {
		t.Fatalf("env = %v, want none", env)
	}
}

func TestOIDCAuthenticationConditionNamesTheIssuer(t *testing.T) {
	crew := crewWithHops(oidcAccess())
	reconcileAuthentication(crew, nil)
	c := authCondition(crew)
	if c == nil || c.Status != metav1.ConditionTrue || c.Reason != reasonRequired {
		t.Fatalf("condition = %+v, want True with reason OIDC", c)
	}
	if _, err := json.Marshal(c); err != nil {
		t.Fatal(err)
	}
}
