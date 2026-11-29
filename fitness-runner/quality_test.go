package main

import (
	"encoding/json"
	"errors"
	"strings"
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
	data      map[string]fakeEntry
	conflicts int
	writes    int
}

func newFakeKV() *fakeKV { return &fakeKV{data: map[string]fakeEntry{}} }

func (k *fakeKV) Get(key string) (nats.KeyValueEntry, error) {
	e, ok := k.data[key]
	if !ok {
		return nil, nats.ErrKeyNotFound
	}
	return e, nil
}

func (k *fakeKV) Create(key string, value []byte) (uint64, error) {
	k.writes++
	if _, ok := k.data[key]; ok {
		return 0, nats.ErrKeyExists
	}
	k.data[key] = fakeEntry{value, 1}
	return 1, nil
}

func (k *fakeKV) Update(key string, value []byte, last uint64) (uint64, error) {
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

const testWork = "review"

var t0 = time.UnixMilli(1_790_000_000_000)

func TestWriteResultCountsAndKeysByBuildAndWork(t *testing.T) {
	kv := newFakeKV()
	build := "hf:Qwen/Qwen3.8-27B@abc#awq"
	for i, right := range []bool{true, false, true} {
		if err := writeResult(kv, build, bus.WorkReview, right, t0.Add(time.Duration(i)*time.Second), "peer-errors.adl"); err != nil {
			t.Fatal(err)
		}
	}
	q := kv.read(t, build, bus.WorkReview)
	if q.Count != 3 || q.Right != 2 || q.Build != build || q.Work != bus.WorkReview || len(q.Recent) != 3 {
		t.Errorf("entry = %+v", q)
	}
	if q.LastUpdated != t0.Add(2*time.Second).UnixMilli() {
		t.Errorf("lastUpdated = %d", q.LastUpdated)
	}
	if _, ok := kv.data[bus.KeyToken(build)+".review"]; !ok {
		t.Errorf("key is not <escaped build>.<work>: %v", kv.data)
	}
}

func TestWriteResultKeepsEachKindOfWorkSeparate(t *testing.T) {
	kv := newFakeKV()
	_ = writeResult(kv, "b", bus.WorkReview, true, t0, "x")
	if err := writeResult(kv, "b", bus.WorkGather, false, t0, "x"); err != nil {
		t.Fatal(err)
	}
	if g, r := kv.read(t, "b", bus.WorkGather), kv.read(t, "b", bus.WorkReview); g.Count != 1 || g.Right != 0 || r.Right != 1 {
		t.Errorf("gather=%+v review=%+v", g, r)
	}
}

func TestWriteResultKeepsRecentBounded(t *testing.T) {
	kv := newFakeKV()
	for i := 0; i < recentResults+7; i++ {
		if err := writeResult(kv, "b", bus.WorkReview, i%2 == 0, t0.Add(time.Duration(i)*time.Second), "s"); err != nil {
			t.Fatal(err)
		}
	}
	q := kv.read(t, "b", bus.WorkReview)
	if q.Count != int64(recentResults+7) || len(q.Recent) != recentResults {
		t.Errorf("count=%d recent=%d", q.Count, len(q.Recent))
	}
	if q.Recent[len(q.Recent)-1].At != t0.Add(time.Duration(recentResults+6)*time.Second).UnixMilli() {
		t.Error("the newest result must be last")
	}
}

func TestWriteResultRetriesALostRace(t *testing.T) {
	kv := newFakeKV()
	_ = writeResult(kv, "b", bus.WorkReview, true, t0, "s")
	kv.conflicts = 2
	if err := writeResult(kv, "b", bus.WorkReview, true, t0, "s"); err != nil {
		t.Fatal(err)
	}
	if q := kv.read(t, "b", bus.WorkReview); q.Count != 2 {
		t.Errorf("count = %d, want 2", q.Count)
	}
	kv.conflicts = 99
	if err := writeResult(kv, "b", bus.WorkReview, true, t0, "s"); err == nil {
		t.Error("a writer that never wins must report it")
	}
}

func receiptEvents(calls ...fitnessscript.PlacedCall) []SignalEvent {
	return []SignalEvent{{Type: "done", Receipt: &fitnessscript.EventReceipt{Calls: calls}}}
}

func outcomeOf(passed bool, events []SignalEvent) *RunOutcome {
	return &RunOutcome{Assertions: []AssertionResult{{Raw: "a", Passed: passed}}, Events: events}
}

func TestQualityRecordForDeclaredWork(t *testing.T) {
	build := &fitnessscript.CallBuild{ID: "hf:m@r"}
	events := receiptEvents(
		fitnessscript.PlacedCall{Work: testWork, Build: build},
		fitnessscript.PlacedCall{Work: "gather", Build: &fitnessscript.CallBuild{ID: "hf:other@r"}},
	)
	rec, builds := qualityRecordFor(fitnessscript.FitnessTest{Tests: testWork}, outcomeOf(true, events))
	if rec == nil || !rec.Right || strings.Join(builds, ",") != "hf:m@r" || rec.Work != testWork {
		t.Fatalf("rec=%+v builds=%v", rec, builds)
	}
	if rec, _ := qualityRecordFor(fitnessscript.FitnessTest{Tests: testWork}, outcomeOf(false, events)); rec.Right {
		t.Error("a failed assertion is not right")
	}
	if rec, builds := qualityRecordFor(fitnessscript.FitnessTest{}, outcomeOf(true, events)); rec != nil || builds != nil {
		t.Error("a scenario that declares no work records nothing")
	}
}

func TestQualityRecordForUnknownBuildWritesNothingAndSaysSo(t *testing.T) {
	events := receiptEvents(fitnessscript.PlacedCall{Work: testWork})
	rec, builds := qualityRecordFor(fitnessscript.FitnessTest{Tests: testWork}, outcomeOf(true, events))
	if len(builds) != 0 || rec.Recorded || !strings.Contains(rec.Note, "no model build is known") {
		t.Errorf("rec=%+v builds=%v", rec, builds)
	}
	rec, builds = qualityRecordFor(fitnessscript.FitnessTest{Tests: testWork}, outcomeOf(true, nil))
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
	if !writeBuilds(kv, rec, []string{"hf:a@1", "hf:b@2"}, "s.adl") || kv.read(t, "hf:b@2", bus.WorkReview).Right != 1 {
		t.Error("each build gets its result")
	}
	kv.conflicts = 99
	_ = kv.data // existing entries make the next write an Update that loses
	rec = &QualityRecord{Work: testWork, Right: true}
	if writeBuilds(kv, rec, []string{"hf:a@1"}, "s.adl") || rec.Note == "" {
		t.Error("a failed write is reported in the record")
	}
}
