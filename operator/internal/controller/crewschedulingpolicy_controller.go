/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
*/

package controller

import (
	"context"
	"fmt"
	"sort"
	"strings"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
)

// CrewSchedulingPolicyReconciler validates CrewSchedulingPolicy CRs against
// the phase vocabulary of the CrewArchetype of the policy's crew and records validation
// state in .status. It does not perform scheduling — that lives in the
// Agent reconciler.
type CrewSchedulingPolicyReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=kubemoot.ai,resources=crewschedulingpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=kubemoot.ai,resources=crewschedulingpolicies/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=crewschedulingpolicies/finalizers,verbs=update
// +kubebuilder:rbac:groups=kubemoot.ai,resources=crewarchetypes,verbs=get;list;watch

func (r *CrewSchedulingPolicyReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	policy := &kubemootv1alpha1.CrewSchedulingPolicy{}
	if err := r.Get(ctx, req.NamespacedName, policy); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	// A policy names its crew in crewRef. With no crew of that name (an empty crewRef, or a crew not made yet)
	// it is validated against the CrewArchetype the namespace's Moot resolves for a crew that names none.
	var crew *kubemootv1alpha1.Crew
	if policy.Spec.CrewRef != "" {
		found := &kubemootv1alpha1.Crew{}
		err := r.Get(ctx, types.NamespacedName{Namespace: policy.Namespace, Name: policy.Spec.CrewRef}, found)
		if err != nil && !apierrors.IsNotFound(err) {
			return ctrl.Result{}, err
		}
		if err == nil {
			crew = found
		}
	}
	archetype, choice, err := crewArchetypeFor(ctx, r.Client, policy.Namespace, crew)
	if err != nil {
		return ctrl.Result{}, err
	}
	if archetype == nil {
		// If the archetype isn't installed yet, leave the policy permissive.
		// We can't validate phase strings without it.
		policy.Status.ValidationError = fmt.Sprintf("CrewArchetype %q not found; accepting policy permissively until it exists", choice.Name)
		policy.Status.LastValidated = nowPtr()
		r.applyCatalogConditions(ctx, policy)
		return ctrl.Result{}, r.Status().Update(ctx, policy)
	}

	policy.Status.ValidationError = policyPhaseValidationError(policy, archetype, choice.Name)
	policy.Status.LastValidated = nowPtr()
	r.applyCatalogConditions(ctx, policy)
	if err := r.Status().Update(ctx, policy); err != nil {
		log.Error(err, "Failed to update CrewSchedulingPolicy status")
	}
	return ctrl.Result{}, nil
}

// applyCatalogConditions records where the policy's crew gets its models. A Model
// list that fails leaves the conditions as they were.
func (r *CrewSchedulingPolicyReconciler) applyCatalogConditions(ctx context.Context, policy *kubemootv1alpha1.CrewSchedulingPolicy) {
	mode, err := catalogModeOf(ctx, r.Client, policy.Namespace)
	if err != nil {
		logf.FromContext(ctx).Error(err, "could not tell where the crew gets its models", "policy", policy.Name)
		return
	}
	setCatalogConditions(policy, mode)
}

func nowPtr() *metav1.Time {
	t := metav1.Now()
	return &t
}

func (r *CrewSchedulingPolicyReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.Scheme = mgr.GetScheme()
	return ctrl.NewControllerManagedBy(mgr).
		For(&kubemootv1alpha1.CrewSchedulingPolicy{}).
		// The Models a namespace holds decide whether its crew uses them or the
		// cluster's catalog, so adding or deleting one re-evaluates the policy.
		Watches(&kubemootv1alpha1.Model{}, enqueuePoliciesOnModelChange(mgr.GetClient()),
			builder.WithPredicates(modelBindingChanged())).
		// The phases of a policy are validated against the CrewArchetype its crew runs on, so a change to the
		// crew's choice, to the Moot's allowed list, or to the archetype's phases validates it again.
		Watches(&kubemootv1alpha1.Crew{}, enqueuePoliciesOnCrewChange(mgr.GetClient()),
			builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Watches(&kubemootv1alpha1.Moot{}, enqueuePoliciesOnMootChange(mgr.GetClient()),
			builder.WithPredicates(mootRulesOrNamespaceChanged)).
		Watches(&kubemootv1alpha1.CrewArchetype{}, enqueuePoliciesOnCrewArchetypeChange(mgr.GetClient()),
			builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Complete(r)
}

// policyPhaseValidationError names the policy's rule phases that are not in the
// archetype's phase vocabulary, sorted; it is empty when every phase is known.
func policyPhaseValidationError(policy *kubemootv1alpha1.CrewSchedulingPolicy, archetype *kubemootv1alpha1.CrewArchetype, archetypeName string) string {
	allowed := map[string]bool{}
	for _, p := range archetype.Spec.Phases {
		allowed[p.Name] = true
	}

	var bad []string
	for _, rule := range policy.Spec.Rules {
		if !allowed[rule.Phase] {
			bad = append(bad, rule.Phase)
		}
	}
	if len(bad) == 0 {
		return ""
	}
	sort.Strings(bad)
	return fmt.Sprintf("phase(s) not in archetype %q vocabulary: %s", archetypeName, strings.Join(bad, ", "))
}
