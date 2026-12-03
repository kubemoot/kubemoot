package api_test

import (
	"net/http"
	"testing"
)

const (
	pathDelete = "/v1/memory/delete"
	kConv      = "conversationId"
	kSource    = "source"
)

func del(scope map[string]any, id string) map[string]any {
	return map[string]any{kScope: scope, "id": id}
}

// The operator edits what an administrator curates: a crew's facts and the Moot's, which no agent writes
// directly. It writes with a conversation to name, like any fact.
func TestTheOperatorWritesAndDeletesTheMootsAndACrewsFacts(t *testing.T) {
	f := newFixture(t)
	mootScope := map[string]any{kScope: kMoot}
	crewScope := map[string]any{kScope: "crew", kRef: crewAlpha}
	for _, scope := range []map[string]any{mootScope, crewScope} {
		f.want(http.StatusOK, tokOperator, pathWrite, map[string]any{kScope: scope, kFact: map[string]any{
			"id": "f1", kText: "curated by an administrator about backups",
			kSource: map[string]any{kConv: "admin-edit"}}})
		out := f.want(http.StatusOK, tokOperator, pathExport, map[string]any{kScope: scope})
		if facts, _ := out["facts"].([]any); len(facts) != 1 {
			t.Fatalf("%v: export = %v", scope, out)
		}
		if out := f.want(http.StatusOK, tokOperator, pathDelete, del(scope, "f1")); out["deleted"] != true {
			t.Fatalf("%v: delete = %v", scope, out)
		}
		if out := f.want(http.StatusOK, tokOperator, pathDelete, del(scope, "f1")); out["deleted"] != false {
			t.Fatalf("%v: a second delete finds nothing: %v", scope, out)
		}
	}
}

func TestOnlyTheOperatorDeletesAFactAndNeverAPersons(t *testing.T) {
	f := newFixture(t)
	crewScope := map[string]any{kScope: "crew", kRef: crewAlpha}
	f.want(http.StatusForbidden, tokAlpha, pathDelete, del(crewScope, "f1"))
	f.want(http.StatusForbidden, tokGateway, pathDelete, del(crewScope, "f1"))
	f.want(http.StatusForbidden, tokOperator, pathDelete, del(person(alice), "f1"))
	f.asserting(alice)
	f.want(http.StatusForbidden, tokOperator, pathWrite, personWrite(alice, "p1", "an operator cannot write a person's memory"))
	f.want(http.StatusBadRequest, tokOperator, pathDelete, del(crewScope, ""))
}

func TestAnAgentRuntimeStillCannotWriteTheMootsScope(t *testing.T) {
	f := newFixture(t)
	f.want(http.StatusForbidden, tokAlpha, pathWrite, map[string]any{kScope: map[string]any{kScope: kMoot},
		kFact: map[string]any{"id": "m", kText: "planted", kSource: map[string]any{kConv: "c1"}}})
}
