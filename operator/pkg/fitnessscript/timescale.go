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
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A scenario declares its time gates as reference limits: MAX_DURATION, and the
// "within N seconds" of an assertion. A time scale multiplies every one of them, so
// the same scenario tests fairly on a slow single accelerator and on a large cluster.
// The scenario file never changes; the scale is set on the suite, the run, or the
// cluster. Internal safety nets (readiness and straggler waits, tool smoke limits,
// write timeouts) are not gates and are not scaled.

const (
	// DefaultTimeScale is the scale that leaves every reference limit as declared.
	DefaultTimeScale = "1"

	// MaxTimeScale is the largest scale accepted; a larger one is a typing mistake.
	MaxTimeScale = 1000.0

	// DefaultMaxDuration is the reference limit of a scenario that declares no
	// MAX_DURATION.
	DefaultMaxDuration = 120 * time.Second

	// ConstMaxDuration is the ADL constant that holds the longest a discussion may run.
	ConstMaxDuration = "MAX_DURATION"
)

// timeScalePattern is a plain decimal: digits, optionally a fraction. It leaves out
// signs, exponents, "inf" and "nan", which strconv would otherwise accept.
var timeScalePattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// ParseTimeScale reads a time scale such as "2.5". An empty string is the default
// scale of 1. Zero, negative, non-numeric and out-of-range values are errors.
func ParseTimeScale(raw string) (float64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 1, nil
	}
	if !timeScalePattern.MatchString(raw) {
		return 0, fmt.Errorf("time scale %q must be a positive decimal such as 2.5", raw)
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsInf(v, 0) || math.IsNaN(v) || v <= 0 {
		return 0, fmt.Errorf("time scale %q must be greater than zero", raw)
	}
	if v > MaxTimeScale {
		return 0, fmt.Errorf("time scale %q must be at most %g", raw, MaxTimeScale)
	}
	return v, nil
}

// CanonicalTimeScale is the one spelling of a scale: "2.50" and "2.5" are the same
// scale and read the same, which keeps the realm digest from telling them apart.
// An empty string is the default scale.
func CanonicalTimeScale(raw string) (string, error) {
	v, err := ParseTimeScale(raw)
	if err != nil {
		return "", err
	}
	return strconv.FormatFloat(v, 'f', -1, 64), nil
}

// ScaleDuration multiplies a reference limit by the scale.
func ScaleDuration(d time.Duration, scale float64) time.Duration {
	return time.Duration(math.Round(float64(d) * scale))
}

// ScaleSeconds multiplies a whole-second limit by the scale, rounding up so a
// scale never shortens a gate below one second.
func ScaleSeconds(secs int, scale float64) int {
	if secs <= 0 {
		return secs
	}
	return int(math.Max(1, math.Ceil(float64(secs)*scale)))
}

// ParseMaxDuration reads a MAX_DURATION constant such as "90 seconds", "2m" or
// "2m30s". ok is false when the value is empty or cannot be read; the caller then
// uses DefaultMaxDuration.
func ParseMaxDuration(raw string) (d time.Duration, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	if d, err := time.ParseDuration(raw); err == nil {
		return d, true
	}
	parts := strings.Fields(strings.ToLower(raw))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			continue
		}
		unit := ""
		if i+1 < len(parts) {
			unit = parts[i+1]
		}
		return time.Duration(n) * unitDuration(unit), true
	}
	return 0, false
}

// unitDuration maps the unit word after a number to its length; a missing or
// unknown unit is seconds.
func unitDuration(unit string) time.Duration {
	switch {
	case strings.HasPrefix(unit, "minute"):
		return time.Minute
	case strings.HasPrefix(unit, "hour"):
		return time.Hour
	}
	return time.Second
}

// ReferenceMaxDuration is the scenario's declared MAX_DURATION, or the default.
func (ft FitnessTest) ReferenceMaxDuration() time.Duration {
	if d, ok := ParseMaxDuration(ft.Constants[ConstMaxDuration]); ok {
		return d
	}
	return DefaultMaxDuration
}

// TimeLimits are the gates of a scenario after a scale is applied.
type TimeLimits struct {
	// MaxDuration is the scaled MAX_DURATION.
	MaxDuration time.Duration
	// Within lists the scaled seconds of each "within N seconds" assertion, in
	// the order the scenario declares them.
	Within []int
}

// Limits applies the scale to every time gate of the scenario.
func (ft FitnessTest) Limits(scale float64) TimeLimits {
	out := TimeLimits{MaxDuration: ScaleDuration(ft.ReferenceMaxDuration(), scale)}
	for _, a := range ft.Assertions {
		if a.Kind == KindSseEmitsWithin {
			out.Within = append(out.Within, ScaleSeconds(a.WithinSeconds, scale))
		}
	}
	return out
}

// Scaled returns a copy of the scenario whose "within N seconds" gates are
// multiplied by the scale. MAX_DURATION is left as declared in Constants; read the
// scaled value from Limits. The receiver is not changed.
func (ft FitnessTest) Scaled(scale float64) FitnessTest {
	out := ft
	out.Assertions = make([]Assertion, len(ft.Assertions))
	copy(out.Assertions, ft.Assertions)
	for i := range out.Assertions {
		if out.Assertions[i].Kind == KindSseEmitsWithin {
			out.Assertions[i].WithinSeconds = ScaleSeconds(out.Assertions[i].WithinSeconds, scale)
		}
	}
	return out
}
