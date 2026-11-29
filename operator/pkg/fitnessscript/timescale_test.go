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

package fitnessscript

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"
)

const scaleTwoPointFive = "2.5"

const scaledScenario = `DESCRIPTION scaled
DEFINE CONST MAX_DURATION AS 600 seconds
DEFINE CONST QUESTION AS "q"
ASSERT(SSE stream emits "thread_found" event within 30 seconds)
ASSERT(SSE stream emits "done" event within 10 seconds)
ASSERT(synthesis is non-empty)
`

func TestParseTimeScale(t *testing.T) {
	valid := map[string]float64{"": 1, "1": 1, scaleTwoPointFive: 2.5, "0.5": 0.5, "010": 10, " 3 ": 3, "1000": 1000, "0.001": 0.001, "0.0010": 0.001}
	for in, want := range valid {
		got, err := ParseTimeScale(in)
		if err != nil || got != want {
			t.Errorf("ParseTimeScale(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"0", "0.0", "-1", "abc", "1e3", "inf", "NaN", "+2", "1.", ".5", "1001", "2 3", "0x10", "0.0009", "0.0001", "0.000"} {
		if v, err := ParseTimeScale(in); err == nil {
			t.Errorf("ParseTimeScale(%q) = %v, want an error", in, v)
		}
	}
}

func TestCanonicalTimeScaleHasOneSpelling(t *testing.T) {
	for _, in := range []string{scaleTwoPointFive, "2.50", "02.5"} {
		if got, err := CanonicalTimeScale(in); err != nil || got != scaleTwoPointFive {
			t.Errorf("CanonicalTimeScale(%q) = %q, %v; want 2.5", in, got, err)
		}
	}
	if got, _ := CanonicalTimeScale(""); got != DefaultTimeScale {
		t.Errorf("empty is the default scale, got %q", got)
	}
	if got, _ := CanonicalTimeScale("1.0"); got != "1" {
		t.Errorf("1.0 reads as 1, got %q", got)
	}
	if _, err := CanonicalTimeScale("0"); err == nil {
		t.Error("zero must be rejected")
	}
}

func TestScaleOfOneChangesNothing(t *testing.T) {
	ft := ParseFitnessTest(scaledScenario)
	limits := ft.Limits(1)
	if limits.MaxDuration != 600*time.Second {
		t.Errorf("MaxDuration = %v, want 600s", limits.MaxDuration)
	}
	if len(limits.Within) != 2 || limits.Within[0] != 30 || limits.Within[1] != 10 {
		t.Errorf("Within = %v, want [30 10]", limits.Within)
	}
	scaled := ft.Scaled(1)
	for i := range ft.Assertions {
		if scaled.Assertions[i].WithinSeconds != ft.Assertions[i].WithinSeconds {
			t.Errorf("assertion %d changed at scale 1: %+v", i, scaled.Assertions[i])
		}
	}
}

func TestScaleMultipliesEachKindOfGate(t *testing.T) {
	ft := ParseFitnessTest(scaledScenario)
	limits := ft.Limits(2.5)
	if limits.MaxDuration != 1500*time.Second {
		t.Errorf("MaxDuration = %v, want 1500s", limits.MaxDuration)
	}
	if len(limits.Within) != 2 || limits.Within[0] != 75 || limits.Within[1] != 25 {
		t.Errorf("Within = %v, want [75 25]", limits.Within)
	}
	var got []int
	for _, a := range ft.Scaled(2.5).Assertions {
		if a.Kind == KindSseEmitsWithin {
			got = append(got, a.WithinSeconds)
		}
	}
	if len(got) != 2 || got[0] != 75 || got[1] != 25 {
		t.Errorf("scaled within gates = %v, want [75 25]", got)
	}
}

func TestScaledLeavesTheScenarioItsReferenceLimits(t *testing.T) {
	ft := ParseFitnessTest(scaledScenario)
	ft.Scaled(2.5)
	if ft.Assertions[0].WithinSeconds != 30 || ft.Constants[ConstMaxDuration] != "600 seconds" {
		t.Errorf("Scaled must not change the receiver: %+v %v", ft.Assertions[0], ft.Constants)
	}
	if ft.ReferenceMaxDuration() != 600*time.Second {
		t.Errorf("reference limit changed: %v", ft.ReferenceMaxDuration())
	}
}

func TestScaleBelowOneShortensGatesButNeverToZero(t *testing.T) {
	if got := ScaleSeconds(30, 0.5); got != 15 {
		t.Errorf("ScaleSeconds(30, 0.5) = %d, want 15", got)
	}
	if got := ScaleSeconds(1, 0.001); got != 1 {
		t.Errorf("a gate never scales below one second, got %d", got)
	}
	if got := ScaleSeconds(0, 5); got != 0 {
		t.Errorf("an unset gate stays unset, got %d", got)
	}
	if got := ScaleDuration(10*time.Second, 0.25); got != 2500*time.Millisecond {
		t.Errorf("ScaleDuration = %v", got)
	}
}

func TestMaxDurationDefaultsWhenAbsent(t *testing.T) {
	ft := ParseFitnessTest("DESCRIPTION x\nDEFINE CONST QUESTION AS \"q\"\nASSERT(synthesis is non-empty)\n")
	if ft.ReferenceMaxDuration() != DefaultMaxDuration {
		t.Errorf("reference = %v, want default %v", ft.ReferenceMaxDuration(), DefaultMaxDuration)
	}
	if got := ft.Limits(3).MaxDuration; got != 3*DefaultMaxDuration {
		t.Errorf("the default is a reference limit and scales: %v", got)
	}
}

func TestParseMaxDuration(t *testing.T) {
	cases := map[string]time.Duration{
		"90 seconds": 90 * time.Second, "2m": 2 * time.Minute, "2m30s": 150 * time.Second,
		"5 minutes": 5 * time.Minute, "1 hour": time.Hour, "45": 45 * time.Second,
	}
	for in, want := range cases {
		if got, ok := ParseMaxDuration(in); !ok || got != want {
			t.Errorf("ParseMaxDuration(%q) = %v, %v; want %v", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "soon", "   "} {
		if _, ok := ParseMaxDuration(in); ok {
			t.Errorf("ParseMaxDuration(%q) should not be readable", in)
		}
	}
}

func TestScaleDurationSaturatesInsteadOfOverflowing(t *testing.T) {
	huge := time.Duration(math.MaxInt64 / 2)
	if got := ScaleDuration(huge, 1000); got != time.Duration(math.MaxInt64) {
		t.Errorf("a huge limit at scale 1000 must saturate, got %v", got)
	}
	if got := ScaleDuration(time.Duration(math.MaxInt64), 1); got != time.Duration(math.MaxInt64) {
		t.Errorf("the longest duration at scale 1 stays put, got %v", got)
	}
	if got := ScaleDuration(10*time.Second, MinTimeScale); got != 10*time.Millisecond {
		t.Errorf("the tiniest scale = %v, want 10ms", got)
	}
	if got := AddDurations(time.Duration(math.MaxInt64), time.Hour); got != time.Duration(math.MaxInt64) {
		t.Errorf("a sum saturates, got %v", got)
	}
	if got := AddDurations(time.Minute, time.Second); got != 61*time.Second {
		t.Errorf("AddDurations = %v", got)
	}
}

func TestHugeMaxDurationSaturatesAndNegativeIsUnreadable(t *testing.T) {
	if got, ok := ParseMaxDuration("9999999999999 hours"); !ok || got != time.Duration(math.MaxInt64) {
		t.Errorf("a huge MAX_DURATION saturates: %v, %v", got, ok)
	}
	for _, in := range []string{"-5 seconds", "-3m", "-1"} {
		if _, ok := ParseMaxDuration(in); ok {
			t.Errorf("ParseMaxDuration(%q) must be unreadable", in)
		}
	}
}

// TestShellTimeScaleBoundsMatch keeps the test scripts' resolver (k8s/tests/lib-timescale.sh)
// on the same bounds and pattern as ParseTimeScale: the two read one KubemootConfig value.
func TestShellTimeScaleBoundsMatch(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "k8s", "tests", "lib-timescale.sh"))
	if err != nil {
		t.Fatalf("read the shell resolver: %v", err)
	}
	src := string(raw)
	shellValue := func(name string) string {
		m := regexp.MustCompile(`(?m)^` + name + `="([^"]*)"$`).FindStringSubmatch(src)
		if m == nil {
			t.Fatalf("lib-timescale.sh does not set %s", name)
		}
		return m[1]
	}
	for name, want := range map[string]float64{"TIME_SCALE_MIN": MinTimeScale, "TIME_SCALE_MAX": MaxTimeScale} {
		got, err := strconv.ParseFloat(shellValue(name), 64)
		if err != nil || got != want {
			t.Errorf("%s = %q, want %g", name, shellValue(name), want)
		}
	}
	m := regexp.MustCompile(`\[\[ "\$1" =~ (\S+) \]\]`).FindStringSubmatch(src)
	if m == nil {
		t.Fatal("lib-timescale.sh has no pattern check on $1")
	}
	if m[1] != timeScalePattern.String() {
		t.Errorf("shell pattern %s, Go pattern %s", m[1], timeScalePattern.String())
	}
}
