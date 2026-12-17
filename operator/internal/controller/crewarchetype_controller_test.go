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
	"strings"
	"testing"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestValidateStateMachine(t *testing.T) {
	declared := map[string]bool{"a": true, "b": true}
	if _, ok := validateStateMachine(nil, declared); !ok {
		t.Error("a nil state machine is valid (sequential progression)")
	}
	if _, ok := validateStateMachine(&kubemootv1alpha1.ArchetypeStateMachine{Initial: "x"}, declared); ok {
		t.Error("an undeclared initial phase must be invalid")
	}
	if _, ok := validateStateMachine(&kubemootv1alpha1.ArchetypeStateMachine{
		Initial: "a", Transitions: []kubemootv1alpha1.PhaseTransition{{From: "x", To: "b"}},
	}, declared); ok {
		t.Error("an undeclared transition.from must be invalid")
	}
	if _, ok := validateStateMachine(&kubemootv1alpha1.ArchetypeStateMachine{
		Initial: "a", Transitions: []kubemootv1alpha1.PhaseTransition{{From: "a", To: "x"}},
	}, declared); ok {
		t.Error("an undeclared transition.to must be invalid")
	}
	if _, ok := validateStateMachine(&kubemootv1alpha1.ArchetypeStateMachine{
		Initial: "a", Transitions: []kubemootv1alpha1.PhaseTransition{{From: "a", To: "b"}},
	}, declared); !ok {
		t.Error("a fully-declared state machine is valid")
	}
}

func reconcileArch(t *testing.T, arch *kubemootv1alpha1.CrewArchetype) *kubemootv1alpha1.CrewArchetype {
	t.Helper()
	scheme := agentReconcileScheme(t)
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(arch).WithStatusSubresource(arch).Build()
	r := &CrewArchetypeReconciler{Client: cli, Scheme: scheme}
	name := types.NamespacedName{Name: arch.Name, Namespace: arch.Namespace}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: name}); err != nil {
		t.Fatalf("reconcile %s: %v", arch.Name, err)
	}
	got := &kubemootv1alpha1.CrewArchetype{}
	if err := cli.Get(context.Background(), name, got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestCrewArchetypeReconcile_ValidAndInvalid(t *testing.T) {
	valid := reconcileArch(t, &kubemootv1alpha1.CrewArchetype{
		ObjectMeta: metav1.ObjectMeta{Name: "ar-ok", Namespace: testNS1},
		Spec: kubemootv1alpha1.CrewArchetypeSpec{
			Phases: []kubemootv1alpha1.ArchetypePhase{{Name: "a"}, {Name: "b"}},
			StateMachine: &kubemootv1alpha1.ArchetypeStateMachine{
				Initial:     "a",
				Transitions: []kubemootv1alpha1.PhaseTransition{{From: "a", To: "b"}},
			},
		},
	})
	if !valid.Status.Valid {
		t.Errorf("a well-formed archetype should be Valid, msg=%q", valid.Status.Message)
	}

	invalid := reconcileArch(t, &kubemootv1alpha1.CrewArchetype{
		ObjectMeta: metav1.ObjectMeta{Name: "ar-bad", Namespace: testNS1},
		Spec: kubemootv1alpha1.CrewArchetypeSpec{
			Phases:       []kubemootv1alpha1.ArchetypePhase{{Name: "a"}},
			StateMachine: &kubemootv1alpha1.ArchetypeStateMachine{Initial: "missing"},
		},
	})
	if invalid.Status.Valid {
		t.Error("an archetype whose initial phase is undeclared must be Invalid")
	}
}

func TestCrewArchetypeReconcile_NotFoundIsNoOp(t *testing.T) {
	scheme := agentReconcileScheme(t)
	cli := fake.NewClientBuilder().WithScheme(scheme).Build()
	r := &CrewArchetypeReconciler{Client: cli, Scheme: scheme}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: testAbsent, Namespace: testNS1},
	}); err != nil {
		t.Errorf("absent archetype reconcile must be a no-op, got %v", err)
	}
}

func TestCrewArchetypeReconcile_ListsItsFilesPerRole(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", testOpNS)
	scheme := agentReconcileScheme(t)
	arch := &kubemootv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: archBallot},
		Spec: kubemootv1alpha1.CrewArchetypeSpec{Phases: []kubemootv1alpha1.ArchetypePhase{{Name: "a"}}}}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(arch).WithObjects(arch,
		archetypeModule("p1", layerCrewArchetype, archBallot, "", "part.md", "x"),
		archetypeModule("p2", layerCrewArchetype, archBallot, "", "ARCHETYPE.md", "x"),
		archetypeModule("r1", layerCrewArchetype, archBallot, roleConductor, fileOpening, "x"),
		archetypeModule("r2", layerCrewArchetype, archBallot, roleSinger, "sing.md", "x"),
		archetypeModule("elsewhere", layerCrewArchetype, "other", "", "other.md", "x"),
	).Build()
	r := &CrewArchetypeReconciler{Client: cli, Scheme: scheme}
	key := types.NamespacedName{Name: archBallot}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	got := &kubemootv1alpha1.CrewArchetype{}
	if err := cli.Get(context.Background(), key, got); err != nil {
		t.Fatal(err)
	}
	want := []kubemootv1alpha1.CrewArchetypeFiles{
		{Files: []string{"ARCHETYPE.md", "part.md"}},
		{Role: roleConductor, Files: []string{fileOpening}},
		{Role: roleSinger, Files: []string{"sing.md"}},
	}
	if !reflect.DeepEqual(got.Status.Files, want) {
		t.Fatalf("files = %+v, want %+v", got.Status.Files, want)
	}
}

func TestMootArchetypeReconcile_ListsItsFiles(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", testOpNS)
	scheme := agentReconcileScheme(t)
	arch := &kubemootv1alpha1.MootArchetype{ObjectMeta: metav1.ObjectMeta{Name: fallbackMootArchetype}}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(arch).WithObjects(arch,
		archetypeModule("b", layerMootArchetype, fallbackMootArchetype, "", "b.md", "x"),
		archetypeModule("a", layerMootArchetype, fallbackMootArchetype, "", "a.md", "x"),
	).Build()
	r := &MootArchetypeReconciler{Client: cli, Scheme: scheme}
	key := types.NamespacedName{Name: fallbackMootArchetype}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	got := &kubemootv1alpha1.MootArchetype{}
	if err := cli.Get(context.Background(), key, got); err != nil {
		t.Fatal(err)
	}
	if !got.Status.Valid || !reflect.DeepEqual(got.Status.Files, []string{"a.md", "b.md"}) {
		t.Fatalf("status = %+v", got.Status)
	}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: testAbsent}}); err != nil {
		t.Errorf("an absent archetype is a no-op, got %v", err)
	}
}

func TestMootArchetypeReconcile_NotFoundIsNoOp(t *testing.T) {
	scheme := agentReconcileScheme(t)
	cli := fake.NewClientBuilder().WithScheme(scheme).Build()
	r := &MootArchetypeReconciler{Client: cli, Scheme: scheme}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: testAbsent},
	}); err != nil {
		t.Errorf("absent archetype reconcile must be a no-op, got %v", err)
	}
}

const signalFileFrontmatter = "---\nsignals: [CONSENT, STOP]\n---\nbody"

func signalFile(layer, archetype, role, name string) *kubemootv1alpha1.PromptModule {
	return archetypeModule(name, layer, archetype, role, name+".md", signalFileFrontmatter)
}

// A file that names a signal its archetype does not declare puts UndeclaredSignal on the archetype's status, naming
// the file and the signal; the shipped path skips the webhook, so this is the check on every cluster.
func TestCrewArchetypeReconcile_NamesTheUndeclaredSignal(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", testOpNS)
	scheme := agentReconcileScheme(t)
	arch := &kubemootv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: archBallot, Generation: 1},
		Spec: kubemootv1alpha1.CrewArchetypeSpec{Signals: []kubemootv1alpha1.ArchetypeSignal{{Name: "CONSENT"}}}}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(arch).WithObjects(arch,
		signalFile(layerCrewArchetype, archBallot, roleConductor, "decision")).Build()
	r := &CrewArchetypeReconciler{Client: cli, Scheme: scheme}
	key := types.NamespacedName{Name: archBallot}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	got := &kubemootv1alpha1.CrewArchetype{}
	if err := cli.Get(context.Background(), key, got); err != nil {
		t.Fatal(err)
	}
	c := apimeta.FindStatusCondition(got.Status.Conditions, ConditionSignalsDeclared)
	if c == nil || c.Status != metav1.ConditionFalse || c.Reason != reasonUndeclaredSignal {
		t.Fatalf("condition = %+v", c)
	}
	for _, want := range []string{"conductor/decision.md", `"STOP"`, "CrewArchetype"} {
		if !strings.Contains(c.Message, want) {
			t.Errorf("message %q lacks %q", c.Message, want)
		}
	}
	if strings.Contains(c.Message, `"CONSENT"`) {
		t.Errorf("a declared signal is named as undeclared: %q", c.Message)
	}
}

func TestMootArchetypeDeclaresNoSignalsSoAFileNamingOneIsFlagged(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", testOpNS)
	scheme := agentReconcileScheme(t)
	arch := &kubemootv1alpha1.MootArchetype{ObjectMeta: metav1.ObjectMeta{Name: fallbackMootArchetype}}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(arch).WithObjects(arch,
		signalFile(layerMootArchetype, fallbackMootArchetype, "", "asking")).Build()
	if _, err := (&MootArchetypeReconciler{Client: cli, Scheme: scheme}).Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: fallbackMootArchetype}}); err != nil {
		t.Fatal(err)
	}
	got := &kubemootv1alpha1.MootArchetype{}
	if err := cli.Get(context.Background(), types.NamespacedName{Name: fallbackMootArchetype}, got); err != nil {
		t.Fatal(err)
	}
	if c := apimeta.FindStatusCondition(got.Status.Conditions, ConditionSignalsDeclared); c == nil || c.Reason != reasonUndeclaredSignal {
		t.Fatalf("condition = %+v", c)
	}
}

func TestArchetypeWithDeclaredSignalsIsMarkedDeclared(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", testOpNS)
	scheme := agentReconcileScheme(t)
	arch := &kubemootv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: archBallot},
		Spec: kubemootv1alpha1.CrewArchetypeSpec{Signals: []kubemootv1alpha1.ArchetypeSignal{{Name: "CONSENT"}, {Name: "STOP"}}}}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(arch).WithObjects(arch,
		signalFile(layerCrewArchetype, archBallot, "", "part")).Build()
	if _, err := (&CrewArchetypeReconciler{Client: cli, Scheme: scheme}).Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: archBallot}}); err != nil {
		t.Fatal(err)
	}
	got := &kubemootv1alpha1.CrewArchetype{}
	if err := cli.Get(context.Background(), types.NamespacedName{Name: archBallot}, got); err != nil {
		t.Fatal(err)
	}
	if c := apimeta.FindStatusCondition(got.Status.Conditions, ConditionSignalsDeclared); c == nil || c.Status != metav1.ConditionTrue {
		t.Fatalf("condition = %+v", c)
	}
}
