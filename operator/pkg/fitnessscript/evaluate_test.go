/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package fitnessscript

import (
	"strings"
	"testing"
)

// Event and signal names the tests share.
const (
	sigAgree    = "agree"
	sigBlock    = "block"
	evDone      = "done"
	evFinding   = "finding"
	evConnected = "connected"
	evSignal    = "signal"
	termSolid   = "solid"
)

// Evaluate keeps assertion order and checks each one against the same state.
func TestEvaluateKeepsOrder(t *testing.T) {
	ft := ParseFitnessTest(`DEFINE CONST QUESTION AS "q"
ASSERT(synthesis CONTAINS "cilium")
ASSERT(synthesis does NOT CONTAIN "harbor")
ASSERT(at least 2 specialist contributes with signal=agree)`)
	state := RunState{
		PostOK:    true,
		Events:    []SignalEvent{{Type: evFinding, Signal: sigAgree}, {Type: evDone}},
		Synthesis: "cilium and harbor",
	}
	got := Evaluate(ft.Assertions, state)
	want := []bool{true, false, false}
	if len(got) != len(want) {
		t.Fatalf("got %d results, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Passed != want[i] || got[i].Raw != ft.Assertions[i].Raw {
			t.Errorf("result[%d] = %+v, want passed=%v raw=%q", i, got[i], want[i], ft.Assertions[i].Raw)
		}
	}
}

func TestEvaluateEmpty(t *testing.T) {
	if got := Evaluate(nil, RunState{}); len(got) != 0 {
		t.Errorf("no assertions should give no results, got %v", got)
	}
}

func TestHasDoneAndCountAgrees(t *testing.T) {
	events := make([]SignalEvent, 0, 5)
	events = append(events,
		SignalEvent{Type: evFinding, Signal: sigAgree},
		SignalEvent{Type: evFinding, Signal: "concern"},
		SignalEvent{Type: "phase", Signal: sigAgree},
		SignalEvent{Type: evFinding, Signal: sigAgree},
	)
	if HasDone(events) {
		t.Error("no done event: HasDone must be false")
	}
	if n := CountAgreeSignals(events); n != 2 {
		t.Errorf("CountAgreeSignals = %d, want 2 (finding events only)", n)
	}
	if !HasDone(append(events, SignalEvent{Type: evDone})) {
		t.Error("HasDone must see the done event")
	}
}

// A run with no answer passes no gate: no conversation, no synthesis, or only the failure reply.
func TestNoAnswerPassesNoGate(t *testing.T) {
	ft := ParseFitnessTest(`DEFINE CONST QUESTION AS "q"
ASSERT(HTTP 200 with conversationId)
ASSERT(synthesis is not empty)
ASSERT(discussion completes within 60 seconds)
DEFER synthesis REFLECTS "the reference"`)
	failed := []SignalEvent{
		{Type: evFinding, Agent: "a", Signal: signalFailure, FailureType: "no_model_available"},
		{Type: evFinding, Agent: "b", Signal: signalFailure},
		{Type: evDone},
	}
	reply := "This question could not be answered: no model server can serve this crew right now."
	cases := []struct {
		name  string
		state RunState
		want  string
	}{
		{"no conversation", RunState{}, "no conversation was created"},
		{"no synthesis", RunState{PostOK: true, Events: failed}, "no synthesis came back"},
		{"only the failure reply", RunState{PostOK: true, Events: failed, Synthesis: reply},
			"a synthesis came back, but it only reports the failure (no_model_available)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, r := range Evaluate(ft.Assertions, c.state) {
				if r.Passed {
					t.Errorf("%q passed for a run with no answer", r.Raw)
				}
				if !strings.Contains(r.Message, c.want) && !strings.Contains(r.Message, "POST did not return 200") {
					t.Errorf("%q message %q does not give the cause %q", r.Raw, r.Message, c.want)
				}
			}
		})
	}
}

// A synthesis with real text is an answer, whatever the findings were: the gates judge it.
func TestARealSynthesisIsAnAnswerWhateverTheFindings(t *testing.T) {
	ft := ParseFitnessTest(`DEFINE CONST QUESTION AS "q"
ASSERT(synthesis is not empty)
DEFER synthesis REFLECTS "the reference"`)
	for name, findings := range map[string][]SignalEvent{
		"concern only":             {{Type: evFinding, Signal: "concern"}},
		"block only":               {{Type: evFinding, Signal: sigBlock}},
		"a stood-aside agent":      {{Type: "phase", Signal: "stand_aside", StoodAside: true}},
		"failures and a synthesis": {{Type: evFinding, Signal: signalFailure, FailureType: "model_timeout"}},
	} {
		t.Run(name, func(t *testing.T) {
			events := append(append([]SignalEvent{}, findings...), SignalEvent{Type: evDone})
			for _, r := range Evaluate(ft.Assertions, RunState{PostOK: true, Events: events, Synthesis: "the real answer"}) {
				if !r.Passed {
					t.Errorf("%q failed for a run with a real synthesis: %s", r.Raw, r.Message)
				}
			}
		})
	}
}

// A turn the crew closed as not answered passes no text gate, whatever its words say.
func TestAClosedUnansweredRunPassesNoGate(t *testing.T) {
	ft := ParseFitnessTest(`DEFINE CONST QUESTION AS "q"
ASSERT(HTTP 200 with conversationId)
ASSERT(synthesis is not empty)
ASSERT(synthesis NOT CONTAINS "everything is fine")
DEFER synthesis REFLECTS "the reference"`)
	said := "I could not write an answer to this question, so I have no answer to give."
	for name, events := range map[string][]SignalEvent{
		"on the synthesis event": {{Type: "synthesis", Content: said, Outcome: outcomeNoAnswer}, {Type: evDone}},
		"on the done event":      {{Type: "synthesis", Content: said}, {Type: evDone, Outcome: outcomeNoAnswer}},
	} {
		t.Run(name, func(t *testing.T) {
			state := RunState{PostOK: true, Events: events, Synthesis: said}
			for _, r := range Evaluate(ft.Assertions, state) {
				if r.Raw == "HTTP 200 with conversationId" {
					continue
				}
				if r.Passed || !strings.Contains(r.Message, "closed the turn as not answered") {
					t.Errorf("%q: passed=%v message %q", r.Raw, r.Passed, r.Message)
				}
			}
		})
	}
}

// A turn that closed because no lookup gave data is judged by the gates, as before the outcome existed.
func TestARunWithNoDataIsJudged(t *testing.T) {
	ft := ParseFitnessTest(`DEFINE CONST QUESTION AS "q"
ASSERT(synthesis is not empty)`)
	said := "I could not get the data needed to answer this question."
	events := []SignalEvent{{Type: "synthesis", Content: said, Outcome: outcomeNoAnswer, NoData: true}, {Type: evDone}}
	for _, r := range Evaluate(ft.Assertions, RunState{PostOK: true, Events: events, Synthesis: said}) {
		if !r.Passed {
			t.Errorf("%q: %q", r.Raw, r.Message)
		}
	}
}

// A stream recorded before the outcome existed, or with another outcome, is judged as before.
func TestAnAnswerWithoutTheOutcomeIsJudged(t *testing.T) {
	ft := ParseFitnessTest(`DEFINE CONST QUESTION AS "q"
ASSERT(synthesis is not empty)`)
	for _, outcome := range []string{"", "stopped"} {
		events := []SignalEvent{{Type: "synthesis", Content: "the answer", Outcome: outcome}, {Type: evDone}}
		for _, r := range Evaluate(ft.Assertions, RunState{PostOK: true, Events: events, Synthesis: "the answer"}) {
			if !r.Passed {
				t.Errorf("outcome %q: %q failed: %s", outcome, r.Raw, r.Message)
			}
		}
	}
}
