/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package main

import (
	"context"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func scopeCrew(name string, ephemeral, deleting bool) *kubemootv1alpha1.Crew {
	c := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "work"}}
	if ephemeral {
		c.Spec.Lifecycle = &kubemootv1alpha1.CrewLifecycle{Mode: kubemootv1alpha1.CrewLifecycleEphemeral}
	}
	if deleting {
		now := metav1.NewTime(time.Now())
		c.DeletionTimestamp, c.Finalizers = &now, []string{"kubemoot.ai/crew-finalizer"}
	}
	return c
}

func TestEphemeralCrewScopesListOnlyTheEphemeralCrewsThatAreNotGoing(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		scopeCrew("pilot", false, false), scopeCrew("scratch", true, false), scopeCrew("old", true, true)).Build()
	all, err := crewScopes(cl)(context.Background())
	if err != nil || len(all) != 2 {
		t.Fatalf("crewScopes lists every crew that is not going: %v %v", all, err)
	}
	got, err := ephemeralCrews(cl)(context.Background())
	if err != nil || len(got) != 1 || got[0].Scope.Crew != "scratch" {
		t.Fatalf("got %v %v", got, err)
	}
}
