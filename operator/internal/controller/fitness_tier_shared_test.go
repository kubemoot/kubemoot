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

func labelled() map[string]string {
	return map[string]string{ownKey: ownScenario, "README.md": "about"}
}

func TestEveryTierAddsTheGeneralQuestionsToTheCrewsOwn(t *testing.T) {
	shared := generalquestions.Scenarios()
	crew := map[string]string{ownKey: "DEFINE CONST TIERS AS \"smoke standard\""}
	for _, tier := range []kubemootv1alpha1.FitnessTier{
		kubemootv1alpha1.FitnessTierSmoke, kubemootv1alpha1.FitnessTierStandard, kubemootv1alpha1.FitnessTierFull,
	} {
		own, err := selectTier(tier, crew)
		if err != nil {
			t.Fatal(err)
		}
		all, err := addShared(tier, own, crew, shared)
		if err != nil {
			t.Fatal(err)
		}
		if len(all.scripts) != len(shared)+1 || all.available != len(shared)+1 {
			t.Errorf("tier %s: %d scripts of %d, want the crew's one and the %d shipped",
				tier, len(all.scripts), all.available, len(shared))
		}
	}
}

func TestShippedScenariosNeverStandInForTheCrewsOwn(t *testing.T) {
	for name, data := range map[string]map[string]string{
		"no labels":    {ownKey: "DEFINE CONST QUESTION AS \"q\""},
		"no scenarios": {"README.md": "about"},
	} {
		suite := tierSuite(kubemootv1alpha1.FitnessTierSmoke)
		cm := scenarioConfigMap()
		cm.Data = data
		r := tierReconciler(t, suite, cm)
		r.GeneralQuestions = generalquestions.Scenarios()
		if _, stop, err := r.resolveSuiteTier(context.Background(), suite); !stop || err != nil {
			t.Fatalf("%s: stop=%v err=%v", name, stop, err)
		}
		if got := reload(t, r); got.Status.Phase != kubemootv1alpha1.CrewFitnessSuitePhaseError || len(got.Spec.Scripts) != 0 {
			t.Errorf("%s: phase %s with %d scripts, want Error and none", name, got.Status.Phase, len(got.Spec.Scripts))
		}
	}
}

func TestAddSharedRefusesANameTakenTwice(t *testing.T) {
	crew := labelled()
	crew["general-greeting.md"] = ownScenario
	_, err := addShared(kubemootv1alpha1.FitnessTierSmoke, tierSelection{}, crew,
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
