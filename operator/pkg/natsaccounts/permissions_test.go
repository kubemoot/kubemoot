/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package natsaccounts

import (
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

func identity(crew, agent string) mesh.Identity {
	return mesh.Identity{Namespace: "team", Crew: crew, Agent: agent, Role: "coordinator", Channels: []string{"analysis"}}
}

// SPIKE S1: no profile of the per-crew layout may hold a grant that reaches beyond the crew's own
// assets. Every JetStream API subject must name one of the crew's own streams or buckets, none may
// be a listing, creation, update or deletion of a stream, none may cover "_INBOX.>", and the
// profiles of two crews must share no subject but the subjects both are meant to share (none).
func TestEveryCrewGrantNamesTheCrewsOwnAssetsOnly(t *testing.T) {
	alpha, bravo := identity("alpha", "scout"), identity("bravo", "ranger")
	banned := []string{"$JS.API.>", "$JS.API.STREAM.CREATE", "$JS.API.STREAM.UPDATE", "$JS.API.STREAM.DELETE",
		"$JS.API.STREAM.NAMES", "$JS.API.STREAM.LIST", "$JS.API.CONSUMER.NAMES", "$JS.API.CONSUMER.LIST", "$JS.API.INFO",
		"$JS.API.STREAM.PURGE", "$JS.API.STREAM.MSG.GET", "_INBOX.>", "$JS.EVENT", "$SYS", ">", "*"}
	for _, comp := range []string{mesh.ComponentAgent, mesh.ComponentSidecar, mesh.ComponentMaterializer} {
		perms := alpha.CrewPermissions(comp)
		otherCrew := map[string]bool{}
		for _, p := range bravo.CrewPermissions(comp).Publish {
			otherCrew[p] = true
		}
		for _, p := range bravo.CrewPermissions(comp).Subscribe {
			otherCrew[p] = true
		}
		check := func(kind, subject string) {
			for _, b := range banned {
				if subject == b || (b != ">" && b != "*" && strings.HasPrefix(subject, b) && b != "$JS.API.INFO" &&
					!strings.HasPrefix(subject, "$JS.API.CONSUMER.")) {
					t.Errorf("%s %s grant %q matches the banned grant %q", comp, kind, subject, b)
				}
			}
			if otherCrew[subject] {
				t.Errorf("%s %s grant %q is also in crew bravo's profile", comp, kind, subject)
			}
			if strings.HasPrefix(subject, "$JS.API.") && !strings.Contains(subject, "_alpha") {
				t.Errorf("%s %s grant %q names no asset of crew alpha", comp, kind, subject)
			}
			if strings.HasPrefix(subject, "$KV.") || strings.HasPrefix(subject, "$O.") {
				if !strings.Contains(subject, "_alpha") {
					t.Errorf("%s %s grant %q names no bucket of crew alpha", comp, kind, subject)
				}
			}
			if strings.HasPrefix(subject, "$JS.ACK.") || strings.HasPrefix(subject, "$JS.FC.") {
				if !strings.Contains(subject, "_alpha") {
					t.Errorf("%s %s grant %q names no stream of crew alpha", comp, kind, subject)
				}
			}
			if strings.HasPrefix(subject, "_INBOX.") && !strings.HasPrefix(subject, "_INBOX.alpha.scout.") {
				t.Errorf("%s %s grant %q is not under the component's own inbox prefix", comp, kind, subject)
			}
		}
		for _, p := range perms.Publish {
			check("publish", p)
		}
		for _, s := range perms.Subscribe {
			check("subscribe", s)
		}
	}
}

// Two crews with names where one is a prefix of the other must not reach each other's assets: a
// bucket name is a whole token of the API subject, so "alpha" does not cover "alpha-b".
func TestACrewNameThatPrefixesAnotherDoesNotCoverIt(t *testing.T) {
	a, b := identity("alpha", "scout"), identity("alpha-b", "ranger")
	if a.CrewMemoryBucket() == b.CrewMemoryBucket() {
		t.Fatal("same bucket")
	}
	for _, p := range a.CrewPermissions(mesh.ComponentAgent).Publish {
		if strings.Contains(p, b.CrewMemoryBucket()+".") || strings.HasSuffix(p, b.CrewMemoryBucket()) {
			t.Errorf("alpha's grant %q reaches %s", p, b.CrewMemoryBucket())
		}
	}
}

// An empty allow list in a NATS user's permissions means "allow everything", so a profile that
// leaves either list empty is the widest one. Every component profile names both.
func TestNoProfileLeavesAnAllowListEmpty(t *testing.T) {
	for _, comp := range []string{mesh.ComponentAgent, mesh.ComponentSidecar, mesh.ComponentMaterializer} {
		p := identity("alpha", "scout").CrewPermissions(comp)
		if len(p.Publish) == 0 || len(p.Subscribe) == 0 {
			t.Errorf("%s: publish %d, subscribe %d grants; an empty list allows everything", comp, len(p.Publish), len(p.Subscribe))
		}
	}
}
