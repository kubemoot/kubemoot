package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
)

type fakeEntry struct {
	value    []byte
	revision uint64
}

func (e fakeEntry) Value() []byte              { return e.value }
func (e fakeEntry) Revision() uint64           { return e.revision }
func (e fakeEntry) Bucket() string             { return "" }
func (e fakeEntry) Key() string                { return "" }
func (e fakeEntry) Created() time.Time         { return time.Time{} }
func (e fakeEntry) Delta() uint64              { return 0 }
func (e fakeEntry) Operation() nats.KeyValueOp { return nats.KeyValuePut }

// fakeKV is an in-memory bucket; conflicts makes the first n writes lose the race.
type fakeKV struct {
	mu        sync.Mutex
	data      map[string]fakeEntry
	conflicts int
	writes    int
}

func newFakeKV() *fakeKV { return &fakeKV{data: map[string]fakeEntry{}} }

func (k *fakeKV) Get(key string) (nats.KeyValueEntry, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	e, ok := k.data[key]
	if !ok {
		return nil, nats.ErrKeyNotFound
	}
	return e, nil
}

func (k *fakeKV) Create(key string, value []byte) (uint64, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.writes++
	if _, ok := k.data[key]; ok {
		return 0, nats.ErrKeyExists
	}
	k.data[key] = fakeEntry{value, 1}
	return 1, nil
}

func (k *fakeKV) Update(key string, value []byte, last uint64) (uint64, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.writes++
	if k.conflicts > 0 {
		k.conflicts--
		return 0, errors.New("nats: wrong last sequence: 9")
	}
	cur := k.data[key]
	if cur.revision != last {
		return 0, errors.New("nats: wrong last sequence: 9")
	}
	k.data[key] = fakeEntry{value, last + 1}
	return last + 1, nil
}

func (k *fakeKV) read(t *testing.T, build string, work bus.Work) bus.ModelQuality {
	t.Helper()
	e, ok := k.data[bus.QualityKey(build, work)]
	if !ok {
		t.Fatalf("no entry for %s.%s", build, work)
	}
	var q bus.ModelQuality
	if err := json.Unmarshal(e.value, &q); err != nil {
		t.Fatal(err)
	}
	return q
}

const (
	testWork  = "gather"
	testBuild = "hf:m@r"
)

func init() { retryDelay = func(int) time.Duration { return 0 } }

var contentScenario = scenario(fitnessscript.KindSynthesisContains)

var t0 = time.UnixMilli(1_790_000_000_000)

func TestWriteResultCountsAndKeysByBuildAndWork(t *testing.T) {
	kv := newFakeKV()
	build := "hf:Qwen/Qwen3.8-27B@abc#awq"
	for i, right := range []bool{true, false, true} {
		if err := writeResult(kv, build, bus.WorkFactCheck, right, t0.Add(time.Duration(i)*time.Second), "peer-errors.adl"); err != nil {
			t.Fatal(err)
		}
	}
	q := kv.read(t, build, bus.WorkFactCheck)
	if q.Count != 3 || q.Right != 2 || q.Build != build || q.Work != bus.WorkFactCheck || len(q.Recent) != 3 {
		t.Errorf("entry = %+v", q)
	}
	if q.LastUpdated != t0.Add(2*time.Second).UnixMilli() {
		t.Errorf("lastUpdated = %d", q.LastUpdated)
	}
	if _, ok := kv.data[bus.KeyToken(build)+".fact-check"]; !ok {
		t.Errorf("key is not <escaped build>.<work>: %v", kv.data)
	}
}

func TestFactCheckEvidenceIsNeverWrittenUnderTheOldWord(t *testing.T) {
	kv := newFakeKV()
	if err := writeResult(kv, "b", bus.WorkFactCheck, true, t0, "x"); err != nil {
		t.Fatal(err)
	}
	if _, old := kv.data[bus.KeyToken("b")+".review"]; old {
		t.Error("fact-check evidence is never written under the old word")
	}
}

func TestWriteResultKeepsEachKindOfWorkSeparate(t *testing.T) {
	kv := newFakeKV()
	_ = writeResult(kv, "b", bus.WorkFactCheck, true, t0, "x")
	if err := writeResult(kv, "b", bus.WorkGather, false, t0, "x"); err != nil {
		t.Fatal(err)
	}
	if g, r := kv.read(t, "b", bus.WorkGather), kv.read(t, "b", bus.WorkFactCheck); g.Count != 1 || g.Right != 0 || r.Right != 1 {
		t.Errorf("gather=%+v review=%+v", g, r)
	}
}

func TestWriteResultKeepsRecentBounded(t *testing.T) {
	kv := newFakeKV()
	for i := 0; i < recentResults+7; i++ {
		if err := writeResult(kv, "b", bus.WorkFactCheck, i%2 == 0, t0.Add(time.Duration(i)*time.Second), "s"); err != nil {
			t.Fatal(err)
		}
	}
	q := kv.read(t, "b", bus.WorkFactCheck)
	if q.Count != int64(recentResults+7) || len(q.Recent) != recentResults {
		t.Errorf("count=%d recent=%d", q.Count, len(q.Recent))
	}
	if q.Recent[len(q.Recent)-1].At != t0.Add(time.Duration(recentResults+6)*time.Second).UnixMilli() {
		t.Error("the newest result must be last")
	}
}

func TestWriteResultRetriesALostRace(t *testing.T) {
	kv := newFakeKV()
	_ = writeResult(kv, "b", bus.WorkFactCheck, true, t0, "s")
	kv.conflicts = 2
	if err := writeResult(kv, "b", bus.WorkFactCheck, true, t0, "s"); err != nil {
		t.Fatal(err)
	}
	if q := kv.read(t, "b", bus.WorkFactCheck); q.Count != 2 {
		t.Errorf("count = %d, want 2", q.Count)
	}
	kv.conflicts = 99
	if err := writeResult(kv, "b", bus.WorkFactCheck, true, t0, "s"); err == nil {
		t.Error("a writer that never wins must report it")
	}
}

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

func TestWriteBuildsWritesEveryBuildAndReportsFailure(t *testing.T) {
	kv := newFakeKV()
	rec := &QualityRecord{Work: testWork, Right: true}
	if !writeBuilds(kv, rec, []string{"hf:a@1", "hf:b@2"}, "s.adl") || kv.read(t, "hf:b@2", bus.Work(testWork)).Right != 1 {
		t.Error("each build gets its result")
	}
	kv.conflicts = 99
	_ = kv.data // existing entries make the next write an Update that loses
	rec = &QualityRecord{Work: testWork, Right: true}
	if writeBuilds(kv, rec, []string{"hf:a@1"}, "s.adl") || rec.Note == "" {
		t.Error("a failed write is reported in the record")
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

func TestAStandaloneRunWritesNothingAndSaysWhy(t *testing.T) {
	events := receiptEvents(fitnessscript.PlacedCall{Work: testWork, Build: &fitnessscript.CallBuild{ID: testBuild}})
	rec := recordQualityEvidence(contentScenario, outcomeOf(true, events), "s.adl", "nats://x:4222", false)
	if rec.Recorded || !strings.Contains(rec.Note, "standalone run") {
		t.Errorf("rec = %+v", rec)
	}
}

func TestConcurrentWritersAllLand(t *testing.T) {
	kv := newFakeKV()
	const writers = 8
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- writeResult(kv, testBuild, bus.WorkFactCheck, true, t0, "s")
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if q := kv.read(t, testBuild, bus.WorkFactCheck); q.Count != writers || q.Right != writers {
		t.Errorf("entry = %+v, want %d results", q, writers)
	}
}

func TestAConflictIsRecognizedByItsJetStreamErrorCode(t *testing.T) {
	api := &nats.APIError{ErrorCode: nats.JSErrCodeStreamWrongLastSequence, Description: "something else"}
	if !isWrongSequence(api) || !isWrongSequence(fmt.Errorf("wrapped: %w", api)) {
		t.Error("error code 10071 is a lost compare-and-set")
	}
	if isWrongSequence(errors.New("connection refused")) || isWrongSequence(nil) {
		t.Error("another error is not a conflict")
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
