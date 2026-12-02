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
