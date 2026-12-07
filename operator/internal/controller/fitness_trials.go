/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// fitness_trials.go keeps the trials of a suite independent: with the default
// PerTrial isolation every trial reads and writes a memory scope of its own, which starts
// empty and is erased when the trial ends, so a fact the crew learns in one trial cannot
// help the next and the crew's own memory is never touched. The trials run one at a time.
// The suite's TrialsIndependent condition says whether that held.
package controller

import (
	"context"
	"errors"
	"fmt"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// Reasons of the TrialsIndependent condition.
const (
	reasonPerTrialPurge = "PerTrialPurge"
	reasonSharedMemory  = "SharedAcrossTrials"
	reasonPurgeDisabled = "PurgeDisabled"
	reasonPurgeFailed   = "PurgeFailed"
	reasonNoMemoryStore = "NoMemoryStore"
	// reasonNoVerifiedIdentity: the door cannot verify the runner, so a trial cannot be tagged.
	reasonNoVerifiedIdentity = "NoVerifiedIdentity"
)

// trialScopeAnnotation names the memory scope a trial's CrewFitness runs in when it is not the
// CrewFitness's own name: a suite sets it to the suite's name when its trials share one scope
// (PerSuite), and to nothing when the suite leaves the crew's memory alone (purgeMemory false), so
// the trial reads and writes the crew's own scope as it always did.
const trialScopeAnnotation = "kubemoot.ai/trial-scope"

// MemoryPurger forgets the memory of a fitness trial in the Moot store the operator serves. The Moot
// store client is one. It reaches a trial's scope only: nothing in fitness code erases a crew's or the
// Moot's scope (ADL rule fitness-never-erases-crew-memory).
type MemoryPurger interface {
	// Namespace is the Moot's namespace the store serves.
	Namespace() string
	// EraseTrial forgets every fact of the trial's scope, owned by the crew.
	EraseTrial(ctx context.Context, crew, trial string) error
}

// eraseTrialScope erases a trial's scope when the trial or its suite ends. A store that cannot be
// reached returns the error, so the owner is held and retries. A store that refuses the request for
// good (an older store that does not know trial scopes answers 400) holds nothing the trial wrote,
// so the refusal is logged and the owner is let go.
func eraseTrialScope(ctx context.Context, purger MemoryPurger, crew, trial string) error {
	err := purger.EraseTrial(ctx, crew, trial)
	if errors.Is(err, mootstore.ErrRejected) {
		logf.FromContext(ctx).Info("The Moot store refused to erase a trial scope; letting go", "trial", trial, "error", err.Error())
		return nil
	}
	return err
}

// trialScopeOf is the memory scope the CrewFitness runs in, "" when it runs in the crew's own. A
// CrewFitness has a scope of its own, named by itself, unless its annotation says another or none.
func trialScopeOf(cf *kubemootv1alpha1.CrewFitness) string {
	if scope, ok := cf.Annotations[trialScopeAnnotation]; ok {
		return scope
	}
	return cf.Name
}

// ownsTrialScope reports whether the CrewFitness is the one that ends its scope: it runs in a scope
// named by itself, so nothing else uses that scope after it ends.
func ownsTrialScope(cf *kubemootv1alpha1.CrewFitness) bool { return trialScopeOf(cf) == cf.Name }

// memoryPurgerFor returns what clears a trial's memory: the Moot store when it serves the suite's
// namespace, nil otherwise (the install runs no store, or the crew is in another namespace). Returning
// an untyped nil keeps a nil client from becoming a non-nil interface.
func (r *CrewFitnessSuiteReconciler) memoryPurgerFor(namespace string) MemoryPurger {
	return r.MemoryStore.of(namespace)
}

// trialIsolation is the suite's isolation with the default applied.
func trialIsolation(suite *kubemootv1alpha1.CrewFitnessSuite) kubemootv1alpha1.FitnessTrialIsolation {
	if suite.Spec.TrialIsolation == "" {
		return kubemootv1alpha1.FitnessTrialIsolationPerTrial
	}
	return suite.Spec.TrialIsolation
}

// purgesPerTrial reports whether every trial starts with empty memory of its own.
func purgesPerTrial(suite *kubemootv1alpha1.CrewFitnessSuite) bool {
	return kubemootv1alpha1.BoolOrTrue(suite.Spec.PurgeMemory) &&
		trialIsolation(suite) == kubemootv1alpha1.FitnessTrialIsolationPerTrial
}

// sharesTrialScope reports whether the suite's trials share one memory scope, named by the suite.
func sharesTrialScope(suite *kubemootv1alpha1.CrewFitnessSuite) bool {
	return kubemootv1alpha1.BoolOrTrue(suite.Spec.PurgeMemory) &&
		trialIsolation(suite) == kubemootv1alpha1.FitnessTrialIsolationPerSuite
}

// trialScopeAnnotations is what the suite stamps on the CrewFitness of one trial to say which memory it
// runs in: nothing for a trial with a scope of its own (the CrewFitness name), the suite's name for
// trials that share one, and an empty value for a suite that leaves the crew's memory alone.
func trialScopeAnnotations(suite *kubemootv1alpha1.CrewFitnessSuite) map[string]string {
	switch {
	case !kubemootv1alpha1.BoolOrTrue(suite.Spec.PurgeMemory):
		return map[string]string{trialScopeAnnotation: ""}
	case sharesTrialScope(suite):
		return map[string]string{trialScopeAnnotation: suite.Name}
	}
	return nil
}

// effectiveConcurrency is how many trials run at once. Trials that must be independent
// run one at a time, so what one trial costs the shared model servers never shapes the next.
func effectiveConcurrency(suite *kubemootv1alpha1.CrewFitnessSuite) int {
	if purgesPerTrial(suite) {
		return 1
	}
	return max(int(suite.Spec.Concurrency), 1)
}

// purgeBeforeTrial makes sure the trial about to start has an empty scope of its own. The scope is
// named by the trial's CrewFitness, so it is empty unless an earlier run left facts under the same
// name; the erase covers that and nothing else, never the crew's own scope. A failed erase is
// returned so the trial is not created and the reconcile retries: a trial that started on facts it
// was not given would not be independent.
func (r *CrewFitnessSuiteReconciler) purgeBeforeTrial(ctx context.Context, suite *kubemootv1alpha1.CrewFitnessSuite,
	trial string) error {
	if !purgesPerTrial(suite) {
		return nil
	}
	purger := r.memoryPurgerFor(suite.Namespace)
	if purger == nil {
		return nil // recorded by the TrialsIndependent condition at start
	}
	if err := purger.EraseTrial(ctx, suite.Spec.CrewRef, trial); err != nil {
		return fmt.Errorf("%w: %w", errMemoryClearFailed, err)
	}
	if c := meta.FindStatusCondition(suite.Status.Conditions, kubemootv1alpha1.ConditionTrialsIndependent); c != nil && c.Reason == reasonPurgeFailed {
		r.recordTrialIsolation(suite) // the clear works again
	}
	return nil
}

// errMemoryClearFailed marks a failed erase of a trial's memory before it starts.
var errMemoryClearFailed = errors.New("clearing the trial's memory before it starts")

// recordPurgeFailure marks the trials as not independent while the clear fails.
func (r *CrewFitnessSuiteReconciler) recordPurgeFailure(suite *kubemootv1alpha1.CrewFitnessSuite, err error) {
	meta.SetStatusCondition(&suite.Status.Conditions, metav1.Condition{
		Type: kubemootv1alpha1.ConditionTrialsIndependent, Status: metav1.ConditionFalse,
		Reason: reasonPurgeFailed, Message: "the next trial is held until its memory scope is empty: " + err.Error(),
	})
}

// trialsIndependentCondition says whether this suite's trials share crew memory,
// and why not when they do.
func (r *CrewFitnessSuiteReconciler) trialsIndependentCondition(suite *kubemootv1alpha1.CrewFitnessSuite) metav1.Condition {
	cond := metav1.Condition{Type: kubemootv1alpha1.ConditionTrialsIndependent, Status: metav1.ConditionFalse}
	switch {
	case !kubemootv1alpha1.BoolOrTrue(suite.Spec.PurgeMemory):
		cond.Reason = reasonPurgeDisabled
		cond.Message = "spec.purgeMemory is false: trials use the crew's own memory, so they share what the crew learns"
	case trialIsolation(suite) == kubemootv1alpha1.FitnessTrialIsolationPerSuite:
		cond.Reason = reasonSharedMemory
		cond.Message = "spec.trialIsolation is PerSuite: the trials share one memory scope that starts empty, so later trials can use what earlier trials taught the crew; the crew's own memory is not touched"
	case r.memoryPurgerFor(suite.Namespace) == nil:
		cond.Reason = reasonNoMemoryStore
		cond.Message = "the operator has no Moot store for this namespace to erase trial memory with, so trials share what the crew learns"
	default:
		cond.Status = metav1.ConditionTrue
		cond.Reason = reasonPerTrialPurge
		cond.Message = "every trial reads and writes a memory scope of its own that starts empty and is erased when the trial ends; the crew's own memory is not deleted"
		if suite.Spec.Concurrency > 1 {
			cond.Message += fmt.Sprintf("; trials run one at a time, so spec.concurrency %d does not apply", suite.Spec.Concurrency)
		}
	}
	return cond
}

// recordUnidentifiedRunner marks the trials as not independent when the crew's door verifies no
// Kubernetes token: the gateway believes a trial tag only from the verified fitness runner, so the
// trials then run in the crew's own memory, which a run no longer erases.
func (r *CrewFitnessSuiteReconciler) recordUnidentifiedRunner(ctx context.Context, suite *kubemootv1alpha1.CrewFitnessSuite) {
	if !kubemootv1alpha1.BoolOrTrue(suite.Spec.PurgeMemory) {
		return
	}
	moot, err := mootOf(ctx, r.Client, suite.Namespace)
	if err != nil || identityFor(moot) != nil {
		return
	}
	meta.SetStatusCondition(&suite.Status.Conditions, metav1.Condition{
		Type: kubemootv1alpha1.ConditionTrialsIndependent, Status: metav1.ConditionFalse,
		Reason: reasonNoVerifiedIdentity, Message: "the door verifies no Kubernetes token, so the fitness runner cannot prove who it is and its trial tag is ignored: the trials use the crew's own memory, which the run does not erase",
	})
}

// recordTrialIsolation sets the TrialsIndependent condition on the suite.
func (r *CrewFitnessSuiteReconciler) recordTrialIsolation(suite *kubemootv1alpha1.CrewFitnessSuite) {
	meta.SetStatusCondition(&suite.Status.Conditions, r.trialsIndependentCondition(suite))
}
