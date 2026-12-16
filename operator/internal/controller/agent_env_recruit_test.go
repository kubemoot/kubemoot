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
	"testing"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func TestRecruitEnvVarsFollowTheArchetypeBlock(t *testing.T) {
	two := int32(2)
	env := recruitEnvVars(&kubemootv1alpha1.ArchetypeRecruit{
		When: kubemootv1alpha1.RecruitWhenGap, Scope: kubemootv1alpha1.ArchetypeRecruitScope("crew"), Signal: "concern", MaxPerDiscussion: &two})
	want := map[string]string{envRecruitWhen: "gap", envRecruitScope: "crew", envRecruitSignal: "concern", envRecruitMaxPerDiscussion: "2"}
	for name, value := range want {
		if got, ok := envValue(env, name); !ok || got != value {
			t.Errorf("%s = %q (set %v), want %q", name, got, ok, value)
		}
	}
}

// An archetype with no recruit block sets nothing: absent means never.
func TestRecruitEnvVarsAbsentBlockSetsNothing(t *testing.T) {
	if env := recruitEnvVars(nil); len(env) != 0 {
		t.Errorf("env %v, want none", env)
	}
	if env := recruitEnvVars(&kubemootv1alpha1.ArchetypeRecruit{}); len(env) != 0 {
		t.Errorf("an empty block set %v", env)
	}
}

// The coordinator of a crew whose archetype recruits gets the variables, and a crew whose archetype is missing
// gets none.
func TestCoordinatorRecruitEnvVarsReadTheCrewsArchetype(t *testing.T) {
	arch := reviewTestArchetype(defaultArchetypeName, nil)
	arch.Spec.Recruit = &kubemootv1alpha1.ArchetypeRecruit{When: kubemootv1alpha1.RecruitWhenGap}
	coordinator := reviewTestCoordinator()
	coordinator.Labels = map[string]string{labelCrew: testCrewName}
	r := reviewTestReconciler(t, arch, coordinator)
	env := r.coordinatorRecruitEnvVars(context.Background(), coordinator)
	if got, _ := envValue(env, envRecruitWhen); got != "gap" {
		t.Errorf("when = %q, want gap", got)
	}
	none := reviewTestReconciler(t, coordinator)
	if env := none.coordinatorRecruitEnvVars(context.Background(), coordinator); len(env) != 0 {
		t.Errorf("no archetype installed set %v", env)
	}
}
