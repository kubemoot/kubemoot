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

// A run with no answer passes no gate: no conversation was created, or every agent failed.
func TestNoAnswerPassesNoGate(t *testing.T) {
	ft := ParseFitnessTest(`DEFINE CONST QUESTION AS "q"
ASSERT(HTTP 200 with conversationId)
ASSERT(synthesis is not empty)
ASSERT(discussion completes within 60 seconds)
DEFER synthesis REFLECTS "the reference"`)
	failed := []SignalEvent{
		{Type: evFinding, Agent: "a", Signal: signalFailure, FailureType: "no_model_available"},
		{Type: evFinding, Agent: "b", Signal: signalFailure},
		{Type: "synthesis", Content: "No agent could answer."},
		{Type: evDone},
	}
	cases := []struct {
		name  string
		state RunState
		want  string
	}{
		{"no conversation", RunState{}, "no conversation was created"},
		{"every agent failed", RunState{PostOK: true, Events: failed, Synthesis: "No agent could answer."},
			"every agent failed (no_model_available)"},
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

// One agent that answered, beside a failed one, is an answer: the gates are evaluated.
func TestAnAnswerBesideAFailureStillPasses(t *testing.T) {
	ft := ParseFitnessTest(`DEFINE CONST QUESTION AS "q"
ASSERT(synthesis is not empty)`)
	events := []SignalEvent{
		{Type: evFinding, Signal: signalFailure, FailureType: "model_timeout"},
		{Type: evFinding, Signal: sigAgree},
		{Type: evDone},
	}
	got := Evaluate(ft.Assertions, RunState{PostOK: true, Events: events, Synthesis: "the answer"})
	if len(got) != 1 || !got[0].Passed {
		t.Errorf("an answered run must pass its gate: %+v", got)
	}
}

func TestEveryAgentFailed(t *testing.T) {
	if _, all := EveryAgentFailed(nil); all {
		t.Error("a run with no findings is a direct answer, not a failure")
	}
	if cause, all := EveryAgentFailed([]SignalEvent{{Type: evFinding, Signal: signalFailure}}); !all || cause != "no cause published" {
		t.Errorf("cause=%q all=%v", cause, all)
	}
}
