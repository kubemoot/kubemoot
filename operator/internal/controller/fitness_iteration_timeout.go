/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/
// fitness_iteration_timeout.go enforces spec.perIterationTimeout as a safety net:
// an iteration that is still running past its limit is stopped, recorded as timed
// out with the limit in its result, and the suite moves on. The runner ends a normal
// iteration at the scenario's own (scaled) MAX_DURATION, so the normal path never
// reaches this limit; it exists for an iteration the runner never ends, such as a
// stuck Job. The limit is the declared timeout multiplied by the run's time scale.
package controller

import (
	"context"
	"fmt"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// iterationOverdue reports whether a running iteration has run past the limit.
func iterationOverdue(cf *kubemootv1alpha1.CrewFitness, limit time.Duration, now time.Time) bool {
	if cf.Status.Phase != kubemootv1alpha1.CrewFitnessPhaseRunning || cf.Status.StartedAt == nil {
		return false
	}
	return now.Sub(cf.Status.StartedAt.Time) > limit
}

// timedOutMessage is the result an iteration that ran past its limit records.
func timedOutMessage(suite *kubemootv1alpha1.CrewFitnessSuite, limit time.Duration) string {
	scale := suite.Status.TimeScale
	if scale == "" {
		scale = "1"
	}
	declared := defaultPerIterationTimeout
	if suite.Spec.PerIterationTimeout != nil {
		declared = suite.Spec.PerIterationTimeout.Duration
	}
	return fmt.Sprintf("timed out: the iteration ran past the per-iteration limit of %s (perIterationTimeout %s x time scale %s)",
		limit, declared, scale)
}

// stopOverdueIterations stops every running iteration past its limit and reports
// whether it stopped any. The children slice is updated in place so the caller's
// counts see them as errored.
func (r *CrewFitnessSuiteReconciler) stopOverdueIterations(ctx context.Context, suite *kubemootv1alpha1.CrewFitnessSuite, children []kubemootv1alpha1.CrewFitness) (bool, error) {
	limit := scaledPerIterationTimeout(suite)
	now := time.Now()
	stopped := false
	for i := range children {
		if !iterationOverdue(&children[i], limit, now) {
			continue
		}
		if err := r.stopIteration(ctx, &children[i], timedOutMessage(suite, limit), now); err != nil {
			return stopped, err
		}
		stopped = true
	}
	return stopped, nil
}

// stopIteration deletes the iteration's Job, which stops its runner, then records
// the iteration as an Error with the reason.
func (r *CrewFitnessSuiteReconciler) stopIteration(ctx context.Context, cf *kubemootv1alpha1.CrewFitness, reason string, now time.Time) error {
	logf.FromContext(ctx).Info("Stopping an iteration past its per-iteration limit", "iteration", cf.Name, "reason", reason)
	if cf.Status.JobRef != "" {
		job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: cf.Status.JobRef, Namespace: cf.Namespace}}
		err := r.Delete(ctx, job, client.PropagationPolicy(metav1.DeletePropagationBackground))
		if err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("stopping the Job of iteration %s: %w", cf.Name, err)
		}
	}
	done := metav1.NewTime(now)
	cf.Status.Phase = kubemootv1alpha1.CrewFitnessPhaseError
	cf.Status.Error = reason
	cf.Status.CompletedAt = &done
	cf.Status.DurationMs = now.Sub(cf.Status.StartedAt.Time).Milliseconds()
	if err := r.Status().Update(ctx, cf); err != nil {
		return fmt.Errorf("recording the timeout of iteration %s: %w", cf.Name, err)
	}
	return nil
}

// enforceIterationTimeouts stops the overdue iterations and returns the progress
// recounted when it stopped any, else the progress it was given.
func (r *CrewFitnessSuiteReconciler) enforceIterationTimeouts(ctx context.Context, suite *kubemootv1alpha1.CrewFitnessSuite, children []kubemootv1alpha1.CrewFitness, progress childProgress) (childProgress, error) {
	stopped, err := r.stopOverdueIterations(ctx, suite, children)
	if err != nil || !stopped {
		return progress, err
	}
	return summarizeChildren(children), nil
}
