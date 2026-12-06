package api_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

const (
	adminEdit     = "admin-edit"
	pathDelete    = "/v1/memory/delete"
	pathForgotten = "/v1/memory/forgotten"
	kIDs          = "ids"
	kConv         = "conversationId"
	kSource       = "source"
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
			kSource: map[string]any{kConv: adminEdit}}})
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

// A fact the administrator deleted stays forgotten: the write of its id is rejected, the operator can ask
// which ids a scope forgot (an import's dry run), and nothing else may.
func TestADeletedFactStaysForgottenAndOnlyTheOperatorAsks(t *testing.T) {
	f := newFixture(t)
	crewScope := map[string]any{kScope: kCrew, kRef: crewAlpha}
	body := map[string]any{kScope: crewScope, kFact: map[string]any{
		"id": "f1", kText: "curated by an administrator about backups", kSource: map[string]any{kConv: adminEdit}}}
	f.want(http.StatusOK, tokOperator, pathWrite, body)
	f.want(http.StatusOK, tokOperator, pathDelete, del(crewScope, "f1"))
	if out := f.want(http.StatusOK, tokOperator, pathWrite, body); out["status"] != "rejected" || out["reason"] != "forgotten" {
		t.Fatalf("a deleted fact is not written again: %v", out)
	}
	ask := map[string]any{kScope: crewScope, kIDs: []string{"f1", "f2"}}
	out := f.want(http.StatusOK, tokOperator, pathForgotten, ask)
	if got, _ := out["forgotten"].([]any); len(got) != 1 || got[0] != "f1" {
		t.Fatalf("forgotten = %v", out)
	}
	f.want(http.StatusForbidden, tokAlpha, pathForgotten, ask)
	f.want(http.StatusForbidden, tokGateway, pathForgotten, ask)
	f.want(http.StatusForbidden, tokOperator, pathForgotten, map[string]any{kScope: person(alice), kIDs: []string{"f1"}})
	many := make([]string, store.MaxForgottenIDs+1)
	for i := range many {
		many[i] = fmt.Sprint("id", i)
	}
	f.want(http.StatusBadRequest, tokOperator, pathForgotten, map[string]any{kScope: crewScope, kIDs: many})
}

// A write names its condition: add fails with 409 when the fact is there, edit with 404 when it is not,
// and a mode the API does not define is a bad request. A refused write changes nothing.
func TestAWriteModeIsAConditionOnTheFact(t *testing.T) {
	f := newFixture(t)
	crewScope := map[string]any{kScope: kCrew, kRef: crewAlpha}
	body := func(mode, text string) map[string]any {
		b := map[string]any{kScope: crewScope, "mode": mode, kFact: map[string]any{
			"id": "f1", kText: text, kSource: map[string]any{kConv: adminEdit}}}
		return b
	}
	f.want(http.StatusNotFound, tokOperator, pathWrite, body("edit", "edited words about backups"))
	f.want(http.StatusOK, tokOperator, pathWrite, body("add", "added words about backups"))
	f.want(http.StatusConflict, tokOperator, pathWrite, body("add", "added again about backups"))
	out := f.want(http.StatusOK, tokOperator, pathWrite, body("edit", "edited words about backups"))
	if out["status"] != "replaced" {
		t.Fatalf("an edit of a live fact replaces it: %v", out)
	}
	f.want(http.StatusBadRequest, tokOperator, pathWrite, body("upsert", "mode that does not exist"))
	exp := f.want(http.StatusOK, tokOperator, pathExport, map[string]any{kScope: crewScope})
	if facts, _ := exp["facts"].([]any); len(facts) != 1 {
		t.Fatalf("refused writes change nothing: %v", exp)
	}
}
