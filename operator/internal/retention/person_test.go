/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package retention

import (
	"strings"
	"testing"
	"time"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	keyPersonA = "ns.crew.u.aaa.prefs.style"
	keyCrewGPU = "ns.crew.gpu.rig0"
)

func crewWithPerson(p *kubemootv1alpha1.PersonMemoryScope) *kubemootv1alpha1.Crew {
	c := crewWith(defaulted())
	c.Spec.Memory = &kubemootv1alpha1.CrewMemoryConfig{PersonScope: p}
	return c
}

func TestPersonMemoryIsOffUnlessTheInstallerOptsIn(t *testing.T) {
	for name, c := range map[string]*kubemootv1alpha1.Crew{
		"no memory block":     crewWith(defaulted()),
		"no personScope":      crewWithPerson(nil),
		"personScope, off":    crewWithPerson(&kubemootv1alpha1.PersonMemoryScope{Retention: "7d"}),
		"explicitly disabled": crewWithPerson(&kubemootv1alpha1.PersonMemoryScope{Enabled: false}),
	} {
		w, on, err := PersonMemory(c)
		if w != 0 || on || err != nil {
			t.Errorf("%s: PersonMemory() = %v, %v, %v; want off", name, w, on, err)
		}
		if p, _ := Resolve(c); p.PersonMemory != 0 {
			t.Errorf("%s: policy keeps person memory for %v", name, p.PersonMemory)
		}
	}
}

func TestPersonMemoryWindow(t *testing.T) {
	for name, tc := range map[string]struct {
		retention kubemootv1alpha1.RetentionDuration
		want      time.Duration
	}{
		"default is 30 days": {"", 30 * day},
		"days":               {"7d", 7 * day},
		"hours":              {text36h, 36 * time.Hour},
	} {
		c := crewWithPerson(&kubemootv1alpha1.PersonMemoryScope{Enabled: true, Retention: tc.retention})
		w, on, err := PersonMemory(c)
		if w != tc.want || !on || err != nil {
			t.Errorf("%s: PersonMemory() = %v, %v, %v; want %v on", name, w, on, err, tc.want)
		}
		if p, _ := Resolve(c); p.PersonMemory != tc.want {
			t.Errorf("%s: policy window %v, want %v", name, p.PersonMemory, tc.want)
		}
	}
}

func TestAnUnusablePersonWindowKeepsPersonMemoryOff(t *testing.T) {
	for name, retention := range map[string]kubemootv1alpha1.RetentionDuration{
		"never":     "never",
		"too long":  "6y",
		"not valid": "soon",
	} {
		c := crewWithPerson(&kubemootv1alpha1.PersonMemoryScope{Enabled: true, Retention: retention})
		w, on, err := PersonMemory(c)
		if w != 0 || on || err == nil || !strings.Contains(err.Error(), "stays off") {
			t.Errorf("%s: PersonMemory() = %v, %v, %v; want off with a reason", name, w, on, err)
		}
	}
}

func TestCleanPersonMemoryRemovesExpiredPersonFactsOnlyAndKeepsCrewFacts(t *testing.T) {
	s := newFakeStore()
	s.kv[MemoryBucket] = []KVEntry{
		{keyPersonA, ago(31 * day)},                    // person fact past its window
		{"ns.crew.u.aaa.prefs.tone", ago(2 * day)},     // person fact inside it
		{"ns.crew.u.bbb.prefs.style", ago(40 * day)},   // another person's, also expired
		{"ns.crew.u.style", ago(400 * day)},            // a crew fact whose topic is u: not a person's
		{keyCrewGPU, ago(100 * day)},                   // crew fact, past the person window
		{"ns.other.u.aaa.prefs.style", ago(400 * day)}, // another crew's person fact
	}
	got, err := cleaner(s).Run(scope, Policy{Memory: Forever, PersonMemory: 30 * day})
	if err != nil {
		t.Fatal(err)
	}
	if got.Memory != 2 {
		t.Errorf("removed %d, want 2", got.Memory)
	}
	want := "ns.crew.gpu.rig0,ns.crew.u.aaa.prefs.tone,ns.crew.u.style,ns.other.u.aaa.prefs.style"
	if g := strings.Join(s.keys(MemoryBucket), ","); g != want {
		t.Errorf("left %s, want %s", g, want)
	}
}

func TestCleanRemovesEveryPersonFactWhenThePolicyKeepsNone(t *testing.T) {
	s := newFakeStore()
	s.kv[MemoryBucket] = []KVEntry{
		{keyPersonA, ago(time.Hour)},
		{"ns.crew.u.bbb.prefs.style", ago(400 * day)},
		{keyCrewGPU, ago(time.Hour)},
		{"ns.crew.u.style", ago(time.Hour)},
		{"ns.other.u.aaa.prefs.style", ago(time.Hour)},
	}
	got, err := cleaner(s).Run(scope, Policy{Memory: Forever})
	if err != nil || got.Memory != 2 {
		t.Fatalf("removed %d, %v; want the 2 person facts of this crew", got.Memory, err)
	}
	want := "ns.crew.gpu.rig0,ns.crew.u.style,ns.other.u.aaa.prefs.style"
	if g := strings.Join(s.keys(MemoryBucket), ","); g != want {
		t.Errorf("left %s, want %s", g, want)
	}
}

func TestTheCrewsMemoryWindowNeverShortensAPersonsWindow(t *testing.T) {
	s := newFakeStore()
	s.kv[MemoryBucket] = []KVEntry{
		{keyPersonA, ago(100 * day)}, // inside a 1y person window, past a 7d crew window
		{keyCrewGPU, ago(100 * day)},
	}
	got, err := cleaner(s).Run(scope, Policy{Memory: Of(7 * day), PersonMemory: 365 * day})
	if err != nil || got.Memory != 1 {
		t.Fatalf("removed %d, %v; want only the crew fact", got.Memory, err)
	}
	if g := strings.Join(s.keys(MemoryBucket), ","); g != keyPersonA {
		t.Errorf("left %s", g)
	}
}
