package api_test

import (
	"net/http"
	"testing"
)

const kTrial = "trial"

func trial(name string) map[string]any { return map[string]any{kScope: kTrial, kRef: name} }

func trialIn(crew, name string) map[string]any {
	return map[string]any{kScope: kTrial, kRef: name, kCrew: crew}
}

func trialWrite(scope map[string]any, id, text string) map[string]any {
	return map[string]any{kScope: scope, kFact: map[string]any{
		"id": id, kText: text, kSource: map[string]any{kConv: "trial-conv"},
	}}
}

// A trial's memory is the runtime's of the crew that owns it, found by the CrewFitness name alone,
// and it is a scope of its own: the crew's facts are neither read nor changed.
func TestARuntimeReachesItsOwnTrialScope(t *testing.T) {
	f := newFixture(t)
	f.want(http.StatusOK, tokAlpha, pathWrite, write(crewAlpha, "live", "alpha knows the registry is slow", "c1", ""))
	f.want(http.StatusOK, tokAlpha, pathWrite, trialWrite(trial("fit-1"), "t1", "a trial note about the registry"))
	if got := hitIDs(f.want(http.StatusOK, tokAlpha, pathRecall, recall(trial("fit-1"), "registry"))); len(got) != 1 ||
		got[0] != "t1" {
		t.Fatalf("the trial reads only its own scope: %v", got)
	}
	if got := hitIDs(f.want(http.StatusOK, tokAlpha, pathRecall, recall(trial("fit-2"), "registry"))); len(got) != 0 {
		t.Fatalf("another trial starts cold: %v", got)
	}
	crew := map[string]any{kScope: kCrew, kRef: crewAlpha}
	if got := hitIDs(f.want(http.StatusOK, tokAlpha, pathRecall, recall(crew, "registry"))); len(got) != 1 ||
		got[0] != "live" {
		t.Fatalf("the crew's facts hold only the live one: %v", got)
	}
	// Naming its own crew is the same as leaving it out.
	if got := hitIDs(f.want(http.StatusOK, tokAlpha, pathRecall, recall(trialIn(crewAlpha, "fit-1"),
		"registry"))); len(got) != 1 {
		t.Fatalf("the explicit owner is the same scope: %v", got)
	}
}

// A runtime never reaches another crew's trial: not by naming the crew, and not by naming the other
// crew's CrewFitness (that is a scope of its own crew, empty and unrelated).
func TestATrialScopeOfAnotherCrewIsRefused(t *testing.T) {
	f := newFixture(t)
	f.want(http.StatusOK, tokBravo, pathWrite, trialWrite(trial("fit-b"), "b1", "bravo trial note about dns"))
	f.want(http.StatusForbidden, tokAlpha, pathRecall, recall(trialIn(crewBravo, "fit-b"), "dns"))
	f.want(http.StatusForbidden, tokAlpha, pathWrite, trialWrite(trialIn(crewBravo, "fit-b"), "x", "planted"))
	if got := hitIDs(f.want(http.StatusOK, tokAlpha, pathRecall, recall(trial("fit-b"), "dns"))); len(got) != 0 {
		t.Fatalf("alpha naming bravo's CrewFitness reads its own empty scope: %v", got)
	}
	f.want(http.StatusOK, tokAlpha, pathWrite, trialWrite(trial("fit-b"), "a1", "alpha note under that name"))
	if got := hitIDs(f.want(http.StatusOK, tokBravo, pathRecall, recall(trial("fit-b"), "note dns"))); len(got) != 1 ||
		got[0] != "b1" {
		t.Fatalf("bravo's trial is untouched by alpha's write: %v", got)
	}
}

// Unexpected inputs: a malformed trial name, a trial with no owner, and the components that have no
// business writing or recalling a trial.
func TestATrialScopeRefusesMalformedAndStrangeCallers(t *testing.T) {
	f := newFixture(t)
	f.want(http.StatusForbidden, tokAlpha, pathWrite, trialWrite(trial("Bad Name"), "x", "a note"))
	f.want(http.StatusForbidden, tokAlpha, pathRecall, recall(trial(""), "x"))
	f.want(http.StatusBadRequest, tokOperator, pathExport, map[string]any{kScope: trial("fit-1")})
	f.want(http.StatusForbidden, tokGateway, pathWrite, trialWrite(trialIn(crewAlpha, "fit-1"), "x", "a note"))
	f.want(http.StatusForbidden, tokOperator, pathWrite, trialWrite(trialIn(crewAlpha, "fit-1"), "x", "a note"))
	f.want(http.StatusForbidden, tokOperator, pathRecall, recall(trialIn(crewAlpha, "fit-1"), "x"))
}

// A trial scope is erased as a crew scope is: by the operator or the gateway (never a runtime), the
// facts leave a forgotten record, and the audit entry names the trial.
func TestATrialScopeIsErasedLikeACrewScope(t *testing.T) {
	f := newFixture(t)
	f.want(http.StatusOK, tokAlpha, pathWrite, write(crewAlpha, "live", "alpha knows the registry is slow", "c1", ""))
	f.want(http.StatusOK, tokAlpha, pathWrite, trialWrite(trial("fit-1"), "t1", "a trial note about the registry"))
	f.want(http.StatusForbidden, tokAlpha, pathErase, map[string]any{kScope: trialIn(crewAlpha, "fit-1")})
	// The operator names the owner; a name with no owner is refused.
	f.want(http.StatusBadRequest, tokOperator, pathErase, map[string]any{kScope: trial("fit-1")})
	out := f.want(http.StatusOK, tokOperator, pathExport, map[string]any{kScope: trialIn(crewAlpha, "fit-1")})
	if facts, _ := out["facts"].([]any); len(facts) != 1 {
		t.Fatalf("the trial's export: %v", out)
	}
	rep := f.want(http.StatusOK, tokOperator, pathErase, map[string]any{kScope: trialIn(crewAlpha, "fit-1")})
	if rep["facts"] != float64(1) {
		t.Fatalf("the trial held one fact: %v", rep)
	}
	if got := hitIDs(f.want(http.StatusOK, tokAlpha, pathRecall, recall(trial("fit-1"), "registry"))); len(got) != 0 {
		t.Fatalf("the trial is empty after the erasure: %v", got)
	}
	f.want(http.StatusOK, tokOperator, pathErase, map[string]any{kScope: trialIn(crewAlpha, "fit-1")})
	if got := hitIDs(f.want(http.StatusOK, tokAlpha, pathRecall, recall(map[string]any{kScope: kCrew, kRef: crewAlpha},
		"registry"))); len(got) != 1 {
		t.Fatalf("the crew's own fact survives: %v", got)
	}
	if out := f.want(http.StatusOK, tokAlpha, pathWrite, trialWrite(trial("fit-1"), "t1", "x")); out["reason"] != "forgotten" {
		t.Fatalf("an erased trial fact is not taken back: %v", out)
	}
	if a := f.want(http.StatusOK, tokOperator, "/v1/audit/list", map[string]any{kAction: "erase.scope"}); a["entries"] == nil {
		t.Fatalf("the erasure is audited: %v", a)
	}
}
