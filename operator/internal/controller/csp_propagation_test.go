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
	"sort"
	"testing"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func mkAgent(name, ns, crew string) *kubemootv1alpha1.Agent {
	return &kubemootv1alpha1.Agent{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: ns,
			Labels:    map[string]string{"kubemoot.ai/crew": crew},
		},
	}
}

// TestCSPEnqueueScopesToCrew: a CSP change enqueues only the agents of the crews that name it (so
// an edited triage prefer block re-binds the right agents), a non-CSP object
// enqueues nothing, and a policy no crew names enqueues nothing.
func TestCSPEnqueueScopesToCrew(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("add scheme: %v", err)
	}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithIndex(&kubemootv1alpha1.Crew{}, crewSchedulingPolicyRefIndex, crewPolicyRefValue).WithObjects(
		crewNamingPolicy(testCrewNamespace, "x", "x-scheduling"), crewNamingPolicy(testCrewNamespace, "y", "y-scheduling"),
		mkAgent(testRoleCoordinator, testCrewNamespace, "x"),
		mkAgent(testK8sAgent, testCrewNamespace, "x"),
		mkAgent("other", testCrewNamespace, "y"),
	).Build()

	got := mapCSPToAgentRequests(context.Background(), cli, &kubemootv1alpha1.CrewSchedulingPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "x-scheduling", Namespace: testCrewNamespace},
	})
	names := make([]string, 0, len(got))
	for _, r := range got {
		names = append(names, r.Name)
	}
	sort.Strings(names)
	if len(names) != 2 || names[0] != testRoleCoordinator || names[1] != testK8sAgent {
		t.Errorf("expected [coordinator k8s] (crew x only), got %v", names)
	}

	// Non-CSP object → no requests.
	if reqs := mapCSPToAgentRequests(context.Background(), cli, mkAgent("a", testCrewNamespace, "x")); reqs != nil {
		t.Errorf("non-CSP object should enqueue nothing, got %v", reqs)
	}

	// A policy no crew names → no agents.
	unused := mapCSPToAgentRequests(context.Background(), cli, &kubemootv1alpha1.CrewSchedulingPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "unused", Namespace: testCrewNamespace},
	})
	if len(unused) != 0 {
		t.Errorf("a policy no crew names should enqueue no agents, got %d", len(unused))
	}
}
