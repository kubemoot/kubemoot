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

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"
)

const (
	// fitnessQualityAnnotation is written to the Job with the QualityRecord; the
	// operator copies it to the CrewFitness status.
	fitnessQualityAnnotation = "kubemoot.ai/fitness-quality"

	// recentResults is how many of the latest results an entry keeps.
	recentResults = 20

	// writeAttempts bounds the compare-and-set retries of one entry.
	writeAttempts = 5
)

// QualityRecord says what a run did for the model quality evidence: the kind of
// work the scenario tests, the builds that did it, and whether a result was written.
// It is in the transcript and on the Job, so the suite status can say a run wrote
// nothing and why.
type QualityRecord struct {
	// Work is the kind of work the scenario declares it tests.
	Work string `json:"work"`
	// Builds are the model builds that did that work in the run.
	Builds []string `json:"builds,omitempty"`
	// Right is whether the scenario's assertions all passed.
	Right bool `json:"right"`
	// Recorded is true when a result was written for every build.
	Recorded bool `json:"recorded"`
	// Note says why nothing was written, or what was left out.
	Note string `json:"note,omitempty"`
}

// qualityKV is the slice of a NATS KV bucket the writer uses.
type qualityKV interface {
	Get(key string) (nats.KeyValueEntry, error)
	Create(key string, value []byte) (uint64, error)
	Update(key string, value []byte, last uint64) (uint64, error)
}

// allPassed is true when every assertion of the run passed: the scenario's own rule
// of rightness for the work it tests.
func allPassed(results []AssertionResult) bool {
	for _, r := range results {
		if !r.Passed {
			return false
		}
	}
	return len(results) > 0
}

// qualityRecordFor decides what a finished run says about the model builds that did
// the work its scenario tests. It writes nothing itself: the second result is the
// builds to write, empty when nothing is to be written.
func qualityRecordFor(ft fitnessscript.FitnessTest, outcome *RunOutcome) (*QualityRecord, []string) {
	if ft.Tests == "" {
		return nil, nil
	}
	rec := &QualityRecord{Work: ft.Tests, Right: allPassed(outcome.Assertions)}
	if !fitnessscript.ValidWork(ft.Tests) {
		rec.Note = fmt.Sprintf("the scenario tests %q, which is not a kind of work; nothing recorded", ft.Tests)
		return rec, nil
	}
	builds, unknown := fitnessscript.WorkBuilds(outcome.Events, ft.Tests)
	rec.Builds = builds
	if len(builds) == 0 {
		rec.Note = fmt.Sprintf("no model build is known for the work %s (%d call(s) with an unknown build); nothing recorded",
			ft.Tests, unknown)
		return rec, nil
	}
	if unknown > 0 {
		rec.Note = fmt.Sprintf("%d call(s) of the work %s had an unknown build and are not counted", unknown, ft.Tests)
	}
	return rec, builds
}

// applyResult returns the entry with one more result: counted, right counted when
// right, and the result appended to the bounded recent list.
func applyResult(
	prev *bus.ModelQuality, build string, work bus.Work, right bool, at time.Time, source string,
) bus.ModelQuality {
	next := bus.ModelQuality{Build: build, Work: work}
	if prev != nil {
		next = *prev
		next.Build, next.Work = build, work
		next.Recent = append([]bus.ModelQualityRecentElem(nil), prev.Recent...)
	}
	next.Count++
	if right {
		next.Right++
	}
	next.LastUpdated = at.UnixMilli()
	next.Recent = append(next.Recent, bus.ModelQualityRecentElem{At: at.UnixMilli(), Right: right, Source: source})
	if over := len(next.Recent) - recentResults; over > 0 {
		next.Recent = next.Recent[over:]
	}
	return next
}

// writeResult adds one result to the entry of the build and work, retrying the
// compare-and-set when another run wrote at the same moment.
func writeResult(kv qualityKV, build string, work bus.Work, right bool, at time.Time, source string) error {
	key := bus.QualityKey(build, work)
	for attempt := 0; attempt < writeAttempts; attempt++ {
		var prev *bus.ModelQuality
		var revision uint64
		entry, err := kv.Get(key)
		switch {
		case err == nil:
			prev = &bus.ModelQuality{}
			if uerr := json.Unmarshal(entry.Value(), prev); uerr != nil {
				return fmt.Errorf("read %s: %w", key, uerr)
			}
			revision = entry.Revision()
		case !errors.Is(err, nats.ErrKeyNotFound):
			return fmt.Errorf("get %s: %w", key, err)
		}
		value, err := json.Marshal(applyResult(prev, build, work, right, at, source))
		if err != nil {
			return err
		}
		if prev == nil {
			_, err = kv.Create(key, value)
		} else {
			_, err = kv.Update(key, value, revision)
		}
		if err == nil {
			return nil
		}
		if !errors.Is(err, nats.ErrKeyExists) && !isWrongSequence(err) {
			return fmt.Errorf("write %s: %w", key, err)
		}
	}
	return fmt.Errorf("write %s: another writer kept changing it", key)
}

// isWrongSequence is true for the error of a compare-and-set that lost the race.
func isWrongSequence(err error) bool {
	return err != nil && strings.Contains(err.Error(), "wrong last sequence")
}

// openQualityBucket connects and opens the quality bucket, which the install's
// bootstrap job creates; a missing bucket is reported, never created here.
func openQualityBucket(natsURL string) (qualityKV, func(), error) {
	nc, err := natsconn.ForURL(natsURL).Connect(nats.Name("fitness-runner-quality"))
	if err != nil {
		return nil, nil, fmt.Errorf("connect NATS: %w", err)
	}
	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		return nil, nil, fmt.Errorf("jetstream: %w", err)
	}
	kv, err := js.KeyValue(bus.QualityBucket)
	if err != nil {
		nc.Close()
		return nil, nil, fmt.Errorf("open %s: %w", bus.QualityBucket, err)
	}
	return kv, nc.Close, nil
}

// recordQualityEvidence writes one result per build that did the scenario's work.
// It is best-effort: a failure is named in the record and never fails the run.
func recordQualityEvidence(ft fitnessscript.FitnessTest, outcome *RunOutcome, testFile, natsURL string) *QualityRecord {
	rec, builds := qualityRecordFor(ft, outcome)
	if rec == nil || len(builds) == 0 {
		return rec
	}
	if natsURL == "" {
		rec.Note = "no NATS address; nothing recorded"
		return rec
	}
	kv, closeFn, err := openQualityBucket(natsURL)
	if err != nil {
		rec.Note = "nothing recorded: " + err.Error()
		fmt.Fprintf(os.Stderr, "[fitness-runner] WARNING: quality evidence: %v\n", err)
		return rec
	}
	defer closeFn()
	rec.Recorded = writeBuilds(kv, rec, builds, filepath.Base(testFile))
	return rec
}

// writeBuilds writes the result for each build and says whether all were written.
func writeBuilds(kv qualityKV, rec *QualityRecord, builds []string, source string) bool {
	all := true
	for _, build := range builds {
		if err := writeResult(kv, build, bus.Work(rec.Work), rec.Right, time.Now(), source); err != nil {
			all = false
			rec.Note = strings.TrimSpace(rec.Note + " " + err.Error())
			fmt.Fprintf(os.Stderr, "[fitness-runner] WARNING: quality evidence: %v\n", err)
		}
	}
	return all
}
