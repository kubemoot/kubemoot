/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package crewscope

import (
	"strings"
	"testing"
)

const (
	nsA       = "team-a"
	nsB       = "team-b"
	crewPilot = "pilot"
)

func mustScope(t *testing.T, ns, crew string) Scope {
	t.Helper()
	s, err := New(ns, crew)
	if err != nil {
		t.Fatalf("New(%q, %q): %v", ns, crew, err)
	}
	return s
}

func TestFormats(t *testing.T) {
	s := mustScope(t, nsA, "homelab-pilot")
	cases := []struct{ name, got, want string }{
		{"discuss", s.DiscussSubject("general", "t-1"), "kubemoot.discuss.team-a.homelab-pilot.general.t-1"},
		{"resume key", s.ResumeKey(), "team-a.homelab-pilot"},
		{"resume collection", s.ResumeCollection(), "crew_team_a_homelab_pilot_resumes"},
		{"cluster rbac", s.ClusterRBACName(), "crew-team-a-homelab-pilot-discussion"},
		{"route", s.RoutePathPrefix(), "/api/v1/namespaces/team-a/discussions/homelab-pilot"},
		{"gateway path", s.GatewayAPIPath(), "/api/v1/discussions/homelab-pilot"},
		{"legacy resume key", LegacyResumeKey("homelab-pilot"), "homelab-pilot"},
		{"legacy rbac", LegacyClusterRBACName("homelab-pilot"), "crew-homelab-pilot-discussion"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
}

func TestSameCrewNameInTwoNamespacesDiffers(t *testing.T) {
	a := mustScope(t, nsA, crewPilot)
	b := mustScope(t, nsB, crewPilot)
	pairs := []struct{ name, a, b string }{
		{"discuss", a.DiscussSubject("general", "t"), b.DiscussSubject("general", "t")},
		{"resume key", a.ResumeKey(), b.ResumeKey()},
		{"resume collection", a.ResumeCollection(), b.ResumeCollection()},
		{"cluster rbac", a.ClusterRBACName(), b.ClusterRBACName()},
		{"route", a.RoutePathPrefix(), b.RoutePathPrefix()},
	}
	for _, p := range pairs {
		if p.a == p.b {
			t.Errorf("%s collides across namespaces: %q", p.name, p.a)
		}
	}
}

func TestNewRejectsMissingOrInvalidTokens(t *testing.T) {
	for _, c := range []struct{ ns, crew string }{
		{"", crewPilot},
		{nsA, ""},
		{"team.a", crewPilot},
		{nsA, "pi.lot"},
		{nsA, "pilot>"},
		{nsA, "*"},
		{"team a", crewPilot},
	} {
		if _, err := New(c.ns, c.crew); err == nil {
			t.Errorf("New(%q, %q) accepted an invalid token", c.ns, c.crew)
		}
	}
}

func TestParseDiscussSubjectRoundTrip(t *testing.T) {
	s := mustScope(t, nsA, crewPilot)
	for _, thread := range []string{"abc-123", "thread.with.dots"} {
		got, err := ParseDiscussSubject(s.DiscussSubject("general", thread))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if got.Scope != s || got.Channel != "general" || got.Thread != thread {
			t.Errorf("round trip = %+v, want %+v general %s", got, s, thread)
		}
	}
}

func TestParseDiscussSubjectRejectsMalformed(t *testing.T) {
	for _, subject := range []string{
		"",
		"kubemoot.request.team-a.pilot.q",
		"kubemoot.discuss.pilot.general.t",
		"kubemoot.discuss.team-a.pilot.general",
		"kubemoot.discuss..pilot.general.t",
		"kubemoot.discuss.team-a..general.t",
		"kubemoot.discuss.team-a.pilot..t",
		"kubemoot.discuss.team-a.pilot.general.",
	} {
		if _, err := ParseDiscussSubject(subject); err == nil {
			t.Errorf("ParseDiscussSubject(%q) accepted a malformed subject", subject)
		}
	}
}

func TestSubjectAndKeyHelpers(t *testing.T) {
	s := Scope{Namespace: "ns", Crew: "crew"}
	for got, want := range map[string]string{
		s.ConversationPrefix(): "conv.ns.crew.",
		s.DiscussFilter():      "kubemoot.discuss.ns.crew.>",
		s.CoordinatorFilter():  "kubemoot.coordinator.ns.crew.>",
		s.RequestSubject():     "kubemoot.request.ns.crew.q",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestValidConversationID(t *testing.T) {
	long := make([]byte, MaxConversationIDLength+1)
	for i := range long {
		long[i] = 'a'
	}
	cases := map[string]bool{
		"6733c361-aa0c-4bde-85c6-e143af23b251": true,
		"a_B-9":                                true,
		string(long[:MaxConversationIDLength]): true,
		string(long):                           false,
		"":                                     false,
		"ns.crew.id":                           false,
		"a>":                                   false,
		"a*":                                   false,
		"../x":                                 false,
		"a b":                                  false,
		"id\n":                                 false,
	}
	for id, want := range cases {
		if got := ValidConversationID(id); got != want {
			t.Errorf("ValidConversationID(%.20q) = %v, want %v", id, got, want)
		}
	}
}

func TestAPersonIDThatIsNotAKeySegmentIsInvalid(t *testing.T) {
	for _, id := range []string{"", "a.b", "a b", "a>b", "a*", "../x", strings.Repeat("a", 129)} {
		if ValidPersonID(id) {
			t.Errorf("ValidPersonID(%q) = true", id)
		}
	}
}

func TestValidNamespaceAcceptsOneTokenAndRefusesTheRest(t *testing.T) {
	if err := ValidNamespace("team-a"); err != nil {
		t.Errorf("a DNS label: %v", err)
	}
	for _, bad := range []string{"", "a.b", "a b", "a*", "a>"} {
		if err := ValidNamespace(bad); err == nil {
			t.Errorf("%q passed as a namespace", bad)
		}
	}
}
