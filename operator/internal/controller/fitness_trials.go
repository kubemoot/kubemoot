/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// fitness_trials.go keeps the trials of a suite independent: with the default
// PerTrial isolation the crew's working memory is cleared before every trial and
// the trials run one at a time, so a fact the crew learns in one trial cannot
// help the next. The suite's TrialsIndependent condition says whether that held.
package controller

import (
	"context"
	"errors"
	"fmt"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Reasons of the TrialsIndependent condition.
const (
	reasonPerTrialPurge = "PerTrialPurge"
	reasonSharedMemory  = "SharedAcrossTrials"
	reasonPurgeDisabled = "PurgeDisabled"
	reasonPurgeFailed   = "PurgeFailed"
	reasonNoMemoryStore = "NoMemoryStore"
)

// MemoryPurger forgets a crew's scope in the Moot store the operator serves. The Moot store client is
// one.
type MemoryPurger interface {
	// Namespace is the Moot's namespace the store serves.
	Namespace() string
	// EraseCrew forgets every fact of the crew's scope.
	EraseCrew(ctx context.Context, crew string) error
}

// memoryPurgerFor returns what clears the crew's memory: the Moot store when it serves the suite's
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

// purgesPerTrial reports whether crew memory is cleared before every trial.
func purgesPerTrial(suite *kubemootv1alpha1.CrewFitnessSuite) bool {
	return kubemootv1alpha1.BoolOrTrue(suite.Spec.PurgeMemory) &&
		trialIsolation(suite) == kubemootv1alpha1.FitnessTrialIsolationPerTrial
}

// effectiveConcurrency is how many trials run at once. Trials that must not
// share memory run one at a time: crew memory is per crew, so two trials in
// flight would share it.
func effectiveConcurrency(suite *kubemootv1alpha1.CrewFitnessSuite) int {
	if purgesPerTrial(suite) {
		return 1
	}
	return max(int(suite.Spec.Concurrency), 1)
}

// purgeBeforeTrial clears the crew's working memory before a trial starts. A
// failed purge is returned so the trial is not created and the reconcile
// retries: a trial that ran on unpurged memory would not be independent.
func (r *CrewFitnessSuiteReconciler) purgeBeforeTrial(ctx context.Context, suite *kubemootv1alpha1.CrewFitnessSuite) error {
	if !purgesPerTrial(suite) {
		return nil
	}
	purger := r.memoryPurgerFor(suite.Namespace)
	if purger == nil {
		return nil // recorded by the TrialsIndependent condition at start
	}
	if err := purger.EraseCrew(ctx, suite.Spec.CrewRef); err != nil {
		return fmt.Errorf("%w: %w", errMemoryClearFailed, err)
	}
	if c := meta.FindStatusCondition(suite.Status.Conditions, kubemootv1alpha1.ConditionTrialsIndependent); c != nil && c.Reason == reasonPurgeFailed {
		r.recordTrialIsolation(suite) // the clear works again
	}
	return nil
}

// errMemoryClearFailed marks a failed clear of crew memory before a trial.
var errMemoryClearFailed = errors.New("clearing crew memory before a trial")

// recordPurgeFailure marks the trials as not independent while the clear fails.
func (r *CrewFitnessSuiteReconciler) recordPurgeFailure(suite *kubemootv1alpha1.CrewFitnessSuite, err error) {
	meta.SetStatusCondition(&suite.Status.Conditions, metav1.Condition{
		Type: kubemootv1alpha1.ConditionTrialsIndependent, Status: metav1.ConditionFalse,
		Reason: reasonPurgeFailed, Message: "the next trial is held until crew memory is cleared: " + err.Error(),
	})
}

// trialsIndependentCondition says whether this suite's trials share crew memory,
// and why not when they do.
func (r *CrewFitnessSuiteReconciler) trialsIndependentCondition(suite *kubemootv1alpha1.CrewFitnessSuite) metav1.Condition {
	cond := metav1.Condition{Type: kubemootv1alpha1.ConditionTrialsIndependent, Status: metav1.ConditionFalse}
	switch {
	case !kubemootv1alpha1.BoolOrTrue(suite.Spec.PurgeMemory):
		cond.Reason = reasonPurgeDisabled
		cond.Message = "spec.purgeMemory is false: crew memory is never cleared, so trials share what the crew learns"
	case trialIsolation(suite) == kubemootv1alpha1.FitnessTrialIsolationPerSuite:
		cond.Reason = reasonSharedMemory
		cond.Message = "spec.trialIsolation is PerSuite: crew memory is cleared once, so later trials can use what earlier trials taught the crew"
	case r.memoryPurgerFor(suite.Namespace) == nil:
		cond.Reason = reasonNoMemoryStore
		cond.Message = "the operator has no Moot store for this namespace to clear crew memory with, so trials share what the crew learns"
	default:
		cond.Status = metav1.ConditionTrue
		cond.Reason = reasonPerTrialPurge
		cond.Message = "the crew's memory is deleted before every trial, including facts people added to it: they are not restored after the run"
		if suite.Spec.Concurrency > 1 {
			cond.Message += fmt.Sprintf("; trials run one at a time, so spec.concurrency %d does not apply", suite.Spec.Concurrency)
		}
	}
	return cond
}

// recordTrialIsolation sets the TrialsIndependent condition on the suite.
func (r *CrewFitnessSuiteReconciler) recordTrialIsolation(suite *kubemootv1alpha1.CrewFitnessSuite) {
	meta.SetStatusCondition(&suite.Status.Conditions, r.trialsIndependentCondition(suite))
}
