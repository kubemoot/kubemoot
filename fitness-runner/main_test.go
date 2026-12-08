/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"
)

func TestParseMaxDuration(t *testing.T) {
	cases := []struct {
		input    string
		expected time.Duration
	}{
		{"90 seconds", 90 * time.Second},
		{"2 minutes", 2 * time.Minute},
		{"120 seconds", 120 * time.Second},
		{"120s", 120 * time.Second},
		{"2m30s", 2*time.Minute + 30*time.Second},
		{"", defaultMaxDuration},
		{"garbage", defaultMaxDuration},
	}

	for _, c := range cases {
		got := parseMaxDuration(c.input)
		if got != c.expected {
			t.Errorf("parseMaxDuration(%q) = %v, want %v", c.input, got, c.expected)
		}
	}
}

func TestReadinessTimeout(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        time.Duration
	}{
		{"unset", "", defaultReadinessTimeout},
		{"positive seconds", "45", 45 * time.Second},
		{"zero", "0", defaultReadinessTimeout},
		{"negative", "-5", defaultReadinessTimeout},
		{"not a number", "2m", defaultReadinessTimeout},
	} {
		got := readinessTimeout(func(string) string { return tc.value })
		if got != tc.want {
			t.Errorf("%s: readinessTimeout(%q) = %s, want %s", tc.name, tc.value, got, tc.want)
		}
	}
}

func TestVerdict(t *testing.T) {
	if got := verdict(nil); !strings.Contains(got, "PASSED") {
		t.Errorf("no assertions: got %q, want PASSED", got)
	}
	if got := verdict([]AssertionResult{{Passed: true}, {Passed: true}}); !strings.Contains(got, "PASSED") {
		t.Errorf("all passed: got %q, want PASSED", got)
	}
	if got := verdict([]AssertionResult{{Passed: true}, {Passed: false}}); !strings.Contains(got, "FAILED") {
		t.Errorf("one failed: got %q, want FAILED", got)
	}
}

func TestLoadFitnessTest(t *testing.T) {
	if _, err := loadFitnessTest(filepath.Join(t.TempDir(), "missing.adl")); err == nil {
		t.Error("a missing test file must be an error")
	}
	path := filepath.Join(t.TempDir(), "t.adl")
	if err := os.WriteFile(path, []byte("DESCRIPTION \"d\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadFitnessTest(path); err != nil {
		t.Errorf("an existing test file must load, got %v", err)
	}
}

func TestTimeScaleFromEnv(t *testing.T) {
	env := func(v string) func(string) string { return func(string) string { return v } }
	if got, err := timeScale(env("")); err != nil || got != 1 {
		t.Errorf("unset = %v, %v; want 1", got, err)
	}
	if got, err := timeScale(env("2.5")); err != nil || got != 2.5 {
		t.Errorf("2.5 = %v, %v", got, err)
	}
	for _, bad := range []string{"0", "-1", "x", "1e2"} {
		if _, err := timeScale(env(bad)); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
}

// The runner multiplies MAX_DURATION and each "within N seconds" by the scale and
// leaves its own safety timeouts alone.
func TestScaledGatesAndUnscaledSafetyNets(t *testing.T) {
	ft := fitnessscript.ParseFitnessTest(`DESCRIPTION x
DEFINE CONST MAX_DURATION AS 90 seconds
DEFINE CONST QUESTION AS "q"
ASSERT(SSE stream emits "thread_found" event within 30 seconds)
`)
	for _, c := range []struct {
		scale  float64
		max    time.Duration
		within int
	}{{1, 90 * time.Second, 30}, {2, 180 * time.Second, 60}, {0.5, 45 * time.Second, 15}} {
		scaled := ft.Scaled(c.scale)
		max := fitnessscript.ScaleDuration(parseMaxDuration(scaled.Constants[constMaxDuration]), c.scale)
		if max != c.max || scaled.Assertions[0].WithinSeconds != c.within {
			t.Errorf("scale %v: max=%v within=%d; want %v and %d", c.scale, max, scaled.Assertions[0].WithinSeconds, c.max, c.within)
		}
	}
	if defaultReadinessTimeout != 120*time.Second || defaultWait.deadline != 30*time.Second {
		t.Error("readiness and straggler waits are safety nets and must not scale")
	}
	if got := fitnessscript.ScaleDuration(defaultMaxDuration, 2); got != 240*time.Second {
		t.Errorf("the default MAX_DURATION is a reference limit and scales: %v", got)
	}
}

func TestCrewOfReadsTheCrewFromTheEnvironmentOrTheInboxPrefix(t *testing.T) {
	get := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	cases := map[string]struct {
		env  map[string]string
		want string
	}{
		"explicit":      {map[string]string{"KUBEMOOT_CREW": crewAlpha}, crewAlpha},
		"inbox prefix":  {map[string]string{natsconn.EnvInboxPrefix: "_INBOX.alpha._fitness"}, crewAlpha},
		"explicit wins": {map[string]string{"KUBEMOOT_CREW": "bravo", natsconn.EnvInboxPrefix: "_INBOX.alpha._fitness"}, "bravo"},
		"nothing":       {nil, ""},
		"foreign":       {map[string]string{natsconn.EnvInboxPrefix: "other.alpha.x"}, ""},
		"short":         {map[string]string{natsconn.EnvInboxPrefix: "_INBOX.alpha"}, ""},
	}
	for name, c := range cases {
		if got := crewOf(get(c.env)); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestCaptureEvidenceWithoutACrewChecksNothing(t *testing.T) {
	if ev := captureEvidence("nats://127.0.0.1:1", "ns", "", &RunOutcome{ThreadID: "t"}); ev.Captured {
		t.Errorf("no crew, no workspace to read: %+v", ev)
	}
}

func TestExpandSandboxNamesThePlaceholderOfTheTrial(t *testing.T) {
	content := `DEFINE CONST QUESTION AS "Which workload in ${SANDBOX} is failing?"`
	if got := expandSandbox(content, "fx-trial-1"); !strings.Contains(got, "in fx-trial-1 is failing") {
		t.Errorf("the placeholder was not replaced: %s", got)
	}
	if got := expandSandbox(content, ""); got != content {
		t.Errorf("a trial with no sandbox must leave the text as it is: %s", got)
	}
}

func TestLoadFitnessTestExpandsTheSandboxInQuestionAndReference(t *testing.T) {
	t.Setenv(envSandbox, "fx-a-1")
	path := filepath.Join(t.TempDir(), "s.adl")
	scenario := "DESCRIPTION d\nDEFINE CONST QUESTION AS \"What fails in ${SANDBOX}?\"\n" +
		"SETUP\n  STEP a\n    WAIT Pod/x FOR Ready=True\n" +
		"ASSERT(DEFER synthesis REFLECTS \"names ${SANDBOX}/web\")\n"
	if err := os.WriteFile(path, []byte(scenario), 0o600); err != nil {
		t.Fatal(err)
	}
	ft, err := loadFitnessTest(path)
	if err != nil {
		t.Fatal(err)
	}
	if ft.Constants["QUESTION"] != "What fails in fx-a-1?" {
		t.Errorf("question = %q", ft.Constants["QUESTION"])
	}
	if len(ft.Assertions) != 1 || !strings.Contains(ft.Assertions[0].Reference, "fx-a-1/web") {
		t.Errorf("the judge reference does not name the sandbox: %+v", ft.Assertions)
	}
}
