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
	"reflect"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/claims"
)

const nameSourcedFalse = "sourced false"

func crewWithClaims(c *kubemootv1alpha1.CrewClaims) *kubemootv1alpha1.Crew {
	return &kubemootv1alpha1.Crew{
		ObjectMeta: metav1.ObjectMeta{Name: "c", Namespace: "ns"},
		Spec:       kubemootv1alpha1.CrewSpec{Claims: c},
	}
}

func TestClaimsSourcedEnvIsSetOnlyWhenTheCrewTurnsItOn(t *testing.T) {
	for name, c := range map[string]struct {
		crew *kubemootv1alpha1.Crew
		want bool
	}{
		"sourced":         {crewWithClaims(&kubemootv1alpha1.CrewClaims{Sourced: true}), true},
		nameSourcedFalse:  {crewWithClaims(&kubemootv1alpha1.CrewClaims{Sourced: false}), false},
		"empty claims":    {crewWithClaims(&kubemootv1alpha1.CrewClaims{}), false},
		"no claims block": {crewWithClaims(nil), false},
		"no crew":         {nil, false},
	} {
		env := claimsSourcedEnv(c.crew)
		v, ok := envValue(env, claims.EnvSourced)
		if ok != c.want || (ok && v != valueTrue) {
			t.Errorf("%s: %s = %q, %v; want set=%v", name, claims.EnvSourced, v, ok, c.want)
		}
		if !c.want && len(env) != 0 {
			t.Errorf("%s: off must add nothing: %v", name, env)
		}
	}
}

func TestAnAgentsEnvironmentIsUnchangedWhileClaimsAreOff(t *testing.T) {
	scheme := agentReconcileScheme(t)
	agent := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: "a", Namespace: "ns"}}
	pick := &modelPick{ModelID: "m"}
	envOf := func(crew *kubemootv1alpha1.Crew) []string {
		b := fake.NewClientBuilder().WithScheme(scheme)
		if crew != nil {
			b = b.WithObjects(crew)
		}
		r := &AgentReconciler{Client: b.Build(), Scheme: scheme, ConfigCache: NewConfigCache()}
		vars := r.buildEnvVars(context.Background(), agent, pick, pick, 8080)
		out := make([]string, 0, len(vars))
		for _, e := range vars {
			out = append(out, e.Name+"="+e.Value)
		}
		return out
	}
	before := envOf(crewWithClaims(nil))
	for name, crew := range map[string]*kubemootv1alpha1.Crew{
		nameSourcedFalse: crewWithClaims(&kubemootv1alpha1.CrewClaims{Sourced: false}),
		"empty claims":   crewWithClaims(&kubemootv1alpha1.CrewClaims{}),
	} {
		if got := envOf(crew); !reflect.DeepEqual(got, before) {
			t.Errorf("%s: the environment changed while off:\n got %v\nwant %v", name, got, before)
		}
	}
	on := envOf(crewWithClaims(&kubemootv1alpha1.CrewClaims{Sourced: true}))
	if len(on) != len(before)+1 || on[len(on)-1] != claims.EnvSourced+"="+valueTrue {
		t.Errorf("on must add exactly the switch, last: %v", on)
	}
}

func TestASidecarAgentsSidecarCarriesTheClaimsSwitchOfItsCrew(t *testing.T) {
	for name, c := range map[string]struct {
		claims *kubemootv1alpha1.CrewClaims
		want   bool
	}{
		"sourced":        {&kubemootv1alpha1.CrewClaims{Sourced: true}, true},
		nameSourcedFalse: {&kubemootv1alpha1.CrewClaims{}, false},
		"no claims":      {nil, false},
	} {
		r, _ := harnessReconciler(t, []client.Object{crewWithClaims(c.claims)}...)
		agent := sidecarAgent()
		agent.Namespace = "ns"
		d, err := r.buildSidecarDeployment(context.Background(), agent, harnessPick(testModelID, "rig0"), harnessPick("qwen3:4b", "rig1"), "p", "h1")
		if err != nil {
			t.Fatal(err)
		}
		v, ok := envValue(d.Spec.Template.Spec.InitContainers[0].Env, claims.EnvSourced)
		if ok != c.want || (ok && v != valueTrue) {
			t.Errorf("%s: sidecar %s = %q, %v; want set=%v", name, claims.EnvSourced, v, ok, c.want)
		}
		if _, onHarness := envValue(d.Spec.Template.Spec.Containers[0].Env, claims.EnvSourced); onHarness {
			t.Errorf("%s: the harness container holds the switch", name)
		}
	}
}

func TestAgentsAreReconciledWhenTheCrewTurnsClaimsOnOrOff(t *testing.T) {
	p := crewAgentWiringChanged()
	off := crewWithClaims(nil)
	on := crewWithClaims(&kubemootv1alpha1.CrewClaims{Sourced: true})
	if !p.Update(event.UpdateEvent{ObjectOld: off, ObjectNew: on}) {
		t.Error("turning claims on did not fire the agent wiring")
	}
	if !p.Update(event.UpdateEvent{ObjectOld: on, ObjectNew: off}) {
		t.Error("turning claims off did not fire the agent wiring")
	}
	same := on.DeepCopy()
	same.Spec.Description = "another description"
	if p.Update(event.UpdateEvent{ObjectOld: on, ObjectNew: same}) {
		t.Error("an unrelated change fired")
	}
}
