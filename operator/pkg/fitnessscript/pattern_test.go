package fitnessscript

import (
	"strings"
	"testing"
)

func TestSynthesisPattern_ParseAndEval(t *testing.T) {
	cases := []struct {
		text     string
		kind     AssertionKind
		synth    string
		wantPass bool
	}{
		{`synthesis MATCHES "node-[0-9]+"`, KindSynthesisMatches, "ran on Node-12", true},
		{`synthesis MATCHES "node-[0-9]+"`, KindSynthesisMatches, "ran on a node", false},
		{`synthesis does NOT MATCH "freeze"`, KindSynthesisNotMatches, "no change window", true},
		{`synthesis does NOT MATCH "freeze"`, KindSynthesisNotMatches, "a Freeze is on", false},
		{`synthesis MATCHES "run N times|x"`, KindSynthesisMatches, "x", true},
	}
	for _, c := range cases {
		a := classifyAssertion(c.text)
		if a.Kind != c.kind {
			t.Fatalf("%s: kind = %v, want %v", c.text, a.Kind, c.kind)
		}
		if r := EvaluateAssertion(a, RunState{PostOK: true, Synthesis: c.synth}); r.Passed != c.wantPass {
			t.Errorf("%s on %q: passed=%v (%s)", c.text, c.synth, r.Passed, r.Message)
		}
	}
}

func TestSynthesisPattern_InvalidIsAnError(t *testing.T) {
	for _, text := range []string{`synthesis MATCHES "(["`, `synthesis does NOT MATCH "(["`} {
		a := classifyAssertion(text)
		r := EvaluateAssertion(a, RunState{PostOK: true, Synthesis: "anything"})
		if r.Passed || !strings.Contains(r.Message, "assertion error: invalid RE2 pattern") {
			t.Errorf("%s: want a failing assertion error, got passed=%v %q", text, r.Passed, r.Message)
		}
	}
	a := Assertion{Raw: "x", Kind: KindSynthesisMatches}
	if r := EvaluateAssertion(a, RunState{PostOK: true, Synthesis: "x"}); r.Passed {
		t.Error("empty pattern must not pass")
	}
}

func TestSynthesisPattern_ContainsAndCountUnchanged(t *testing.T) {
	if a := classifyAssertion(`synthesis CONTAINS "matches"`); a.Kind != KindSynthesisContains {
		t.Errorf("a quoted term 'matches' must stay CONTAINS, got %v", a.Kind)
	}
	if a := classifyAssertion(`synthesis matches "a" at least 2 times`); a.Kind != KindSynthesisMatchCount {
		t.Errorf("count form changed: %v", a.Kind)
	}
}
