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

package controller

import "testing"

func TestBinarySize(t *testing.T) {
	cases := map[int64]string{
		0:          "0 B",
		1023:       "1023 B",
		1024:       "1 KiB",
		1010827264: "964 MiB",
		3221225472: "3 GiB",
		1610612736: "1.5 GiB",
		1 << 40:    "1 TiB",
	}
	for n, want := range cases {
		if got := binarySize(n); got != want {
			t.Errorf("binarySize(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestCrewCountAndVerb(t *testing.T) {
	if got := crewCount(1); got != "1 crew" {
		t.Errorf("crewCount(1) = %q", got)
	}
	if got := crewCount(0); got != "0 crews" {
		t.Errorf("crewCount(0) = %q", got)
	}
	if got := crewCount(3); got != "3 crews" {
		t.Errorf("crewCount(3) = %q", got)
	}
	if pluralS(true) != "" || pluralS(false) != "s" {
		t.Error("the verb ending must be empty for crews and s for one crew")
	}
}
