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

	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func revisedDefinition(revision string) *kubemootv1alpha1.Crew {
	c := poolCrew(poolDefinition, "", false)
	if revision != "" {
		c.Status.Revisions = []kubemootv1alpha1.CrewRevision{{Revision: revision, CrewVersion: "1.0"}}
	}
	return c
}

func baselineSuite(revision string) *kubemootv1alpha1.CrewFitnessSuite {
	s := poolSuite(poolDefinition, kubemootv1alpha1.CrewFitnessSuitePhaseCompleted, 3)
	s.Status.CrewRevision = revision
	return s
}

// A baseline is of the revision the suite measured: a definition that moved on has a stale one.
func TestBaselineIsOfTheCurrentRevision(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	now := revisionKey(revisedDefinition("abc1234"))
	tests := []struct {
		name string
		objs []client.Object
		want baselineState
	}{
		{"a suite of the current revision", []client.Object{baselineSuite(now)}, baselineCurrent},
		{"a suite of an older revision", []client.Object{baselineSuite("old|x|1.0")}, baselineStale},
		{"an older and a current suite", []client.Object{baselineSuite("old|x|1.0"), func() client.Object {
			s := baselineSuite(now)
			s.Name = "second"
			return s
		}()}, baselineCurrent},
		{"no suite", nil, baselineNone},
		{"a running suite of the current revision", []client.Object{func() client.Object {
			s := baselineSuite(now)
			s.Status.Phase = kubemootv1alpha1.CrewFitnessSuitePhaseRunning
			return s
		}()}, baselineNone},
	}
	for _, tt := range tests {
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(tt.objs...).Build()
		got, err := hasFitnessBaseline(context.Background(), c, poolNS, poolDefinition, now)
		if err != nil || got != tt.want {
			t.Errorf("%s: %v %v, want %v", tt.name, got, err, tt.want)
		}
	}
}

// Admission refuses a definition whose baseline is stale, naming it, and admits one measured now.
func TestAdmissionRefusesAStaleBaseline(t *testing.T) {
	def := revisedDefinition("abc1234")
	req := FormationRequest{Definition: poolDefinition, Agents: 2}
	stale := admit(t, poolMoot(nil), req, def, baselineSuite("old|x|1.0"))
	if stale.Allowed || stale.Reason != ReasonBaselineStale {
		t.Errorf("a stale baseline: %+v", stale)
	}
	fresh := admit(t, poolMoot(nil), req, def, baselineSuite(revisionKey(def)))
	if fresh.Reason == ReasonBaselineStale || fresh.Reason == ReasonNoBaseline {
		t.Errorf("a current baseline: %+v", fresh)
	}
}

// A suite stamps the revision of its crew when it starts, and the empty key for a crew with none.
func TestSuiteRecordsTheCrewRevisionItMeasures(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	def := revisedDefinition("abc1234")
	r := &CrewFitnessSuiteReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(def).Build()}
	suite := poolSuite(poolDefinition, kubemootv1alpha1.CrewFitnessSuitePhasePending, 0)
	if got := r.crewRevisionOf(context.Background(), suite); got != revisionKey(def) || got == "" {
		t.Errorf("revision %q, want %q", got, revisionKey(def))
	}
	suite.Spec.CrewRef = "gone"
	if got := r.crewRevisionOf(context.Background(), suite); got != "" {
		t.Errorf("a crew that is gone gave %q", got)
	}
}
