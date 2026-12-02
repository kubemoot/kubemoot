/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package identity

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestACrewRefCoversItsOwnCrewOrEveryCrewOfItsNamespace(t *testing.T) {
	cases := []struct {
		ref       CrewRef
		ns, crew  string
		wantCover bool
	}{
		{CrewRef{"ns", "a"}, "ns", "a", true},
		{CrewRef{"ns", "a"}, "ns", "b", false},
		{CrewRef{"ns", "a"}, "other", "a", false},
		{CrewRef{"ns", AnyCrew}, "ns", "a", true},
		{CrewRef{"ns", AnyCrew}, "ns", "b", true},
		{CrewRef{"ns", AnyCrew}, "other", "a", false},
		{CrewRef{"ns", AnyCrew}, "ns", "", false},
		{CrewRef{}, "", "", false},
		{CrewRef{"ns", ""}, "ns", "a", false},
	}
	for _, c := range cases {
		if got := c.ref.Covers(c.ns, c.crew); got != c.wantCover {
			t.Errorf("%+v covers %s/%s = %v, want %v", c.ref, c.ns, c.crew, got, c.wantCover)
		}
	}
	if ref := ParseCrewRef("ns/*"); ref != (CrewRef{"ns", AnyCrew}) {
		t.Errorf("ns/* parses to %+v", ref)
	}
}

func TestTheAuthorizersOfAMootDoorAdmitEveryCrewOfTheNamespaceAndNoOtherNamespace(t *testing.T) {
	ref := CrewRef{Namespace: "ns", Name: AnyCrew}
	ctx := context.Background()
	for crew, want := range map[string]bool{"a": true, "b": true} {
		got, _ := OIDCAuthorizer{Crew: ref}.Allowed(ctx, &Identity{Issuer: IssuerOIDC}, UseAccess("ns", crew))
		if got != want {
			t.Errorf("OIDC %s: %v", crew, got)
		}
	}
	if got, _ := (OIDCAuthorizer{Crew: ref}).Allowed(ctx, &Identity{Issuer: IssuerOIDC}, UseAccess("other", "a")); got {
		t.Error("OIDC: another namespace's crew was admitted")
	}
	// What a person may do beyond using a crew is never granted by the door's own rule.
	if got, _ := (OIDCAuthorizer{Crew: ref}).Allowed(ctx, &Identity{Issuer: IssuerOIDC}, ConversationsAccess("ns", "a", "get")); got {
		t.Error("OIDC: reading others' conversations was admitted")
	}
	subs := NewSubscriberAuthorizer([]ServiceTokenConfig{{Name: testService, Authorize: AuthorizeAnyAccepted}}, ref)
	if got, _ := subs.Allowed(ctx, &Identity{Issuer: testService}, UseAccess("ns", "b")); !got {
		t.Error("a subscriber was refused a crew of the namespace")
	}
	if got, _ := subs.Allowed(ctx, &Identity{Issuer: testService}, UseAccess("other", "b")); got {
		t.Error("a subscriber was admitted to another namespace")
	}
	asker := AskerAuthorizer{Rule: AskersConfig{AnySignedIn: &struct{}{}, Namespace: "ns", Crew: AnyCrew}}
	if got, _ := asker.Allowed(ctx, &Identity{Issuer: HopIssuerPrefix + "d"}, UseAccess("ns", "b")); !got {
		t.Error("a person a hop asserted was refused a crew of the namespace")
	}
	if got, _ := asker.Allowed(ctx, &Identity{Issuer: HopIssuerPrefix + "d"}, UseAccess("other", "b")); got {
		t.Error("a person a hop asserted was admitted to another namespace")
	}
}

// A Moot door takes the audience from the crew the request names, so an assertion signed for one
// crew is refused for another, and one signed for the door alone serves only a request with no crew.
func TestAMootDoorTakesTheHopAudienceFromTheCrewTheRequestNames(t *testing.T) {
	rig := &hopRig{key: hopKey(t), now: hopNow}
	clock := func() time.Time { return rig.now }
	signer, err := NewHopSigner(rig.key, hopName1, clock)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := NewHopVerifier([]TrustedHopConfig{{Name: hopName1, Audience: HopDoorAudience("ns"), PublicKeys: []string{publicPEM(t, rig.key)}}}, clock)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		audience, crewInPath string
		accepted             bool
	}{
		"crew a on a request for crew a":                      {HopAudience("ns", "a"), "a", true},
		"crew a on a request for crew b":                      {HopAudience("ns", "a"), "b", false},
		"another namespace's crew a":                          {HopAudience("other", "a"), "a", false},
		"the wildcard audience itself":                        {HopDoorAudience("ns"), "a", false},
		"the door's audience on a request that names no crew": {HopMootAudience("ns"), "", true},
		"the door's audience on a request for a crew":         {HopMootAudience("ns"), "a", false},
	} {
		token, err := signer.Assert(c.audience, hopUser, []string{hopTeam})
		if err != nil {
			t.Fatal(err)
		}
		req := hopRequest(token)
		if c.crewInPath != "" {
			req.SetPathValue("crew", c.crewInPath)
		}
		_, err = verifier.Verify(req)
		if c.accepted != (err == nil) || (!c.accepted && !errors.Is(err, ErrInvalid)) {
			t.Errorf("%s: accepted=%v err=%v", name, c.accepted, err)
		}
	}
}

const (
	testAccount = "library"
	testGroup   = "staff"
	testService = "svc"
)

type connections map[string]bool

func (c connections) Connected(_ context.Context, id, account string) (bool, error) {
	return c[id+"/"+account], nil
}

func TestARestrictionNarrowsAndNeverAdmits(t *testing.T) {
	hasher := Hasher{Key: []byte("k")}
	rt := Restrictor{Hasher: hasher, Connections: connections{hasher.ID(IssuerOIDC, "jane") + "/library": true}}
	staff := &Identity{Issuer: IssuerOIDC, Subject: "jane", Groups: []string{testGroup}}
	guest := &Identity{Issuer: IssuerOIDC, Subject: "joe", Groups: []string{"guest"}}
	k8s := &Identity{Issuer: IssuerKubernetes, Subject: "kubectl-user"}
	ctx := context.Background()
	for name, c := range map[string]struct {
		id   *Identity
		rule *Restriction
		want bool
	}{
		"no restriction admits":                        {guest, nil, true},
		"an empty restriction admits":                  {guest, &Restriction{}, true},
		"a person in the group":                        {staff, &Restriction{IssuerGroups: []string{testGroup}}, true},
		"a person outside the group":                   {guest, &Restriction{IssuerGroups: []string{testGroup}}, false},
		"anonymous never passes a restriction":         {nil, &Restriction{IssuerGroups: []string{testGroup}}, false},
		"a connected account, connected":               {staff, &Restriction{ConnectedAccount: testAccount}, true},
		"a connected account, not connected":           {guest, &Restriction{ConnectedAccount: testAccount}, false},
		"a Kubernetes caller is narrowed by RBAC only": {k8s, &Restriction{IssuerGroups: []string{testGroup}}, true},
	} {
		got, err := rt.Permits(ctx, c.id, c.rule)
		if err != nil || got != c.want {
			t.Errorf("%s: %v %v, want %v", name, got, err, c.want)
		}
	}
	// With no way to check a connection, the account restriction refuses.
	if got, _ := (Restrictor{Hasher: hasher}).Permits(ctx, staff, &Restriction{ConnectedAccount: testAccount}); got {
		t.Error("an account restriction with no checker admitted")
	}
}
