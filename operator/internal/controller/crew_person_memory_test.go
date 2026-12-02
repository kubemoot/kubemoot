/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	personMemory   = "PersonMemory"
	personCrewName = "person-crew"
	window30d      = "30d"
)

func crewForPerson(scope *kubemootv1alpha1.PersonMemoryScope) *kubemootv1alpha1.Crew {
	c := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: personCrewName}}
	c.Spec.Memory = &kubemootv1alpha1.CrewMemoryConfig{PersonScope: scope}
	return c
}

func TestThePersonMemoryConditionFollowsTheOptIn(t *testing.T) {
	r := &CrewReconciler{}
	for name, tc := range map[string]struct {
		scope  *kubemootv1alpha1.PersonMemoryScope
		status metav1.ConditionStatus
		reason string
	}{
		"no opt-in":       {nil, metav1.ConditionFalse, reasonPersonMemoryOff},
		"disabled":        {&kubemootv1alpha1.PersonMemoryScope{Enabled: false, Retention: window30d}, metav1.ConditionFalse, reasonPersonMemoryOff},
		"enabled":         {&kubemootv1alpha1.PersonMemoryScope{Enabled: true, Retention: window30d}, metav1.ConditionTrue, reasonPersonMemoryOn},
		"unusable window": {&kubemootv1alpha1.PersonMemoryScope{Enabled: true, Retention: retentionNever}, metav1.ConditionFalse, reasonPersonMemoryOff},
	} {
		crew := crewForPerson(tc.scope)
		r.reconcilePersonMemory(crew)
		c := meta.FindStatusCondition(crew.Status.Conditions, personMemory)
		if c == nil || c.Status != tc.status || c.Reason != tc.reason {
			t.Errorf("%s: condition = %+v, want %s/%s", name, c, tc.status, tc.reason)
		}
	}
}

func TestPersonMemoryEnvIsOffUnlessOptedInWithAUsableWindow(t *testing.T) {
	for name, tc := range map[string]struct {
		scope   *kubemootv1alpha1.PersonMemoryScope
		enabled bool
	}{
		"no opt-in":        {nil, false},
		"disabled":         {&kubemootv1alpha1.PersonMemoryScope{Retention: "7d"}, false},
		"default window":   {&kubemootv1alpha1.PersonMemoryScope{Enabled: true}, true},
		"seven days":       {&kubemootv1alpha1.PersonMemoryScope{Enabled: true, Retention: "7d"}, true},
		"never is refused": {&kubemootv1alpha1.PersonMemoryScope{Enabled: true, Retention: retentionNever}, false},
	} {
		if on := personMemoryEnv(crewForPerson(tc.scope)); on != tc.enabled {
			t.Errorf("%s: personMemoryEnv = %v; want %v", name, on, tc.enabled)
		}
	}
}
