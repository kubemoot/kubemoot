/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// crewfitness_trial_memory.go is the lifecycle of a trial's memory scope: held before the trial runs,
// erased when it ends or its CrewFitness is deleted.
package controller

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// crewFitnessTrialFinalizer holds a CrewFitness that has a memory scope of its own until the scope is
// erased. It is the record that the erase is still owed: state, not a timer. The scope is erased once
// the trial ends (a terminal phase) and again, when the trial did not end first, on deletion; the
// finalizer comes off after either, so a trial ends its scope exactly once.
const crewFitnessTrialFinalizer = "kubemoot.ai/trial-memory"

// envTrial names the CrewFitness whose memory scope the runner's questions carry, which the crew's
// agents read and write in place of the crew's own.
const envTrial = "CREWFITNESS_TRIAL"

// holdTrialMemory puts the finalizer on a CrewFitness that has a memory scope of its own, before the
// trial can write to it.
func (r *CrewFitnessReconciler) holdTrialMemory(ctx context.Context, cf *kubemootv1alpha1.CrewFitness) error {
	// Only a trial that has not started: one already running began before this release and writes where it did.
	if phase := cf.Status.Phase; (phase != "" && phase != kubemootv1alpha1.CrewFitnessPhasePending) ||
		!ownsTrialScope(cf) || controllerutil.ContainsFinalizer(cf, crewFitnessTrialFinalizer) {
		return nil
	}
	return addFinalizer(ctx, r.Client, cf, crewFitnessTrialFinalizer)
}

// releaseTrialMemory erases the trial's scope and lets go of the CrewFitness. A store that cannot be
// reached returns the error and the CrewFitness stays held; a namespace with no store has nothing to
// erase. It never reaches the crew's own scope.
func (r *CrewFitnessReconciler) releaseTrialMemory(ctx context.Context, cf *kubemootv1alpha1.CrewFitness) error {
	if !controllerutil.ContainsFinalizer(cf, crewFitnessTrialFinalizer) {
		return nil
	}
	if purger := r.MemoryStore.of(cf.Namespace); purger != nil && ownsTrialScope(cf) {
		if err := eraseTrialScope(ctx, purger, cf.Spec.CrewRef, cf.Name); err != nil {
			return fmt.Errorf("erasing the trial's memory: %w", err)
		}
		logf.FromContext(ctx).Info("Erased the trial's memory", "crewfitness", cf.Name, "crew", cf.Spec.CrewRef)
	}
	return removeFinalizer(ctx, r.Client, cf, crewFitnessTrialFinalizer)
}

// finalizeTrial runs when a CrewFitness is being deleted: the trial's memory scope is erased and its
// sandbox namespace deleted.
func (r *CrewFitnessReconciler) finalizeTrial(ctx context.Context, cf *kubemootv1alpha1.CrewFitness) (ctrl.Result, error) {
	if err := r.releaseTrialMemory(ctx, cf); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, r.releaseSandbox(ctx, cf)
}

// withTrial tells the runner which trial its questions belong to, so the crew's agents use the trial's
// memory scope. A trial that runs in the crew's own memory (its suite left the crew's memory alone)
// sets nothing.
func withTrial(spec *corev1.PodSpec, trial string) {
	if trial == "" {
		return
	}
	for i := range spec.Containers {
		if spec.Containers[i].Name == componentFitnessRunner {
			spec.Containers[i].Env = append(spec.Containers[i].Env, corev1.EnvVar{Name: envTrial, Value: trial})
		}
	}
}
