package conformance

import (
	"net/http"
	"strings"
	"testing"
)

const (
	textShared    = "the nightly job fails on mondays"
	reasonForgot  = "forgotten"
	kSourcesDrop  = "sourcesDropped"
	kConversation = "conversations"
)

// eraseReport is what an erasure answers, as numbers.
func eraseReport(out obj) (conversations, facts, dropped float64) {
	conversations, _ = out[kConversation].(float64)
	facts, _ = out[kFacts].(float64)
	dropped, _ = out[kSourcesDrop].(float64)
	return conversations, facts, dropped
}

func checkEraseConversation(t testing.TB, r *rig) {
	a, gw := r.cfg.CrewA, r.cfg.Gateway
	scope := crewScope(a.Crew)
	c1, c2 := r.name("c1"), r.name("c2")
	only, both, other := r.name("only"), r.name("both"), r.name("other")
	r.want(http.StatusOK, gw, pathClaim, obj{kID: c1, kOwner: r.name("o"), kTitle: "one"})
	r.put(a.Token, scope, only, "learned only in the first conversation", c1)
	r.put(a.Token, scope, both, textShared, c1)
	r.put(a.Token, scope, both, textShared, c2)
	r.put(a.Token, scope, other, "learned in the second conversation", c2)
	r.want(http.StatusForbidden, a.Token, pathEraseConv, obj{kID: c1})
	conv, facts, dropped := eraseReport(r.want(http.StatusOK, gw, pathEraseConv, obj{kID: c1}))
	if conv != 1 || facts != 1 || dropped != 1 {
		t.Errorf("erase by conversation reported conversations=%v facts=%v sourcesDropped=%v, want 1 1 1",
			conv, facts, dropped)
	}
	r.wantIDs(a.Token, scope, "only the fact another conversation also produced survives", both, other)
	if _, facts, _ = eraseReport(r.want(http.StatusOK, gw, pathEraseConv, obj{kID: c1})); facts != 0 {
		t.Errorf("a second erasure of the same conversation removed %v facts", facts)
	}
}

func checkErasePrincipal(t testing.TB, r *rig) {
	r.needPeople()
	a, gw, op := r.cfg.CrewA, r.cfg.Gateway, r.cfg.Operator
	scope := crewScope(a.Crew)
	alice, bob := r.name("alice"), r.name("bob")
	derived, shared, bobs, bare := r.name("derived"), r.name("shared"), r.name("bobs"), r.name("bare")
	// The operator names a person as a source for an administrator; a runtime would need the door's assertion.
	seed := [][4]string{
		{derived, "alice runs the staging namespace", "c1", alice},
		{shared, textShared, "c2", alice},
		{shared, textShared, "c3", bob},
		{bobs, "bob owns the dns zone", "c3", bob},
		{bare, "the cluster has three zones", "c4", ""},
	}
	for _, w := range seed {
		r.want(http.StatusOK, op, pathWrite, writeBody(scope, w[0], w[1], w[2], w[3]))
	}
	r.want(http.StatusForbidden, a.Token, pathErasePrin, obj{kPrin: alice})
	_, facts, dropped := eraseReport(r.want(http.StatusOK, gw, pathErasePrin, obj{kPrin: alice}))
	if facts != 1 || dropped != 1 {
		t.Errorf("erase by person reported facts=%v sourcesDropped=%v, want 1 1", facts, dropped)
	}
	r.wantIDs(a.Token, scope, "a fact another person produced, and one with no person, survive", shared, bobs, bare)
	if _, facts, _ = eraseReport(r.want(http.StatusOK, gw, pathErasePrin, obj{kPrin: bob})); facts != 2 {
		t.Errorf("erasing the last person of a shared fact removed %v facts, want 2", facts)
	}
	audit := r.want(http.StatusOK, op, pathAuditList, obj{kAction: "erase.principal"})
	if len(list(audit, "entries")) == 0 {
		t.Error("an erasure by person leaves no audit entry")
	}
	if strings.Contains(r.dump(audit), alice) {
		t.Error("the audit trail holds a raw principal")
	}
}

// dump is the answer as text, for a check that something is absent from it.
func (r *rig) dump(o obj) string {
	var b strings.Builder
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case obj:
			for k, e := range x {
				b.WriteString(k + " ")
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case string:
			b.WriteString(x + " ")
		}
	}
	walk(o)
	return b.String()
}

func checkEraseScope(t testing.TB, r *rig) {
	a, b, gw, op := r.cfg.CrewA, r.cfg.CrewB, r.cfg.Gateway, r.cfg.Operator
	scope := crewScope(a.Crew)
	moot := r.name("moot")
	r.put(a.Token, scope, r.name("a1"), "alpha note one", r.name("c1"))
	r.put(a.Token, scope, r.name("a2"), "alpha note two", r.name("c2"))
	r.put(b.Token, crewScope(b.Crew), r.name("b1"), "bravo note", r.name("c3"))
	r.want(http.StatusOK, op, pathWrite, writeBody(mootScope(), moot, "a note the whole moot keeps", "admin-edit", ""))
	t.Cleanup(func() { r.post(op, pathDelete, obj{kScope: mootScope(), kID: moot}) })
	for _, token := range []string{a.Token, b.Token} {
		r.want(http.StatusForbidden, token, pathEraseScope, obj{kScope: scope})
	}
	r.want(http.StatusForbidden, op, pathEraseScope, obj{kScope: personScope(r.name("p"))})
	if _, facts, _ := eraseReport(r.want(http.StatusOK, gw, pathEraseScope, obj{kScope: scope})); facts != 2 {
		t.Errorf("erasing a crew scope removed %v facts, want 2", facts)
	}
	r.wantIDs(a.Token, scope, "the erased scope is empty")
	r.wantIDs(b.Token, crewScope(b.Crew), "another crew's scope is untouched", r.name("b1"))
	r.wantIDs(a.Token, mootScope(), "the Moot's scope is untouched", moot)
	r.want(http.StatusBadRequest, gw, pathEraseScope, obj{kScope: obj{kScope: "user", kRef: "x"}})
}

func checkErasureIsFinal(t testing.TB, r *rig) {
	a, b, op := r.cfg.CrewA, r.cfg.CrewB, r.cfg.Operator
	scope, id, text := crewScope(a.Crew), r.name("gone"), "a fact that will be erased by id"
	r.put(a.Token, scope, id, text, r.name("c1"))
	r.want(http.StatusForbidden, a.Token, pathDelete, obj{kScope: scope, kID: id})
	r.want(http.StatusForbidden, op, pathDelete, obj{kScope: personScope(r.name("p")), kID: id})
	if got := r.want(http.StatusOK, op, pathDelete, obj{kScope: crewScope(b.Crew), kID: id})["deleted"]; got != false {
		t.Errorf("deleting an id the scope never held answered deleted=%v", got)
	}
	if got := r.want(http.StatusOK, op, pathDelete, obj{kScope: scope, kID: id})["deleted"]; got != true {
		t.Errorf("deleting a live fact answered deleted=%v", got)
	}
	out := r.want(http.StatusOK, a.Token, pathWrite, writeBody(scope, id, text, r.name("c1"), ""))
	if out[kStatus] != statusRejected || out[kReason] != reasonForgot || strings.Contains(r.dump(out), text) {
		t.Errorf("a write of an erased id answered %v, want rejected for reason forgotten and no echo of the text", out)
	}
	asked := obj{kScope: scope, "ids": []string{id, r.name("never")}}
	forgot := list(r.want(http.StatusOK, op, pathForgotten, asked), "forgotten")
	if len(forgot) != 1 || forgot[0] != id {
		t.Errorf("forgotten ids: %v, want [%s]", forgot, id)
	}
	// The record is per scope: the same id in another crew is a different fact.
	r.want(http.StatusOK, b.Token, pathWrite, writeBody(crewScope(b.Crew), id, text, r.name("c2"), ""))
	r.want(http.StatusBadRequest, op, pathForgotten, obj{kScope: scope, "ids": make([]string, 5001)})
	r.want(http.StatusForbidden, a.Token, pathForgotten, obj{kScope: scope, "ids": []string{id}})
	checkScopeErasureIsFinal(t, r)
}

// checkScopeErasureIsFinal is the same rule for a whole scope erased.
func checkScopeErasureIsFinal(t testing.TB, r *rig) {
	a, gw := r.cfg.CrewA, r.cfg.Gateway
	scope, id := crewScope(a.Crew), r.name("scoped")
	r.put(a.Token, scope, id, "a fact erased with its scope", r.name("c3"))
	r.want(http.StatusOK, gw, pathEraseScope, obj{kScope: scope})
	if got := r.put(a.Token, scope, id, "a fact erased with its scope", r.name("c3"))[kReason]; got != reasonForgot {
		t.Errorf("a write after the scope was erased: reason %v, want %s", got, reasonForgot)
	}
}
