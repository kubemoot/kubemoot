package conformance

import (
	"net/http"
	"testing"
)

// textTerse is the fact the person checks write.
const textTerse = "alice likes terse answers"

// personWrite is a write into a person's scope.
func personWrite(who, id, text string) obj {
	return obj{kScope: personScope(who), kFact: obj{kID: id, kText: text, kSource: obj{kPrin: who}}}
}

func checkPersonAssertion(t testing.TB, r *rig) {
	r.needAssertion()
	a := r.cfg.CrewA
	alice, bob := r.name("alice"), r.name("bob")
	// No assertion: a runtime that names a person gets nothing, for reads and writes alike.
	r.want(http.StatusForbidden, a.Token, pathWrite, personWrite(alice, r.name("p1"), textTerse))
	r.want(http.StatusForbidden, a.Token, pathRecall, recallBody(personScope(alice), "terse", 5))
	r.asserting(alice)
	r.want(http.StatusOK, a.Token, pathWrite, personWrite(alice, r.name("p1"), textTerse))
	r.wantIDs(a.Token, personScope(alice), "a person reads their own", r.name("p1"))
	// Alice's assertion names Alice: it opens no one else's scope and links no fact to anyone else.
	r.want(http.StatusForbidden, a.Token, pathRecall, recallBody(personScope(bob), "terse", 5))
	r.want(http.StatusForbidden, a.Token, pathWrite, personWrite(bob, r.name("p2"), "planted in bob's scope"))
	r.want(http.StatusForbidden, a.Token, pathWrite, writeBody(crewScope(a.Crew), r.name("c"), "linked to bob", "c1", bob))
	r.want(http.StatusOK, a.Token, pathWrite, writeBody(crewScope(a.Crew), r.name("c"), "linked to alice", "c1", alice))
	r.asserting(bob)
	r.want(http.StatusForbidden, a.Token, pathRecall, recallBody(personScope(alice), "terse", 5))
	r.assertion = "not-an-assertion"
	r.want(http.StatusForbidden, a.Token, pathRecall, recallBody(personScope(alice), "terse", 5))
	// A crew or Moot read names no person and needs no assertion.
	r.assertion = ""
	r.want(http.StatusOK, a.Token, pathRecall, recallBody(mootScope(), "x", 1))
}

func checkPersonDoor(t testing.TB, r *rig) {
	r.needAssertion()
	a, gw, op := r.cfg.CrewA, r.cfg.Gateway, r.cfg.Operator
	alice := r.name("alice")
	r.asserting(alice)
	r.want(http.StatusOK, a.Token, pathWrite, personWrite(alice, r.name("p1"), textTerse))
	r.assertion = ""
	person := obj{kScope: personScope(alice)}
	for _, token := range []string{a.Token, op} {
		r.want(http.StatusForbidden, token, pathExport, person)
		r.want(http.StatusForbidden, token, pathEraseScope, person)
	}
	r.want(http.StatusForbidden, op, pathDelete, obj{kScope: personScope(alice), kID: r.name("p1")})
	facts := list(r.want(http.StatusOK, gw, pathExport, person), kFacts)
	if len(facts) != 1 || factOf(facts[0])[kScope] != scopePerson {
		t.Errorf("a person's export is that person's scope alone: %v", facts)
	}
	if _, facts, _ := eraseReport(r.want(http.StatusOK, gw, pathEraseScope, person)); facts != 1 {
		t.Errorf("erasing a person's scope removed %v facts, want 1", facts)
	}
}
