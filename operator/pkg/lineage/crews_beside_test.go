/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package lineage

import (
	"slices"
	"testing"
)

func TestCrewsBesideNamesTheOtherCrewsOfTheCallsSortedOnce(t *testing.T) {
	records := []Record{
		{CallerCrew: "a", CalleeCrew: "c"},
		{CallerCrew: "a", CalleeCrew: "b"},
		{CallerCrew: "b", CalleeCrew: "c"},
		{CallerCrew: "", CalleeCrew: ""},
	}
	if got := CrewsBeside(records, "a"); !slices.Equal(got, []string{"b", "c"}) {
		t.Errorf("beside a: %v", got)
	}
	if got := CrewsBeside(records, "c"); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("beside c: %v", got)
	}
	if got := CrewsBeside(nil, "a"); len(got) != 0 {
		t.Errorf("no calls: %v", got)
	}
}
