/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/go-logr/logr"
)

// claimTranscripts stores one iteration per claim, its answer named after the
// iteration; an empty question or reference is left out of that transcript.
func claimTranscripts(claims ...claimOf) fakeStore {
	objs := map[string][]byte{}
	for i, c := range claims {
		assertions := []any{}
		if c.reference != "" {
			raw := fmt.Sprintf("DEFER synthesis %s %q", testVerdictReflects, c.reference)
			assertions = append(assertions, map[string]any{"raw": raw, "passed": true})
		}
		data, _ := json.Marshal(map[string]any{
			"question":   c.question,
			"assertions": assertions,
			"events":     []any{map[string]any{"type": "synthesis", "content": fmt.Sprintf("answer %d", i+1)}},
		})
		objs[fmt.Sprintf("%ss0-i%d.json", testRunPrefix, i+1)] = data
	}
	return fakeStore{objs: objs}
}

// judgeDocs builds the scenario's work and reads its documents back.
func judgeDocs(t *testing.T, store fakeStore) (judgeWork, []judgeComparisonDoc) {
	t.Helper()
	work, err := buildComparisonDoc(store, testRunPrefix, 0, testVerdictReflects, 0, logr.Discard())
	if err != nil {
		t.Fatalf("buildComparisonDoc error: %v", err)
	}
	docs := make([]judgeComparisonDoc, len(work.Batches))
	for i, b := range work.Batches {
		if err := json.Unmarshal([]byte(b.Doc), &docs[i]); err != nil {
			t.Fatalf("document %d is not valid JSON: %v", i, err)
		}
	}
	return work, docs
}

// describeDocs is each document as question|reference|syntheses|gated/total.
func describeDocs(docs []judgeComparisonDoc) string {
	out := ""
	for _, d := range docs {
		answers := ""
		for _, a := range d.Answers {
			answers += "[" + a.Synthesis + "]"
		}
		out += fmt.Sprintf("%s|%s|%s|%d/%d;", d.Question, d.Reference, answers, d.Gated, d.Total)
	}
	return out
}

func TestEachIterationIsJudgedAgainstItsOwnQuestionAndReference(t *testing.T) {
	cases := []struct {
		name       string
		claims     []claimOf
		want       string
		iterations string
	}{
		{
			name:       "three different claims",
			claims:     []claimOf{{"q1", "r1"}, {"q2", "r2"}, {"q3", "r3"}},
			want:       "q1|r1|[answer 1]|0/1;q2|r2|[answer 2]|0/1;q3|r3|[answer 3]|0/1;",
			iterations: "[1][2][3]",
		},
		{
			name:       "identical claims share one document",
			claims:     []claimOf{{"q", "r"}, {"q", "r"}, {"q", "r"}},
			want:       "q|r|[answer 1][answer 2][answer 3]|0/3;",
			iterations: "[1 2 3]",
		},
		{
			name:       "an empty later question and reference take the first",
			claims:     []claimOf{{"q", "r"}, {"", ""}},
			want:       "q|r|[answer 1][answer 2]|0/2;",
			iterations: "[1 2]",
		},
		{
			name:       "an empty first question takes a later one",
			claims:     []claimOf{{"", ""}, {"q", "r"}},
			want:       "q|r|[answer 1][answer 2]|0/2;",
			iterations: "[1 2]",
		},
		{
			name:       "the same question with another reference is judged apart",
			claims:     []claimOf{{"q", "r1"}, {"q", "r2"}, {"q", "r1"}},
			want:       "q|r1|[answer 1][answer 3]|0/2;q|r2|[answer 2]|0/1;",
			iterations: "[1 3][2]",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			work, docs := judgeDocs(t, claimTranscripts(tc.claims...))
			if got := describeDocs(docs); got != tc.want {
				t.Errorf("documents = %s, want %s", got, tc.want)
			}
			iterations := ""
			for _, b := range work.Batches {
				iterations += fmt.Sprint(b.Iterations)
			}
			if iterations != tc.iterations {
				t.Errorf("iterations = %s, want %s", iterations, tc.iterations)
			}
		})
	}
}

// A gated iteration asked its own question; the one judged answer is still read
// against its own, and the document keeps the scenario's counts.
func TestGatedIterationDoesNotLendItsQuestion(t *testing.T) {
	store := claimTranscripts(claimOf{"q1", "r1"}, claimOf{"q2", "r2"})
	store.objs[testRunPrefix+"s0-i1.json"] = []byte(`{"question":"q1","events":[]}`)
	work, docs := judgeDocs(t, store)
	if got := describeDocs(docs); got != "q2|r2|[answer 2]|1/2;" || fmt.Sprint(work.Gated) != "[1]" {
		t.Errorf("documents = %s gated %v", got, work.Gated)
	}
}
