/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package v1alpha1

import (
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func i32(v int32) *int32 { return &v }
func i64(v int64) *int64 { return &v }

// With no crews block, a Moot and no Moot at all get the built-in policy: formation off, no template,
// limits 8, 8 and 2, no budget.
func TestEffectiveCrewsOfNothingIsTheBuiltInPolicy(t *testing.T) {
	var nilCrews *MootCrews
	var nilMoot *Moot
	for name, got := range map[string]EffectiveCrewsPolicy{
		"nil crews": nilCrews.EffectiveCrews(),
		"nil moot":  nilMoot.EffectiveCrews(),
		"no crews":  (&Moot{}).EffectiveCrews(),
		"empty":     (&MootCrews{}).EffectiveCrews(),
	} {
		if got.FormationEnabled || got.Templates != nil || got.Metered() {
			t.Errorf("%s: formation, template or budget set: %+v", name, got)
		}
		if got.MaxCrews != 8 || got.MaxAgentsPerCrew != 8 || got.MaxDepth != 2 || got.BudgetWindow != 24*time.Hour ||
			got.Approval != FormationApprovalAsker {
			t.Errorf("%s: built-in values wrong: %+v", name, got)
		}
	}
}

func TestEffectiveCrewsTakesEveryFieldTheMootSets(t *testing.T) {
	sel := &metav1.LabelSelector{MatchLabels: map[string]string{"pool": "yes"}}
	c := &MootCrews{
		Pool: &MootPool{Templates: sel},
		Limits: &MootLimits{MaxCrews: i32(3), MaxAgentsPerCrew: i32(4), MaxDepth: i32(1),
			Budget: &MootBudget{Window: &metav1.Duration{Duration: time.Hour}, Tokens: i64(1000), AcceleratorSeconds: i64(60)}},
		Formation: &MootFormation{Enabled: true, Approval: FormationApprovalAdmin},
	}
	got := c.EffectiveCrews()
	if got.Templates != sel || got.MaxCrews != 3 || got.MaxAgentsPerCrew != 4 || got.MaxDepth != 1 ||
		got.BudgetWindow != time.Hour || got.Tokens != 1000 || got.AcceleratorSeconds != 60 ||
		!got.FormationEnabled || got.Approval != FormationApprovalAdmin || !got.Metered() {
		t.Errorf("policy = %+v", got)
	}
}

// A limit of 0 maxCrews is a real value (no crew may be formed), and an unset window keeps the default
// while a budget sets only one dimension.
func TestEffectiveCrewsKeepsAZeroLimitAndDefaultsTheWindow(t *testing.T) {
	got := (&MootCrews{Limits: &MootLimits{MaxCrews: i32(0), Budget: &MootBudget{Tokens: i64(5)}}}).EffectiveCrews()
	if got.MaxCrews != 0 {
		t.Errorf("maxCrews 0 became %d", got.MaxCrews)
	}
	if got.BudgetWindow != DefaultBudgetWindow || got.Tokens != 5 || got.AcceleratorSeconds != 0 || !got.Metered() {
		t.Errorf("budget = %+v", got)
	}
}

// An empty selector selects every template and an unset one selects none: the policy keeps them apart.
func TestEffectiveCrewsKeepsAnEmptySelectorApartFromNone(t *testing.T) {
	if (&MootCrews{Pool: &MootPool{Templates: &metav1.LabelSelector{}}}).EffectiveCrews().Templates == nil {
		t.Error("an empty selector was read as none")
	}
	if (&MootCrews{Pool: &MootPool{}}).EffectiveCrews().Templates != nil {
		t.Error("an unset selector was read as every template")
	}
}
