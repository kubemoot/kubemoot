package api_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const (
	bobID       = "oidc-subject-bob-2"
	pathWrite   = "/v1/memory/write"
	pathRecall  = "/v1/memory/recall"
	pathExport  = "/v1/memory/export"
	pathErase   = "/v1/erase/scope"
	scopePerson = "person"
)

func person(who string) map[string]any { return map[string]any{kScope: scopePerson, kRef: who} }

func personWrite(who, id, text string) map[string]any {
	return map[string]any{kScope: person(who), kFact: map[string]any{"id": id, kText: text}}
}

// TestAPersonScopeNeedsTheDoorsAssertion is the compromised-runtime check: a runtime that
// names a person it holds no assertion for gets nothing, for reads and writes alike.
func TestAPersonScopeNeedsTheDoorsAssertion(t *testing.T) {
	f := newFixture(t)
	f.want(http.StatusForbidden, tokAlpha, pathWrite, personWrite(alice, "p1", "alice likes terse answers"))
	f.want(http.StatusForbidden, tokAlpha, pathRecall, recall(person(alice), "terse"))

	f.asserting(alice)
	f.want(http.StatusOK, tokAlpha, pathWrite, personWrite(alice, "p1", "alice likes terse answers"))
	if got := hitIDs(f.want(http.StatusOK, tokAlpha, pathRecall, recall(person(alice), "terse"))); len(got) != 1 {
		t.Fatalf("alice reads her own: %v", got)
	}
	// Alice's assertion names Alice: it opens no other person's scope, and links no fact to another person.
	f.want(http.StatusForbidden, tokAlpha, pathRecall, recall(person(bobID), "terse"))
	f.want(http.StatusForbidden, tokAlpha, pathWrite, personWrite(bobID, "p2", "planted in bob's scope"))
	f.want(http.StatusForbidden, tokAlpha, pathWrite, write(crewAlpha, "c", "a crew fact linked to bob", "c1", bobID))
	f.want(http.StatusOK, tokAlpha, pathWrite, write(crewAlpha, "c", "a crew fact linked to alice", "c1", alice))
	// A crew or Moot read names no person and needs none.
	f.assertion = ""
	f.want(http.StatusOK, tokAlpha, pathRecall, recall(map[string]any{kScope: kMoot}, "x"))
	f.want(http.StatusOK, tokAlpha, pathWrite, write(crewAlpha, "c2", "a crew fact with no person", "c1", ""))
	// Bob's turn carries Bob's assertion, which opens Bob's scope and not Alice's.
	f.asserting(bobID)
	f.want(http.StatusOK, tokAlpha, pathWrite, personWrite(bobID, "p3", "bob likes long answers"))
	f.want(http.StatusForbidden, tokAlpha, pathRecall, recall(person(alice), "terse"))
}

// A turn longer than a minute keeps writing person memory for as long as the turn may run, and the
// assertion of a turn that is over is refused.
func TestAPersonAssertionLastsUntilTheTurnsDeadlineAndNoLonger(t *testing.T) {
	f := newFixture(t)
	// Issued 20 minutes ago for a turn that may run 30: still good, long past a minute.
	started := time.Now().Add(-20 * time.Minute)
	f.assertingUntil(alice, f.doorAt(started), started.Add(identity.PersonAssertionMaxLifetime))
	f.want(http.StatusOK, tokAlpha, pathWrite, personWrite(alice, "p1", "written 20 minutes into the turn"))
	// The same turn after its deadline.
	over := time.Now().Add(-40 * time.Minute)
	f.assertingUntil(alice, f.doorAt(over), over.Add(identity.PersonAssertionMaxLifetime))
	f.want(http.StatusForbidden, tokAlpha, pathWrite, personWrite(alice, "p2", "written after the turn ended"))
}

func TestAnExpiredOrForeignAssertionIsRefused(t *testing.T) {
	f := newFixture(t)
	f.signer = newSigner(t, func() time.Time { return time.Now().Add(-5 * time.Minute) })
	f.asserting(alice)
	f.want(http.StatusForbidden, tokAlpha, pathRecall, recall(person(alice), "x"))

	f.signer = newSigner(t, nil)
	f.asserting(alice)
	f.want(http.StatusForbidden, tokAlpha, pathRecall, recall(person(alice), "x"))
	f.assertion = "not-an-assertion"
	f.want(http.StatusForbidden, tokAlpha, pathRecall, recall(person(alice), "x"))
}

func TestExportAndScopeErasureByComponent(t *testing.T) {
	f := newFixture(t)
	f.asserting(alice)
	f.want(http.StatusOK, tokAlpha, pathWrite, personWrite(alice, "p1", "alice likes terse answers"))
	f.want(http.StatusOK, tokAlpha, pathWrite, write(crewAlpha, "c1", "alpha keeps a note about dns", "t1", ""))
	f.want(http.StatusOK, tokOperator, "/v1/memory/promote", map[string]any{kCrew: crewAlpha})
	f.want(http.StatusOK, tokAlpha, pathWrite, write(crewAlpha, "c2", "alpha learned a second note", "t1", ""))
	moot := map[string]any{kScope: kMoot}
	crew := map[string]any{kScope: kCrew, kRef: crewAlpha}
	for _, d := range []struct {
		token, path string
		scope       map[string]any
	}{
		{tokAlpha, pathExport, crew}, {tokAlpha, pathErase, crew}, {tokAlpha, pathExport, person(alice)},
		{tokOperator, pathExport, person(alice)}, {tokOperator, pathErase, person(alice)},
		{tokBravo, pathExport, moot}, {tokBravo, pathErase, moot},
	} {
		f.want(http.StatusForbidden, d.token, d.path, map[string]any{kScope: d.scope})
	}
	out := f.want(http.StatusOK, tokOperator, pathExport, map[string]any{kScope: moot})
	if facts, _ := out["facts"].([]any); len(facts) != 1 {
		t.Fatalf("the promoted fact is the Moot's export: %v", out)
	}
	out = f.want(http.StatusOK, tokGateway, pathExport, map[string]any{kScope: person(alice)})
	facts, _ := out["facts"].([]any)
	if len(facts) != 1 || facts[0].(map[string]any)["scope"] != scopePerson {
		t.Fatalf("alice's export is her scope alone: %v", out)
	}
	if _, leaks := facts[0].(map[string]any)["sources"]; leaks {
		t.Fatalf("an export carries no sources: %v", facts[0])
	}
	rep := f.want(http.StatusOK, tokOperator, pathErase, map[string]any{kScope: crew})
	if rep["facts"] != float64(1) {
		t.Fatalf("the crew's remaining fact: %v", rep)
	}
	rep = f.want(http.StatusOK, tokGateway, pathErase, map[string]any{kScope: person(alice)})
	if rep["facts"] != float64(1) {
		t.Fatalf("alice's scope: %v", rep)
	}
	f.want(http.StatusBadRequest, tokGateway, pathErase, map[string]any{kScope: map[string]any{kScope: kUser, kRef: "x"}})
}

// newSigner is a door's signer with a key the store does not know.
func newSigner(t *testing.T, now func() time.Time) *identity.PersonSigner {
	t.Helper()
	priv, _, err := identity.PersonKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	s, err := identity.NewPersonSigner(priv, "m", now)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestARefusedAssertionIsLoggedByClassAndNeverByContent is what lets an operator tell a stale door
// key from a runtime that sent nothing, without the log holding a token or a person.
func TestARefusedAssertionIsLoggedByClassAndNeverByContent(t *testing.T) {
	f := newFixture(t)
	f.want(http.StatusForbidden, tokAlpha, pathRecall, recall(person(alice), "x"))
	f.asserting(bobID)
	f.want(http.StatusForbidden, tokAlpha, pathRecall, recall(person(alice), "x"))
	f.signer = newSigner(t, nil)
	f.asserting(alice)
	f.want(http.StatusForbidden, tokAlpha, pathRecall, recall(person(alice), "x"))
	log := f.logs.String()
	for _, want := range []string{"no assertion", "assertion for another person", "invalid assertion"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q:\n%s", want, log)
		}
	}
	for _, leak := range []string{f.assertion, alice, bobID} {
		if strings.Contains(log, leak) {
			t.Errorf("the log holds %q", leak)
		}
	}
}

func TestWithoutADoorKeyARuntimeHasNoPersonScope(t *testing.T) {
	f := newFixtureKeyed(t, false)
	f.asserting(alice)
	f.want(http.StatusForbidden, tokAlpha, pathRecall, recall(person(alice), "x"))
	f.want(http.StatusForbidden, tokAlpha, pathWrite, personWrite(alice, "p", "alice likes tables"))
	// Crew and Moot memory need no key.
	f.want(http.StatusOK, tokAlpha, pathWrite, write(crewAlpha, "c", "a crew note about dns", "t1", ""))
}
