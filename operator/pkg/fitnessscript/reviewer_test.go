package fitnessscript

import (
	"strings"
	"testing"
)

const (
	sigConcern = "concern"
	workGather = "gather"
)

func doneWith(r *EventReceipt, more ...SignalEvent) []SignalEvent {
	return append(more, SignalEvent{Type: evDone, Receipt: r})
}

func TestTestsDeclaration(t *testing.T) {
	adl := ParseFitnessTest("DESCRIPTION d\nTESTS Review\nDEFINE CONST QUESTION AS \"q\"\nASSERT(synthesis is non-empty)\n")
	if adl.Tests != WorkFactCheck {
		t.Errorf("adl Tests = %q", adl.Tests)
	}
	md := ParseFitnessTest("# Title\n\nTests: `calculate`\n\nWhat is 2+2?\n\n- synthesis is non-empty\n")
	if md.Tests != "calculate" || md.Constants["QUESTION"] != "What is 2+2?" {
		t.Errorf("md Tests = %q question = %q", md.Tests, md.Constants["QUESTION"])
	}
	if none := ParseFitnessTest("DESCRIPTION d\n"); none.Tests != "" {
		t.Errorf("no declaration must leave Tests empty, got %q", none.Tests)
	}
	if !ValidWork(workGather) || ValidWork("guess") || ValidWork("") {
		t.Error("ValidWork must accept the five words only")
	}
}

func TestReviewerSignalsAssertion(t *testing.T) {
	a := classifyAssertion("a reviewer signals concern OR question OR block")
	if a.Kind != KindReviewerSignals || strings.Join(a.Terms, ",") != "concern,question,block" {
		t.Fatalf("parsed %v %v", a.Kind, a.Terms)
	}
	agents := []ReceiptAgent{
		{Agent: "k8s-advisor", Signal: sigConcern, Work: WorkFactCheck},
		{Agent: "worker", Signal: sigAgree, Work: workGather},
	}
	cases := []struct {
		name   string
		events []SignalEvent
		want   bool
	}{
		{"a reviewer raised a concern", doneWith(&EventReceipt{Agents: agents}), true},
		{"only a worker concerned", doneWith(&EventReceipt{Agents: []ReceiptAgent{
			{Agent: "w", Signal: sigConcern, Work: workGather}, {Agent: "r", Signal: sigAgree, Work: WorkFactCheck}}}), false},
		{"an earlier finding by the reviewer counts", doneWith(&EventReceipt{Agents: []ReceiptAgent{
			{Agent: "r", Signal: sigAgree, Work: WorkFactCheck}}},
			SignalEvent{Type: evFinding, Agent: "r", Signal: "block"}), true},
		{"no reviewer", doneWith(&EventReceipt{Agents: []ReceiptAgent{{Agent: "w", Signal: sigConcern, Work: workGather}}}), false},
		{"no receipt", []SignalEvent{{Type: evDone}}, false},
	}
	for _, c := range cases {
		if r := EvaluateAssertion(a, RunState{PostOK: true, Events: c.events}); r.Passed != c.want {
			t.Errorf("%s: passed=%v (%s)", c.name, r.Passed, r.Message)
		}
	}
	bare := classifyAssertion("a reviewer signals nothing")
	if r := EvaluateAssertion(bare, RunState{PostOK: true, Events: doneWith(&EventReceipt{})}); r.Passed {
		t.Error("an assertion naming no signal must not pass")
	}
}

func TestWorkBuilds(t *testing.T) {
	events := doneWith(&EventReceipt{Calls: []PlacedCall{
		{Work: WorkFactCheck, Build: &CallBuild{ID: "hf:a@1"}},
		{Work: WorkFactCheck, Build: &CallBuild{ID: "hf:a@1"}},
		{Work: WorkFactCheck, Build: &CallBuild{ID: "hf:b@2"}},
		{Work: WorkFactCheck},
		{Work: workGather, Build: &CallBuild{ID: "hf:c@3"}},
	}})
	builds, unknown := WorkBuilds(events, "fact-check")
	if strings.Join(builds, ",") != "hf:a@1,hf:b@2" || unknown != 1 {
		t.Errorf("builds=%v unknown=%d", builds, unknown)
	}
	if b, u := WorkBuilds([]SignalEvent{{Type: evDone}}, "fact-check"); b != nil || u != 0 {
		t.Error("no receipt, no builds")
	}
}

func TestTheReviewerNamedIsTheFirstByName(t *testing.T) {
	a := classifyAssertion("a reviewer signals concern")
	receipt := &EventReceipt{Agents: []ReceiptAgent{
		{Agent: "zeta", Signal: sigConcern, Work: WorkFactCheck},
		{Agent: "alpha", Signal: sigConcern, Work: WorkFactCheck},
	}}
	for i := 0; i < 20; i++ {
		if r := EvaluateAssertion(a, RunState{PostOK: true, Events: doneWith(receipt)}); r.Message != "reviewer alpha signalled concern" {
			t.Fatalf("message = %q", r.Message)
		}
	}
}

func TestIsContentSeparatesTheWorkFromThePlumbing(t *testing.T) {
	for _, k := range []AssertionKind{KindSynthesisContains, KindSynthesisNotContains, KindSynthesisMatches,
		KindSynthesisNotMatches, KindSynthesisMatchCount, KindReviewerSignals, KindMinSpecialistAgrees} {
		if !IsContent(k) {
			t.Errorf("kind %v judges content", k)
		}
	}
	for _, k := range []AssertionKind{KindPostReturns200, KindSseEmits, KindSseEmitsWithin, KindCompletesWithin,
		KindCoordinatorSynthesizes, KindSynthesisNonEmpty, KindDeferred, KindCustom} {
		if IsContent(k) {
			t.Errorf("kind %v is not the work", k)
		}
	}
}
