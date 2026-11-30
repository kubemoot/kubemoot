/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package calibrationstore

import (
	"errors"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

const (
	testBuild = "hf:qwen/qwen3-32b@abc#awq"
	testClass = "nvidia-geforce-rtx-5090-32gib"
)

type fakeEntry struct {
	value    []byte
	revision uint64
	nats.KeyValueEntry
}

func (e fakeEntry) Value() []byte    { return e.value }
func (e fakeEntry) Revision() uint64 { return e.revision }

// fakeKV is a bucket with compare-and-set; beforeWrite runs before each write, so a test
// can make another writer win the race.
type fakeKV struct {
	values      map[string][]byte
	revisions   map[string]uint64
	beforeWrite func(attempt int)
	writes      int
	getErr      error
}

func newFakeKV() *fakeKV {
	return &fakeKV{values: map[string][]byte{}, revisions: map[string]uint64{}}
}

func (k *fakeKV) Get(key string) (nats.KeyValueEntry, error) {
	if k.getErr != nil {
		return nil, k.getErr
	}
	v, ok := k.values[key]
	if !ok {
		return nil, nats.ErrKeyNotFound
	}
	return fakeEntry{value: v, revision: k.revisions[key]}, nil
}

func (k *fakeKV) Create(key string, value []byte) (uint64, error) {
	k.writes++
	if k.beforeWrite != nil {
		k.beforeWrite(k.writes)
	}
	if _, ok := k.values[key]; ok {
		return 0, nats.ErrKeyExists
	}
	k.values[key], k.revisions[key] = value, 1
	return 1, nil
}

func (k *fakeKV) Update(key string, value []byte, last uint64) (uint64, error) {
	k.writes++
	if k.beforeWrite != nil {
		k.beforeWrite(k.writes)
	}
	if k.revisions[key] != last {
		return 0, &nats.APIError{ErrorCode: nats.JSErrCodeStreamWrongLastSequence}
	}
	k.values[key], k.revisions[key] = value, last+1
	return last + 1, nil
}

func newStore(kv KV) *Store {
	at := time.UnixMilli(1_700_000_000_000)
	return &Store{KV: kv, Now: func() time.Time { return at }}
}

func TestClassNamesTheAcceleratorByWhatTheStatusReports(t *testing.T) {
	cases := []struct {
		product string
		mib     int64
		want    string
	}{
		{"NVIDIA GeForce RTX 5090", 32607, "nvidia-geforce-rtx-5090-32gib"},
		{"NVIDIA GeForce RTX 4090", 24564, "nvidia-geforce-rtx-4090-24gib"},
		{"  AMD  Instinct/MI300X ", 196608, "amd-instinct-mi300x-192gib"},
		{"", 8192, "accelerator-8gib"},
		{"Tesla T4", 0, ""},
	}
	for _, c := range cases {
		if got := Class(c.product, c.mib); got != c.want {
			t.Errorf("Class(%q, %d) = %q, want %q", c.product, c.mib, got, c.want)
		}
	}
	if Class("RTX 5090", 32607) == Class("RTX 4090", 24564) {
		t.Error("two accelerators must be two classes")
	}
}

func TestRecordThenGet(t *testing.T) {
	st := newStore(newFakeKV())
	if _, ok, err := st.Get(testBuild, testClass); ok || err != nil {
		t.Fatalf("an empty store has no entry: %v %v", ok, err)
	}
	err := st.Record(Sample{Build: testBuild, Class: testClass, LoadSeconds: 50, GenerationTokensPerSecond: 78, PromptTokensPerSecond: 3000})
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.Get(testBuild, testClass)
	if err != nil || !ok {
		t.Fatalf("Get = %v %v", ok, err)
	}
	want := bus.ModelCalibration{Build: testBuild, Class: testClass, LoadSeconds: 50, GenerationTokensPerSecond: 78,
		PromptTokensPerSecond: 3000, Count: 1, LastUpdated: 1_700_000_000_000}
	if got != want {
		t.Errorf("entry = %+v, want %+v", got, want)
	}
}

func TestEntriesAreKeyedByBuildAndClass(t *testing.T) {
	kv := newFakeKV()
	st := newStore(kv)
	_ = st.Record(Sample{Build: testBuild, Class: testClass, GenerationTokensPerSecond: 78})
	if _, ok, _ := st.Get(testBuild, "nvidia-geforce-rtx-4090-24gib"); ok {
		t.Error("another class must not read this class's entry")
	}
	if _, ok, _ := st.Get("hf:other@x", testClass); ok {
		t.Error("another build must not read this build's entry")
	}
	if _, ok := kv.values[bus.CalibrationKey(testBuild, testClass)]; !ok {
		t.Errorf("the entry is under the escaped build and class key; have %v", kv.values)
	}
}

func TestRecordAveragesAndKeepsWhatASampleLacks(t *testing.T) {
	st := newStore(newFakeKV())
	_ = st.Record(Sample{Build: testBuild, Class: testClass, LoadSeconds: 40, GenerationTokensPerSecond: 70, PromptTokensPerSecond: 3000})
	_ = st.Record(Sample{Build: testBuild, Class: testClass, LoadSeconds: 60, GenerationTokensPerSecond: 90})
	got, _, _ := st.Get(testBuild, testClass)
	if got.Count != 2 || got.LoadSeconds != 50 || got.GenerationTokensPerSecond != 80 || got.PromptTokensPerSecond != 3000 {
		t.Errorf("entry = %+v", got)
	}
}

func TestRecordIgnoresASampleThatSaysNothing(t *testing.T) {
	kv := newFakeKV()
	st := newStore(kv)
	for _, s := range []Sample{{Build: testBuild, Class: testClass}, {Class: testClass, LoadSeconds: 5}, {Build: testBuild, LoadSeconds: 5}} {
		if err := st.Record(s); err != nil {
			t.Fatal(err)
		}
	}
	if len(kv.values) != 0 {
		t.Errorf("nothing should be written: %v", kv.values)
	}
}

func TestARecordThatLosesTheRaceIsReadAgainAndRetried(t *testing.T) {
	retryDelay = func(int) time.Duration { return 0 }
	kv := newFakeKV()
	st := newStore(kv)
	_ = st.Record(Sample{Build: testBuild, Class: testClass, GenerationTokensPerSecond: 60})
	// Another writer lands between this writer's read and its update, once.
	kv.beforeWrite = func(attempt int) {
		if attempt == 2 {
			key := bus.CalibrationKey(testBuild, testClass)
			kv.revisions[key]++
		}
	}
	if err := st.Record(Sample{Build: testBuild, Class: testClass, GenerationTokensPerSecond: 80}); err != nil {
		t.Fatal(err)
	}
	if kv.writes != 3 {
		t.Errorf("writes = %d, want the first, the lost one and the retry", kv.writes)
	}
	got, _, _ := st.Get(testBuild, testClass)
	if got.Count != 2 || got.GenerationTokensPerSecond != 70 {
		t.Errorf("the retry must fold into what was read again: %+v", got)
	}
}

func TestACreateThatLosesTheRaceBecomesAnUpdate(t *testing.T) {
	retryDelay = func(int) time.Duration { return 0 }
	kv := newFakeKV()
	kv.beforeWrite = func(attempt int) {
		if attempt == 1 {
			kv.values[bus.CalibrationKey(testBuild, testClass)] = []byte(`{"build":"` + testBuild + `","class":"` + testClass + `","count":1,"generationTokensPerSecond":50,"lastUpdated":1}`)
			kv.revisions[bus.CalibrationKey(testBuild, testClass)] = 1
		}
	}
	st := newStore(kv)
	if err := st.Record(Sample{Build: testBuild, Class: testClass, GenerationTokensPerSecond: 70}); err != nil {
		t.Fatal(err)
	}
	got, _, _ := st.Get(testBuild, testClass)
	if got.Count != 2 || got.GenerationTokensPerSecond != 60 {
		t.Errorf("entry = %+v", got)
	}
}

func TestAWriterThatNeverWinsGivesUp(t *testing.T) {
	retryDelay = func(int) time.Duration { return 0 }
	kv := newFakeKV()
	st := newStore(kv)
	_ = st.Record(Sample{Build: testBuild, Class: testClass, GenerationTokensPerSecond: 60})
	kv.beforeWrite = func(int) { kv.revisions[bus.CalibrationKey(testBuild, testClass)]++ }
	if err := st.Record(Sample{Build: testBuild, Class: testClass, GenerationTokensPerSecond: 80}); err == nil {
		t.Error("a writer that loses every attempt must say so")
	}
}

func TestReadErrorsAreReportedNeverReadAsAnEntry(t *testing.T) {
	kv := newFakeKV()
	st := newStore(kv)
	kv.values[bus.CalibrationKey(testBuild, testClass)] = []byte("not json")
	if _, ok, err := st.Get(testBuild, testClass); ok || err == nil {
		t.Errorf("garbage must be an error: %v %v", ok, err)
	}
	kv.getErr = errors.New("nats down")
	if _, ok, err := st.Get(testBuild, testClass); ok || err == nil {
		t.Errorf("an unreachable bucket must be an error: %v %v", ok, err)
	}
	if err := st.Record(Sample{Build: testBuild, Class: testClass, LoadSeconds: 1}); err == nil {
		t.Error("a write against an unreachable bucket must fail")
	}
	if _, ok, err := st.Get("", testClass); ok || err != nil {
		t.Errorf("no build is no entry: %v %v", ok, err)
	}
}
