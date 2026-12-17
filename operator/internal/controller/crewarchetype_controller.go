/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
*/

package controller

import (
	"context"
	"fmt"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kubemoot/kubemoot/operator/internal/promptlayers"
)

// CrewArchetypeReconciler validates CrewArchetype CRs (state machine transitions reference declared
// phases, etc.), sets .status.valid and lists the files the archetype resolved per role.
type CrewArchetypeReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=kubemoot.ai,resources=crewarchetypes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=kubemoot.ai,resources=crewarchetypes/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=crewarchetypes/finalizers,verbs=update
// +kubebuilder:rbac:groups=kubemoot.ai,resources=promptmodules,verbs=get;list;watch

func (r *CrewArchetypeReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	arch := &kubemootv1alpha1.CrewArchetype{}
	if err := r.Get(ctx, req.NamespacedName, arch); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	modules, err := archetypeModules(ctx, r.Client, promptlayers.LayerCrewArchetype, arch.Name)
	if err != nil {
		return ctrl.Result{}, err
	}
	base := arch.DeepCopy()
	declared := map[string]bool{}
	for _, p := range arch.Spec.Phases {
		declared[p.Name] = true
	}
	arch.Status.Files = crewArchetypeFiles(modules)
	meta.SetStatusCondition(&arch.Status.Conditions, signalsCondition("CrewArchetype", arch.Name, declaredSignalNames(arch.Spec.Signals), modules, arch.Generation))
	if msg, ok := validateStateMachine(arch.Spec.StateMachine, declared); !ok {
		arch.Status.Valid = false
		arch.Status.Message = msg
	} else {
		arch.Status.Valid = true
		arch.Status.Message = fmt.Sprintf("archetype %q valid with %d phases", arch.Name, len(arch.Spec.Phases))
	}
	if equality.Semantic.DeepEqual(base.Status, arch.Status) {
		return ctrl.Result{}, nil
	}
	if err := r.Status().Patch(ctx, arch, client.MergeFrom(base)); err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

// validateStateMachine checks that the state machine's initial phase and every
// transition endpoint are declared phases. It returns a validation message and
// false on the first violation, or ("", true) when the state machine is absent
// or fully valid.
func validateStateMachine(sm *kubemootv1alpha1.ArchetypeStateMachine, declared map[string]bool) (string, bool) {
	if sm == nil {
		return "", true
	}
	if !declared[sm.Initial] {
		return fmt.Sprintf("stateMachine.initial %q is not declared as a phase", sm.Initial), false
	}
	for _, t := range sm.Transitions {
		if !declared[t.From] {
			return fmt.Sprintf("transition.from %q not declared", t.From), false
		}
		if !declared[t.To] {
			return fmt.Sprintf("transition.to %q not declared", t.To), false
		}
	}
	return "", true
}

func (r *CrewArchetypeReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.Scheme = mgr.GetScheme()
	return ctrl.NewControllerManagedBy(mgr).
		Named("crewarchetype").
		For(&kubemootv1alpha1.CrewArchetype{}).
		Watches(&kubemootv1alpha1.PromptModule{}, archetypeOfModule(promptlayers.LayerCrewArchetype)).
		Complete(r)
}
