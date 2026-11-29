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

import "testing"

func TestAutoTimeScale(t *testing.T) {
	cases := []struct {
		name      string
		reference int64
		speeds    []int64
		want      string
		wantNote  bool
	}{
		{"the reference platform's own speeds give the reference scale", 78, []int64{25, 78, 100}, "1", false},
		{"models at half the reference speed double the scale", 100, []int64{50}, "2", false},
		{"faster models shorten the gates", 100, []int64{200, 400}, "0.333", false},
		{"an even count takes the mean of the middle two", 100, []int64{40, 60, 90, 200}, "1.333", false},
		{"a zero reference uses the default", 0, []int64{78}, "1", false},
		{"speeds that are not measurements are left out", 100, []int64{0, -5, 50}, "2", false},
		{"no speed falls back to 1 with a note", 100, nil, "1", true},
		{"only unmeasured speeds fall back to 1 with a note", 100, []int64{0, 0}, "1", true},
		{"a crawl is held to the largest scale", 100_000, []int64{1}, "1000", true},
		{"a very fast model is held to the smallest scale", 1, []int64{5_000_000}, "0.001", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, note := AutoTimeScale(c.reference, c.speeds)
			if got != c.want {
				t.Errorf("scale = %q, want %q (note %q)", got, c.want, note)
			}
			if (note != "") != c.wantNote {
				t.Errorf("note = %q, want a note: %v", note, c.wantNote)
			}
			if _, err := ParseTimeScale(got); err != nil {
				t.Errorf("the derived scale %q must be a valid scale: %v", got, err)
			}
		})
	}
}

func TestAutoTimeScaleDoesNotChangeItsInput(t *testing.T) {
	speeds := []int64{100, 20, 60}
	AutoTimeScale(78, speeds)
	if speeds[0] != 100 || speeds[1] != 20 || speeds[2] != 60 {
		t.Errorf("speeds were reordered: %v", speeds)
	}
}

func TestIsAutoTimeScale(t *testing.T) {
	for raw, want := range map[string]bool{"auto": true, " Auto ": true, "AUTO": true, "": false, "1": false, "automatic": false} {
		if got := IsAutoTimeScale(raw); got != want {
			t.Errorf("IsAutoTimeScale(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestDefaultTimeScaleReferenceIsTheMedianOfTheRecordedSpeeds(t *testing.T) {
	if got := medianSpeed([]int64{25, 78, 100}); got != DefaultTimeScaleReference {
		t.Errorf("median of the recorded speeds = %v, want %d", got, DefaultTimeScaleReference)
	}
}
