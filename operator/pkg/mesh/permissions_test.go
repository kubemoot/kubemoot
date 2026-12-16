/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package mesh_test

import (
	"encoding/json"
	"flag"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

var update = flag.Bool("update", false, "rewrite the golden permission file")

// The namespace and crews the profile tests use.
const (
	jsAPIAll      = "$JS.API.>"
	testNamespace = "team"
	crewAlpha     = "alpha"
	crewBeta      = "beta"
)

func allComponents() []string {
	return append(append([]string{}, mesh.AgentComponents...), mesh.Components...)
}

func identity(crew string) mesh.Identity {
	return mesh.Identity{Namespace: testNamespace, Crew: crew, Agent: "scout", Role: "coordinator", Channels: []string{"analysis"}}
}

// An empty allow list means "allow everything" in a NATS user, so every profile names both.
func TestNoProfileLeavesAnAllowListEmpty(t *testing.T) {
	for _, c := range allComponents() {
		p := identity("alpha").CrewPermissions(c)
		if len(p.Publish) == 0 || len(p.Subscribe) == 0 {
			t.Errorf("%s: publish %d, subscribe %d: both lists must be named", c, len(p.Publish), len(p.Subscribe))
		}
	}
	if p := mesh.IndexerPermissions("alpha", "kubemoot_crew_resumes_alpha"); len(p.Publish) == 0 || len(p.Subscribe) == 0 {
		t.Error("the indexer profile must name both lists")
	}
}

func TestEveryGrantNamesTheCrewsOwnAssetsOnly(t *testing.T) {
	forbidden := []string{
		jsAPIAll, "$JS.API.*", "$JS.API.STREAM.>", "$JS.API.STREAM.CREATE", "$JS.API.STREAM.UPDATE",
		"$JS.API.STREAM.NAMES", "$JS.API.STREAM.LIST", "$JS.API.CONSUMER.NAMES", "$JS.API.CONSUMER.LIST",
		"$JS.API.INFO", "$JS.EVENT", "_INBOX.>", "$SYS", ">", "*", "$KV.>", "$O.>",
	}
	for _, c := range allComponents() {
		p := identity("alpha").CrewPermissions(c)
		for _, s := range append(slices.Clone(p.Publish), p.Subscribe...) {
			if slices.Contains(forbidden, s) {
				t.Errorf("%s holds %q", c, s)
			}
			for _, problem := range grantProblems("alpha", s) {
				t.Errorf("%s: %s: %q", c, problem, s)
			}
		}
	}
}

// grantProblems says what is wrong with one grant of crew's profile: stream or consumer administration, a
// JetStream subject that does not name the crew's own asset, or a KV subject of another bucket.
func grantProblems(crew, s string) []string {
	var out []string
	for _, admin := range []string{"$JS.API.STREAM.CREATE", "$JS.API.STREAM.UPDATE", "$JS.API.STREAM.DELETE",
		"$JS.API.CONSUMER.NAMES", "$JS.API.CONSUMER.LIST"} {
		if strings.HasPrefix(s, admin) {
			out = append(out, "holds the stream or consumer administration")
		}
	}
	if isOwnersGrant(s) {
		return out
	}
	if strings.HasPrefix(s, "$JS.") && !strings.HasPrefix(s, "$JS.API.INFO") && !namesCrew(crew, s) {
		out = append(out, "a JetStream subject that does not name the crew's own asset")
	}
	if strings.HasPrefix(s, "$KV.") && !namesCrew(crew, strings.SplitN(s, ".", 3)[1]+".") {
		out = append(out, "a KV subject of another bucket")
	}
	return out
}

// isOwnersGrant is a grant on the namespace's conversation owners bucket, the one asset of a door's profile that
// belongs to no crew.
func isOwnersGrant(s string) bool { return strings.Contains(s, bus.ConversationOwnersBucket) }

func namesCrew(crew, s string) bool {
	return strings.Contains(s, "_"+crew+".") || strings.HasSuffix(s, "_"+crew) || strings.Contains(s, "."+crew+".") ||
		strings.HasSuffix(s, "."+crew)
}

// A crew named alpha must not be covered by a grant of a crew named alpha-b, and the reverse.
func TestACrewNameIsAWholeToken(t *testing.T) {
	short, long := identity("alpha"), identity("alpha-b")
	for _, c := range allComponents() {
		for _, s := range long.CrewPermissions(c).Publish {
			if !strings.HasPrefix(s, "$JS.API.") && !strings.HasPrefix(s, "$KV.") && !strings.HasPrefix(s, "$O.") {
				continue
			}
			if !isOwnersGrant(s) && slices.Contains(short.CrewPermissions(c).Publish, s) {
				t.Errorf("%s: alpha-b and alpha share the grant %q", c, s)
			}
		}
	}
}

// An agent-side user never creates a stream or a bucket, and none may create a consumer on the request stream:
// the operator makes the coordinator's request consumer, and the coordinator only fetches from it by name.
func TestNoAgentSideUserCreatesAnAsset(t *testing.T) {
	for _, c := range allComponents() {
		for _, s := range identity("alpha").CrewPermissions(c).Publish {
			if strings.HasPrefix(s, "$JS.API.STREAM.CREATE") {
				t.Errorf("%s may create a stream or bucket: %q", c, s)
			}
		}
	}
	for _, c := range allComponents() {
		for _, s := range identity("alpha").CrewPermissions(c).Publish {
			if strings.HasPrefix(s, "$JS.API.CONSUMER.CREATE.KUBEMOOT_REQUEST_alpha") ||
				strings.HasPrefix(s, "$JS.API.CONSUMER.DELETE.KUBEMOOT_REQUEST_alpha") {
				t.Errorf("%s may create or delete a consumer of the request stream: %q", c, s)
			}
		}
	}
}

// Only the Moot's door may publish a crew's request subject: that closes the forged thread start. No
// component of the crew itself holds it.
func TestOnlyTheDoorPublishesRequests(t *testing.T) {
	for _, c := range allComponents() {
		if slices.Contains(identity("alpha").CrewPermissions(c).Publish, "kubemoot.request.team.alpha.q") {
			t.Errorf("%s may publish the crew's request subject", c)
		}
	}
	if !slices.Contains(mesh.DoorPermissions(testNamespace, []string{"alpha"}).Publish, "kubemoot.request.team.alpha.q") {
		t.Error("the Moot's door may not publish the crew's request subject")
	}
}

// Only the Moot's door may publish a crew's recruit subject: a request for help comes from a verified crew's
// agent through the door, and no component of the crew itself can forge one.
func TestOnlyTheDoorPublishesRecruitRequests(t *testing.T) {
	const subject = "kubemoot.recruit.team.alpha.q"
	for _, c := range allComponents() {
		if slices.Contains(identity("alpha").CrewPermissions(c).Publish, subject) {
			t.Errorf("%s may publish the crew's recruit subject", c)
		}
	}
	if !slices.Contains(mesh.DoorPermissions(testNamespace, []string{"alpha"}).Publish, subject) {
		t.Error("the Moot's door may not publish the crew's recruit subject")
	}
}

// Each component replies on an inbox of its own, and no two overlap.
func TestEveryComponentHasAnInboxOfItsOwn(t *testing.T) {
	id := identity("alpha")
	crewLevel := mesh.Identity{Namespace: testNamespace, Crew: crewAlpha}
	seen := map[string]string{}
	for _, c := range allComponents() {
		own := id.InboxPrefix(c)
		if slices.Contains(mesh.Components, c) {
			own = crewLevel.InboxPrefix(c)
		}
		for _, s := range id.CrewPermissions(c).Subscribe {
			if !strings.HasPrefix(s, "_INBOX.") {
				continue
			}
			if other, dup := seen[s]; dup {
				t.Errorf("%s and %s share the inbox %q", c, other, s)
			}
			seen[s] = c
			if !strings.HasPrefix(s, own) {
				t.Errorf("%s subscribes %q, not its own prefix %q", c, s, own)
			}
		}
	}
}

func TestProvenance(t *testing.T) {
	own := "KUBEMOOT_DISCUSS_alpha"
	for reply, want := range map[string]bool{
		"$JS.ACK.KUBEMOOT_DISCUSS_alpha.sidecar-team-alpha-scout.1.5.5.1796.0": true,
		"$JS.ACK.KUBEMOOT_DISCUSS_bravo.forger.1.1.1.1796.0":                   false,
		"$JS.ACK.KUBEMOOT_DISCUSS_alphax.c.1.1.1.1.0":                          false,
		"$JS.ACK.dom.hash.KUBEMOOT_DISCUSS_alpha.c.1.1.1.1.0.5":                true,
		"$JS.ACK.dom.hash.KUBEMOOT_DISCUSS_bravo.c.1.1.1.1.0.5":                false,
		"$JS.ACK.KUBEMOOT_DISCUSS_bravo.KUBEMOOT_DISCUSS_alpha.1.1.1.1.0":      false, // a consumer named like our stream
		"$JS.ACK.KUBEMOOT_DISCUSS_bravo.c.KUBEMOOT_DISCUSS_alpha.1.1.1.1796.0": false,
		"$JS.ACK.KUBEMOOT_DISCUSS_alpha.c.1":                                   false, // not a well-formed ack
		"$JS.ACK.":                                                             false, "": false, "_INBOX.x.y": false,
	} {
		if got := mesh.ProvenanceOK(reply, own); got != want {
			t.Errorf("ProvenanceOK(%q) = %v, want %v", reply, got, want)
		}
	}
	if mesh.CoreReplyOK("$JS.ACK.KUBEMOOT_DISCUSS_alpha.c.1.1.1.1.0") || !mesh.CoreReplyOK("_INBOX.a.b") || !mesh.CoreReplyOK("") {
		t.Error("a plain subscription accepts a reply that is not a JetStream ack, and only that")
	}
}

// The golden file pins every shipped profile: a change to a permission shows in the diff.
func TestShippedProfilesMatchTheGoldenFile(t *testing.T) {
	got := map[string]mesh.Permissions{}
	for _, c := range allComponents() {
		got[c] = identity("alpha").CrewPermissions(c)
	}
	got["indexer"] = mesh.IndexerPermissions("alpha", "kubemoot_crew_resumes_alpha")
	data, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	const path = "testdata/profiles.golden.json"
	if *update {
		if err = os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run the test with -update to write it)", err)
	}
	if string(want) != string(data) {
		t.Errorf("a permission profile changed; review the diff and run with -update:\n%s", data)
	}
}

func TestClusterProfilesAreBucketsOnlyAndNoCrewHoldsThem(t *testing.T) {
	clusterBuckets := clusterBucketsOf(t)
	if len(clusterBuckets) == 0 {
		t.Fatal("the cluster profiles name no bucket")
	}
	for _, c := range allComponents() {
		for _, s := range identity("alpha").CrewPermissions(c).Publish {
			for _, b := range clusterBuckets {
				if strings.Contains(s, b) {
					t.Errorf("%s holds a grant on the cluster bucket %s: %q", c, b, s)
				}
			}
		}
	}
	if p := mesh.ClusterPermissions("nobody"); len(p.Publish) != 0 {
		t.Error("an unknown component holds nothing")
	}
}

// clusterBucketsOf checks each cluster profile and returns the buckets they name.
func clusterBucketsOf(t *testing.T) []string {
	t.Helper()
	var buckets []string
	for _, c := range mesh.ClusterComponents {
		p := mesh.ClusterPermissions(c)
		if len(p.Publish) == 0 || len(p.Subscribe) == 0 {
			t.Errorf("%s names one list only", c)
		}
		for _, s := range p.Publish {
			if s == ">" || s == "$JS.API.>" || strings.HasPrefix(s, "$JS.API.STREAM.CREATE") ||
				strings.HasPrefix(s, "$JS.API.STREAM.DELETE") {
				t.Errorf("%s holds %q", c, s)
			}
			if strings.HasPrefix(s, "$KV.") {
				buckets = append(buckets, strings.Split(s, ".")[1])
			}
		}
	}
	return buckets
}

func TestBreakGlassProfiles(t *testing.T) {
	ro := mesh.BreakGlassPermissions(false)
	for _, s := range ro.Publish {
		if s == ">" || strings.HasPrefix(s, "$KV.") || strings.HasPrefix(s, "$O.") || changesAStream(s) {
			t.Errorf("a read-only credential holds %q", s)
		}
	}
	if len(ro.Publish) == 0 || len(ro.Subscribe) == 0 {
		t.Error("both lists named")
	}
	if rw := mesh.BreakGlassPermissions(true); len(rw.Publish) != 1 || rw.Publish[0] != ">" {
		t.Errorf("write %v", rw.Publish)
	}
}

// changesAStream reports whether a JetStream API subject creates, changes or removes a stream, a message or a
// consumer.
func changesAStream(s string) bool {
	for _, verb := range []string{"STREAM.CREATE", "STREAM.DELETE", "STREAM.PURGE", "STREAM.UPDATE", "MSG.DELETE",
		"CONSUMER.CREATE"} {
		if strings.Contains(s, verb) {
			return true
		}
	}
	return false
}

// The Moot's door reaches the crews it is minted for, all of the namespace's, and a crew that is not listed
// is not reachable; both lists are named; the namespace's owner records are in the profile.
func TestDoorPermissionsCoverTheListedCrewsOnly(t *testing.T) {
	p := mesh.DoorPermissions(testNamespace, []string{crewAlpha, crewBeta})
	if len(p.Publish) == 0 || len(p.Subscribe) == 0 {
		t.Fatal("the door profile must name both lists")
	}
	for _, crew := range []string{crewAlpha, crewBeta} {
		if !slices.Contains(p.Publish, mesh.Identity{Namespace: testNamespace, Crew: crew}.RequestSubject()) {
			t.Errorf("the door cannot publish %s's requests", crew)
		}
	}
	for _, s := range p.Publish {
		if strings.Contains(s, "gamma") {
			t.Errorf("the door holds a grant on an unlisted crew: %q", s)
		}
	}
	if !slices.Contains(p.Publish, "$KV."+bus.ConversationOwnersBucket+".>") {
		t.Error("the door cannot write the namespace's conversation owner records")
	}
	for _, s := range p.Subscribe {
		if !strings.HasPrefix(s, mesh.DoorInboxPrefix) {
			t.Errorf("the door subscribes to %q, outside its own inbox", s)
		}
	}
}

// A door minted without a crew cannot publish that crew's requests.
func TestADoorMintedWithoutACrewCannotReachIt(t *testing.T) {
	p := mesh.DoorPermissions(testNamespace, []string{crewBeta})
	if slices.Contains(p.Publish, mesh.Identity{Namespace: testNamespace, Crew: crewAlpha}.RequestSubject()) {
		t.Error("a door minted without alpha can publish alpha's requests")
	}
}

// The Moot store's user creates, lists and deletes nothing, and holds nothing of a crew or a cluster asset.
func TestMootStorePermissionsCreateNothing(t *testing.T) {
	p := mesh.MootStorePermissions([]string{crewAlpha})
	if len(p.Publish) == 0 || len(p.Subscribe) == 0 {
		t.Fatal("both lists must be named")
	}
	for _, s := range p.Publish {
		if bad := storeGrantProblem(s); bad != "" {
			t.Errorf("the store holds %q (%s)", s, bad)
		}
	}
	if slices.Contains(p.Publish, "$JS.API.STREAM.PURGE."+bus.MootStoreStream("audit")) {
		t.Error("the store can purge the append-only audit stream")
	}
}

// The store's grants name its own buckets and streams, and only for the crews it is minted for.
func TestMootStorePermissionsNameTheCrewsItIsMintedFor(t *testing.T) {
	p := mesh.MootStorePermissions([]string{crewAlpha})
	for _, want := range []string{"$KV.mootstore_cfact_alpha.>", "mootstore.fit.alpha.>", "mootstore.audit.>"} {
		if !slices.Contains(p.Publish, want) {
			t.Errorf("the store cannot use %q", want)
		}
	}
	if slices.Contains(mesh.MootStorePermissions([]string{crewBeta}).Publish, "$KV.mootstore_cfact_alpha.>") {
		t.Error("a store minted without alpha reaches alpha's bucket")
	}
}

// storeGrantProblem names what is wrong with one grant of the store's user: administration of a stream, a bare wildcard,
// or an asset outside the store's own.
func storeGrantProblem(s string) string {
	if s == ">" || s == jsAPIAll {
		return "a wildcard"
	}
	for _, admin := range []string{"STREAM.CREATE", "STREAM.DELETE", "STREAM.UPDATE", "STREAM.NAMES", "STREAM.LIST"} {
		if strings.Contains(s, admin) {
			return "stream administration"
		}
	}
	if strings.Contains(s, "kubemoot_") || strings.Contains(s, crewBeta) {
		return "an asset outside the store's own"
	}
	return ""
}
