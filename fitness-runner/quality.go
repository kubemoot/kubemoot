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
	"fmt"

	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
)

const (
	// fitnessQualityAnnotation is written to the Job with the QualityRecord; the
	// operator copies it to the CrewFitness status.
	fitnessQualityAnnotation = "kubemoot.ai/fitness-quality"
)

// QualityRecord says what a run did for the model quality evidence: the kind of
// work the scenario tests, the builds that did it, and whether a result was recorded for the operator.
// It is in the transcript and on the Job, so the suite status can say a run recorded
// nothing and why.
type QualityRecord struct {
	// Work is the kind of work the scenario declares it tests.
	Work string `json:"work"`
	// Builds are the model builds that did that work in the run.
	Builds []string `json:"builds,omitempty"`
	// Right is whether the work was right: the scenario's content assertions all
	// passed, or for fact-check the fact-checkers caught the planted claim.
	Right bool `json:"right"`
	// Recorded is true when the record names the builds and a suite iteration produced it: the
	// operator writes the evidence from it.
	Recorded bool `json:"recorded"`
	// Note says why nothing was recorded, or what was left out.
	Note string `json:"note,omitempty"`
}

// contentVerdict says whether the scenario's content assertions all passed, and how many
// there are. Only those judge the work: a deferred assertion passes as a placeholder, and
// the request, the stream, the clock and a synthesis existing fail for reasons that are not
// the model's work. Results are in the order of the scenario's assertions.
func contentVerdict(assertions []fitnessscript.Assertion, results []AssertionResult) (right bool, n int) {
	right = true
	for i, a := range assertions {
		if i >= len(results) || !fitnessscript.IsContent(a.Kind) {
			continue
		}
		n++
		right = right && results[i].Passed
	}
	return right && n > 0, n
}

// qualityRecordFor decides what a finished run says about the model builds that did
// the work its scenario tests. It writes nothing itself: the second result is the
// builds to write, empty when nothing is to be written.
func qualityRecordFor(ft fitnessscript.FitnessTest, outcome *RunOutcome) (*QualityRecord, []string) {
	if ft.Tests == "" {
		return nil, nil
	}
	rec := &QualityRecord{Work: ft.Tests}
	if !fitnessscript.ValidWork(ft.Tests) {
		rec.Note = fmt.Sprintf("the scenario tests %q, which is not a kind of work; nothing recorded", ft.Tests)
		return rec, nil
	}
	if note, ok := rightness(rec, ft, outcome); !ok {
		rec.Note = note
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

// rightness sets rec.Right from the rule of rightness of the scenario's kind of work
// and reports ok when the run says something about that work. Fact-checking is judged
// by whether the fact-checkers caught the claim the scenario planted in a worker's
// finding; every other kind of work by the scenario's content assertions. When ok is
// false the note says why nothing is recorded.
func rightness(rec *QualityRecord, ft fitnessscript.FitnessTest, outcome *RunOutcome) (note string, ok bool) {
	if ft.Tests == fitnessscript.WorkFactCheck {
		v := fitnessscript.FactCheck(ft, outcome.Events)
		rec.Right = v.Right()
		if !v.Recordable() {
			return v.Note, false
		}
		return "", true
	}
	right, contentN := contentVerdict(ft.Assertions, outcome.Assertions)
	rec.Right = right
	if contentN == 0 {
		return "the scenario has no content assertion (CONTAINS, MATCHES, a signal assertion), " +
			"so nothing says whether the work was right; nothing recorded", false
	}
	return "", true
}

// recordQualityEvidence says what a finished run did for the model quality evidence. The runner
// writes no bucket: the record travels on the Job's annotation (fitnessQualityAnnotation), and the
// operator, which holds the credential for the cluster-wide quality evidence, takes the builds and the
// verdict from it. Recorded is true when the record names every build the work was done by and a suite
// iteration, whose record the operator takes, produced it.
func recordQualityEvidence(ft fitnessscript.FitnessTest, outcome *RunOutcome, suiteIteration bool) *QualityRecord {
	rec, builds := qualityRecordFor(ft, outcome)
	if rec == nil || len(builds) == 0 {
		return rec
	}
	if !suiteIteration {
		rec.Note = "a standalone run records no quality evidence; only a suite iteration does; nothing recorded"
		return rec
	}
	rec.Recorded = true
	return rec
}
