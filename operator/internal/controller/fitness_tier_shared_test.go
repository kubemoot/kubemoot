/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"slices"
	"testing"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/generalquestions"
)

const (
	sharedKey   = "general-greeting.adl"
	ownKey      = "own.adl"
	ownScenario = "DEFINE CONST TIERS AS \"smoke\"\nDEFINE CONST QUESTION AS \"q\""
)

func TestEveryTierHoldsTheGeneralQuestions(t *testing.T) {
	shared := generalquestions.Scenarios()
	data, err := withShared(map[string]string{}, shared)
	if err != nil {
		t.Fatal(err)
	}
	for _, tier := range []kubemootv1alpha1.FitnessTier{
		kubemootv1alpha1.FitnessTierSmoke, kubemootv1alpha1.FitnessTierStandard, kubemootv1alpha1.FitnessTierFull,
	} {
		sel, err := selectTier(tier, data)
		if err != nil {
			t.Fatal(err)
		}
		if len(sel.scripts) != len(shared) {
			t.Errorf("tier %s: %d scripts, want the %d shipped ones", tier, len(sel.scripts), len(shared))
		}
	}
}

func TestWithSharedKeepsTheCrewsOwn(t *testing.T) {
	crew := map[string]string{ownKey: ownScenario, "README.md": "about"}
	data, err := withShared(crew, map[string]string{sharedKey: ownScenario})
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 3 || data[ownKey] != ownScenario {
		t.Errorf("unexpected scenarios: %v", data)
	}
	if len(crew) != 2 {
		t.Errorf("the crew's map was changed: %v", crew)
	}
}

func TestWithSharedRefusesANameTakenTwice(t *testing.T) {
	_, err := withShared(map[string]string{"general-greeting.md": ownScenario},
		map[string]string{sharedKey: ownScenario})
	if err == nil {
		t.Fatal("want an error for a crew scenario with a shipped name")
	}
}

func TestStartSuiteAddsTheShippedScenariosToTheCrewsOwn(t *testing.T) {
	suite := tierSuite(kubemootv1alpha1.FitnessTierSmoke)
	r := tierReconciler(t, suite, scenarioConfigMap())
	r.GeneralQuestions = generalquestions.Scenarios()

	if _, stop, err := r.resolveSuiteTier(context.Background(), suite); stop || err != nil {
		t.Fatalf("stop=%v err=%v", stop, err)
	}
	got := refsOf(reload(t, r).Spec.Scripts)
	for key := range r.GeneralQuestions {
		ref, _ := scenarioTestRef(key)
		if !slices.Contains(got, ref) {
			t.Errorf("the suite lacks %s: %v", ref, got)
		}
	}
	if len(got) <= len(r.GeneralQuestions) {
		t.Errorf("the crew's own scenarios are missing: %v", got)
	}
}
