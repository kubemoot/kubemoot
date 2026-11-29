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
	"slices"
	"strconv"
	"strings"
)

// TimeScaleAuto is the time scale value that asks the operator to derive the scale from the
// generation speeds it measured: the reference speed over the median speed of the models
// available. It is written where a number is, and resolved once per run to a number.
const TimeScaleAuto = "auto"

// DefaultTimeScaleReference is the generation speed, in tokens per second, that a scale of 1
// stands for. It is the median of the generation speeds calibration recorded on the reference
// platform (one RTX 5090 with 32 GB and one RTX 4090 with 24 GB) for the three models its
// catalog serves: qwen3.8:27b 25, qwen3:32b 78 and qwen3:14b 100 tokens per second, so 78. The
// median is used so that one outlier model does not move the reference.
const DefaultTimeScaleReference = 78

// IsAutoTimeScale reports whether a configured scale asks for the derived one.
func IsAutoTimeScale(raw string) bool {
	return strings.EqualFold(strings.TrimSpace(raw), TimeScaleAuto)
}

// AutoTimeScale is the scale derived from measured generation speeds: the reference speed
// over the median of the speeds, so a cluster whose models generate at half the reference
// speed gets 2. Speeds that are not positive are not measurements and are left out. The result
// is rounded to three decimals and kept within the bounds a scale may have; a clamped result
// says so in the note. With no measured speed (or a reference that is not positive) the scale
// is the default of 1 and the note says why, so a cluster that has not been calibrated
// yet is never judged on a guess. The note is empty when nothing needs saying.
func AutoTimeScale(reference int64, speeds []int64) (scale string, note string) {
	if reference <= 0 {
		reference = DefaultTimeScaleReference
	}
	measured := make([]int64, 0, len(speeds))
	for _, s := range speeds {
		if s > 0 {
			measured = append(measured, s)
		}
	}
	if len(measured) == 0 {
		return DefaultTimeScale, "no model has a measured generation speed yet, so the time scale is 1"
	}
	median := medianSpeed(measured)
	raw := float64(reference) / median
	v := math.Round(raw*1000) / 1000
	switch {
	case v > MaxTimeScale:
		v = MaxTimeScale
		note = fmt.Sprintf("the derived scale %.3g was held to the largest allowed, %g", raw, MaxTimeScale)
	case v < MinTimeScale:
		v = MinTimeScale
		note = fmt.Sprintf("the derived scale %.3g was held to the smallest allowed, %g", raw, MinTimeScale)
	}
	return strconv.FormatFloat(v, 'f', -1, 64), note
}

// medianSpeed is the median of one or more speeds; the mean of the two middle ones for an even count.
func medianSpeed(speeds []int64) float64 {
	sorted := slices.Clone(speeds)
	slices.Sort(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return float64(sorted[mid])
	}
	return float64(sorted[mid-1]+sorted[mid]) / 2
}
