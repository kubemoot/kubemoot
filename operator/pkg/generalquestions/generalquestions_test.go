/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package generalquestions

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
)

const (
	greeting = "general-greeting.adl"
	planets  = "general-planets.adl"
	letters  = "general-sort-letters.adl"
	product  = "general-product.adl"
)

// failedGates runs the scenario's answer gates, with the engine a suite uses, over answer.
func failedGates(t *testing.T, content, answer string) []string {
	t.Helper()
	var failed []string
	gates := 0
	for _, a := range fitnessscript.ParseFitnessTest(content).Assertions {
		if a.Kind != fitnessscript.KindSynthesisMatches && a.Kind != fitnessscript.KindSynthesisNotMatches {
			continue
		}
		gates++
		if !fitnessscript.EvaluateAssertion(a, fitnessscript.RunState{Synthesis: answer}).Passed {
			failed = append(failed, a.Raw)
		}
	}
	if gates == 0 {
		t.Fatal("the scenario has no answer gate")
	}
	return failed
}

func TestAnswerGates(t *testing.T) {
	samples := []struct {
		scenario string
		right    bool
		answer   string
	}{
		{greeting, true, "Hello! What would you like to look at?"},
		{greeting, true, "**Good morning.** How can I help?"},
		{greeting, false, "The person greeted the crew with a single word; the appropriate response is to greet them back."},
		{greeting, false, "[DECISION from shell-coordinator]\nsignal=AGREE\nHello, how can I help?"},
		{greeting, false, "This needs no live cluster data."},
		{greeting, true, "Hello! I can give a brief overview of what I do."},
		{planets, true, "Mercury, Venus, Earth, [Mars](https://example.org), Jupiter, Saturn, Uranus and Neptune."},
		{planets, true, "Mercury, Venus, Earth, Mars, Jupiter, Saturn, Uranus and Neptune."},
		{planets, true, "- Neptune\n- Uranus\n- Saturn\n- Jupiter\n- Mars\n- Earth\n- Venus\n- Mercury"},
		{planets, false, "Mercury, Venus, Earth, Mars, Jupiter, Saturn and Uranus."},
		{planets, false, "The person asked for the planets, which requires no live data."},
		{letters, true, "abfoor"},
		{letters, true, "Sorted: a, b, f, o, o, r."},
		{letters, true, "a b f o o r"},
		{letters, true, "`a`, `b`, `f`, `o`, `o`, `r`"},
		{letters, false, "foobar"},
		{letters, false, "abfor"},
		{letters, false, "The person wants letters sorted: abfoor."},
		{product, true, "17 times 23 is 391."},
		{product, true, "**391**"},
		{product, false, "17 times 23 is 381."},
		{product, false, "17 times 23 is 3910."},
		{product, false, "This is a computation that requires no live data."},
	}
	scenarios := Scenarios()
	for _, s := range samples {
		failed := failedGates(t, scenarios[s.scenario], s.answer)
		if (len(failed) == 0) != s.right {
			t.Errorf("%s: want pass=%v for %q, failed gates: %v", s.scenario, s.right, s.answer, failed)
		}
	}
}

// Every shipped scenario asks one question, in both labelled tiers, with assertions the
// engine knows.
func TestScenarioShape(t *testing.T) {
	scenarios := Scenarios()
	if len(scenarios) != 4 {
		t.Fatalf("want 4 shipped scenarios, got %d", len(scenarios))
	}
	for name, content := range scenarios {
		test := fitnessscript.ParseFitnessTest(content)
		if test.Constants["QUESTION"] == "" {
			t.Errorf("%s: no question", name)
		}
		if got := test.Constants["TIERS"]; got != "smoke standard" {
			t.Errorf("%s: TIERS = %q", name, got)
		}
		if written := strings.Count(content, "ASSERT("); len(test.Assertions) != written {
			t.Errorf("%s: %d of %d assertions parsed", name, len(test.Assertions), written)
		}
	}
}

func TestReadKeepsOnlyScenarios(t *testing.T) {
	got := read(fstest.MapFS{"a.adl": {Data: []byte("x")}, "notes.txt": {Data: []byte("y")}})
	if len(got) != 1 || got["a.adl"] != "x" {
		t.Errorf("unexpected scenarios: %v", got)
	}
}
