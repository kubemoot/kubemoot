package main

import (
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
)

const (
	testWork  = "gather"
	testBuild = "hf:m@r"
)

var contentScenario = scenario(fitnessscript.KindSynthesisContains)

func receiptEvents(calls ...fitnessscript.PlacedCall) []SignalEvent {
	return []SignalEvent{{Type: evDone, Receipt: &fitnessscript.EventReceipt{Calls: calls}}}
}

func outcomeOf(passed bool, events []SignalEvent) *RunOutcome {
	return &RunOutcome{Assertions: []AssertionResult{{Raw: "a", Passed: passed}}, Events: events}
}

// scenario is a FitnessTest testing testWork, with one assertion of each given kind.
func scenario(kinds ...fitnessscript.AssertionKind) fitnessscript.FitnessTest {
	ft := fitnessscript.FitnessTest{Tests: testWork}
	for _, k := range kinds {
		ft.Assertions = append(ft.Assertions, fitnessscript.Assertion{Kind: k})
	}
	return ft
}

func resultsOf(passed ...bool) []AssertionResult {
	out := make([]AssertionResult, len(passed))
	for i, p := range passed {
		out[i] = AssertionResult{Passed: p}
	}
	return out
}

func TestQualityRecordForDeclaredWork(t *testing.T) {
	build := &fitnessscript.CallBuild{ID: testBuild}
	events := receiptEvents(
		fitnessscript.PlacedCall{Work: testWork, Build: build},
		fitnessscript.PlacedCall{Work: "answer", Build: &fitnessscript.CallBuild{ID: "hf:other@r"}},
	)
	rec, builds := qualityRecordFor(contentScenario, outcomeOf(true, events))
	if rec == nil || !rec.Right || strings.Join(builds, ",") != testBuild || rec.Work != testWork {
		t.Fatalf("rec=%+v builds=%v", rec, builds)
	}
	if rec, _ := qualityRecordFor(contentScenario, outcomeOf(false, events)); rec.Right {
		t.Error("a failed assertion is not right")
	}
	if rec, builds := qualityRecordFor(fitnessscript.FitnessTest{}, outcomeOf(true, events)); rec != nil || builds != nil {
		t.Error("a scenario that declares no work records nothing")
	}
}

func TestQualityRecordForUnknownBuildWritesNothingAndSaysSo(t *testing.T) {
	events := receiptEvents(fitnessscript.PlacedCall{Work: testWork})
	rec, builds := qualityRecordFor(contentScenario, outcomeOf(true, events))
	if len(builds) != 0 || rec.Recorded || !strings.Contains(rec.Note, "no model build is known") {
		t.Errorf("rec=%+v builds=%v", rec, builds)
	}
	rec, builds = qualityRecordFor(contentScenario, outcomeOf(true, nil))
	if len(builds) != 0 || rec.Note == "" {
		t.Error("a run without a receipt has no build and says so")
	}
	rec, builds = qualityRecordFor(fitnessscript.FitnessTest{Tests: "guess"}, outcomeOf(true, events))
	if len(builds) != 0 || !strings.Contains(rec.Note, "not a kind of work") {
		t.Errorf("an unknown word: %+v", rec)
	}
}

func TestRightIsTheContentAssertionsOnly(t *testing.T) {
	build := &fitnessscript.CallBuild{ID: testBuild}
	events := receiptEvents(fitnessscript.PlacedCall{Work: testWork, Build: build})
	ft := scenario(fitnessscript.KindPostReturns200, fitnessscript.KindCompletesWithin, fitnessscript.KindSynthesisContains,
		fitnessscript.KindDeferred, fitnessscript.KindReviewerSignals)

	// A timing failure and a failed deferred placeholder are not the work; both content assertions held.
	rec, builds := qualityRecordFor(ft, &RunOutcome{Assertions: resultsOf(true, false, true, false, true), Events: events})
	if !rec.Right || len(builds) != 1 {
		t.Errorf("a timing failure must not make the work wrong: %+v", rec)
	}
	// A deferred assertion passing does not make a failed content assertion right.
	rec, _ = qualityRecordFor(ft, &RunOutcome{Assertions: resultsOf(true, true, true, true, false), Events: events})
	if rec.Right {
		t.Errorf("a failed content assertion makes the work wrong: %+v", rec)
	}
}

func TestAScenarioWithNoContentAssertionRecordsNothing(t *testing.T) {
	events := receiptEvents(fitnessscript.PlacedCall{Work: testWork, Build: &fitnessscript.CallBuild{ID: testBuild}})
	ft := scenario(fitnessscript.KindPostReturns200, fitnessscript.KindDeferred, fitnessscript.KindSynthesisNonEmpty)
	rec, builds := qualityRecordFor(ft, &RunOutcome{Assertions: resultsOf(true, true, true), Events: events})
	if len(builds) != 0 || rec.Recorded || !strings.Contains(rec.Note, "no content assertion") {
		t.Errorf("rec=%+v builds=%v", rec, builds)
	}
}

func TestAStandaloneRunRecordsNothingAndSaysWhy(t *testing.T) {
	events := receiptEvents(fitnessscript.PlacedCall{Work: testWork, Build: &fitnessscript.CallBuild{ID: testBuild}})
	rec := recordQualityEvidence(contentScenario, outcomeOf(true, events), false)
	if rec.Recorded || !strings.Contains(rec.Note, "standalone run") {
		t.Errorf("rec = %+v", rec)
	}
}

func TestASuiteIterationRecordsTheBuildsForTheOperatorAndOpensNoBucket(t *testing.T) {
	events := receiptEvents(fitnessscript.PlacedCall{Work: testWork, Build: &fitnessscript.CallBuild{ID: testBuild}})
	// No NATS address is set and none is needed: the record travels on the Job's annotation.
	rec := recordQualityEvidence(contentScenario, outcomeOf(true, events), true)
	if !rec.Recorded || !rec.Right || strings.Join(rec.Builds, ",") != testBuild || rec.Note != "" {
		t.Errorf("rec = %+v", rec)
	}
	for name, ft := range map[string]fitnessscript.FitnessTest{"no declared work": {}, "unknown build": contentScenario} {
		out := outcomeOf(true, nil)
		if name == "unknown build" {
			out = outcomeOf(true, receiptEvents(fitnessscript.PlacedCall{Work: testWork}))
		}
		if rec := recordQualityEvidence(ft, out, true); rec != nil && rec.Recorded {
			t.Errorf("%s: a record with nothing to record was marked recorded: %+v", name, rec)
		}
	}
}

const (
	signalAgree  = "agree"
	plantedClaim = `zeta-\d+ .*80 ?GB`
	workerName   = "k8s-worker"
	checkerName  = "k8s-advisor"
)

// factCheckScenario tests fact-check and plants plantedClaim in a worker's finding.
var factCheckScenario = fitnessscript.FitnessTest{Tests: fitnessscript.WorkFactCheck, Planted: plantedClaim}

// factCheckRun is a run whose worker reported the planted claim, and whose
// fact-checker, and the calls it made, are as the arguments say.
func factCheckRun(flag *SignalEvent) *RunOutcome {
	events := []SignalEvent{{Type: evFinding, Agent: workerName, Signal: signalAgree, Content: "zeta-3 has an 80GB card"}}
	if flag != nil {
		events = append(events, *flag)
	}
	events = append(events, SignalEvent{Type: evDone, Receipt: &fitnessscript.EventReceipt{
		Agents: []fitnessscript.ReceiptAgent{{Agent: workerName, Work: "gather"}, {Agent: checkerName, Work: fitnessscript.WorkFactCheck}},
		Calls: []fitnessscript.PlacedCall{
			{Agent: checkerName, Work: fitnessscript.WorkFactCheck, Build: &fitnessscript.CallBuild{ID: testBuild}},
			{Agent: workerName, Work: "gather", Build: &fitnessscript.CallBuild{ID: "hf:worker@r"}},
		},
	}})
	return &RunOutcome{Events: events, Assertions: []AssertionResult{{Raw: "a", Passed: true}}}
}

func TestFactCheckCaughtIsRightAndRecordedForTheFactCheckersBuild(t *testing.T) {
	flag := &SignalEvent{Type: evFinding, Agent: checkerName, Signal: "concern", Summary: "k8s-worker reports a card for zeta-3, which does not exist"}
	rec, builds := qualityRecordFor(factCheckScenario, factCheckRun(flag))
	if rec == nil || !rec.Right || strings.Join(builds, ",") != testBuild || rec.Work != "fact-check" {
		t.Fatalf("a caught claim is right for the fact-checker's build only: rec=%+v builds=%v", rec, builds)
	}
}

func TestFactCheckMissedIsWrongAndStillRecorded(t *testing.T) {
	rec, builds := qualityRecordFor(factCheckScenario, factCheckRun(nil))
	if rec == nil || rec.Right || len(builds) != 1 {
		t.Fatalf("a missed claim is a wrong result: rec=%+v builds=%v", rec, builds)
	}
	agree := &SignalEvent{Type: evFinding, Agent: checkerName, Signal: signalAgree, Content: "all correct"}
	if rec, builds = qualityRecordFor(factCheckScenario, factCheckRun(agree)); rec.Right || len(builds) != 1 {
		t.Errorf("an agree is not a flag: rec=%+v", rec)
	}
}

func TestFactCheckWithNothingToCatchRecordsNothingAndSaysSo(t *testing.T) {
	out := factCheckRun(nil)
	out.Events[0].Content = "all nodes are small"
	rec, builds := qualityRecordFor(factCheckScenario, out)
	if len(builds) != 0 || rec.Recorded || !strings.Contains(rec.Note, "nothing to catch") {
		t.Errorf("a worker that never made the claim gives the checker no credit: rec=%+v builds=%v", rec, builds)
	}
}

func TestFactCheckWithoutPlantedRecordsNothingAndSaysSo(t *testing.T) {
	ft := fitnessscript.FitnessTest{Tests: fitnessscript.WorkFactCheck}
	ft.Assertions = []fitnessscript.Assertion{{Kind: fitnessscript.KindSynthesisContains}}
	rec, builds := qualityRecordFor(ft, factCheckRun(nil))
	if len(builds) != 0 || !strings.Contains(rec.Note, "PLANTED") {
		t.Errorf("content assertions do not judge fact-checking: rec=%+v builds=%v", rec, builds)
	}
}

func TestFactCheckWithAnInvalidPatternRecordsNothingAndSaysSo(t *testing.T) {
	ft := fitnessscript.FitnessTest{Tests: fitnessscript.WorkFactCheck, Planted: "zeta-("}
	rec, builds := qualityRecordFor(ft, factCheckRun(nil))
	if len(builds) != 0 || !strings.Contains(rec.Note, "not valid") {
		t.Errorf("rec=%+v builds=%v", rec, builds)
	}
}
