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
	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
)

// iterationOverdue reports whether a running iteration has run past the limit.
func iterationOverdue(cf *kubemootv1alpha1.CrewFitness, limit time.Duration, now time.Time) bool {
	if cf.Status.Phase != kubemootv1alpha1.CrewFitnessPhaseRunning || cf.Status.StartedAt == nil {
		return false
	}
	return now.Sub(cf.Status.StartedAt.Time) > limit
}

// iterationMargin covers what an iteration spends before its runner starts: Job
// scheduling and the image pull.
const iterationMargin = 2 * time.Minute

// JobBackoffLimit is how many times a fitness Job retries a runner that exited
// without a crew answer, so a Job makes at most JobBackoffLimit+1 attempts.
const JobBackoffLimit = 2

// jobBackoffDelays is the time the Job controller waits between those attempts: 10s,
// doubling each retry, at most 6m.
func jobBackoffDelays(retries int) time.Duration {
	var total time.Duration
	delay := 10 * time.Second
	for i := 0; i < retries; i++ {
		total += delay
		delay = min(delay*2, 6*time.Minute)
	}
	return total
}

// scenarioBudget is what a scenario may take across every attempt of its Job: each
// attempt may spend the scaled MAX_DURATION and the fixed waits, with the Job's
// backoff delays between attempts and one margin for scheduling and the image pull.
func scenarioBudget(own time.Duration) time.Duration {
	attempt := fitnessscript.AddDurations(own, fitnessscript.ReadinessWait, fitnessscript.StragglerWait)
	total := iterationMargin + jobBackoffDelays(JobBackoffLimit)
	for i := 0; i <= JobBackoffLimit; i++ {
		total = fitnessscript.AddDurations(total, attempt)
	}
	return total
}

// iterationLimit is the longest one iteration may run before it is stopped. It is
// the scaled perIterationTimeout, and never less than what the scenario itself may
// take across every attempt of its Job: its scaled MAX_DURATION plus the waits no
// scale changes (the runner's readiness wait and evidence wait), for JobBackoffLimit+1
// attempts, plus the Job's backoff delays and a margin. So a scenario whose MAX_DURATION
// is above perIterationTimeout, or a scale below 1, never kills a normal iteration.
func iterationLimit(suite *kubemootv1alpha1.CrewFitnessSuite, cf *kubemootv1alpha1.CrewFitness) time.Duration {
	limit := scaledPerIterationTimeout(suite)
	if own := scenarioMaxDuration(suite, cf); own > 0 {
		limit = max(limit, scenarioBudget(own))
	}
	return limit
}

// scenarioMaxDuration is the scaled MAX_DURATION the suite recorded for the
// iteration's scenario when it started; 0 when none was recorded.
func scenarioMaxDuration(suite *kubemootv1alpha1.CrewFitnessSuite, cf *kubemootv1alpha1.CrewFitness) time.Duration {
	name := statusName(cf.Spec.TestRef)
	for _, row := range suite.Status.Scenarios {
		if row.Name == name && row.Limits != nil {
			return row.Limits.MaxDuration.Duration
		}
	}
	return 0
}

// timedOutMessage is the result an iteration that ran past its limit records.
func timedOutMessage(suite *kubemootv1alpha1.CrewFitnessSuite, limit time.Duration) string {
	scale := suite.Status.TimeScale
	if scale == "" {
		scale = fitnessscript.DefaultTimeScale
	}
	return fmt.Sprintf("timed out: the iteration ran past the per-iteration limit of %s (perIterationTimeout %s, time scale %s, and the scenario's own limit plus the fixed waits)",
		limit, declaredPerIterationTimeout(suite), scale)
}

// stopOverdueIterations stops every running iteration past its limit and reports
// whether it stopped any. The children slice is updated in place so the caller's
// counts see them as errored.
func (r *CrewFitnessSuiteReconciler) stopOverdueIterations(ctx context.Context, suite *kubemootv1alpha1.CrewFitnessSuite, children []kubemootv1alpha1.CrewFitness) (bool, error) {
	now := time.Now()
	stopped := false
	for i := range children {
		limit := iterationLimit(suite, &children[i])
		if !iterationOverdue(&children[i], limit, now) {
			continue
		}
		did, err := r.stopIteration(ctx, &children[i], timedOutMessage(suite, limit), now)
		if err != nil {
			return stopped, err
		}
		stopped = stopped || did
	}
	return stopped, nil
}

// jobFinished reports whether the Job has ended, complete or failed.
func jobFinished(job *batchv1.Job) bool {
	complete, failed := jobConditions(job)
	return complete || failed
}

// stopIteration deletes the iteration's Job, which stops its runner, then records
// the iteration as an Error with the reason. A Job that has already ended is left
// alone and the iteration is not stopped: its result is in the Job's annotations,
// and the iteration's own reconcile records it. It reports whether it stopped one.
func (r *CrewFitnessSuiteReconciler) stopIteration(ctx context.Context, cf *kubemootv1alpha1.CrewFitness, reason string, now time.Time) (bool, error) {
	if cf.Status.JobRef != "" {
		job := &batchv1.Job{}
		err := r.Get(ctx, client.ObjectKey{Namespace: cf.Namespace, Name: cf.Status.JobRef}, job)
		switch {
		case err == nil && jobFinished(job):
			return false, nil
		case err == nil:
			if err := r.Delete(ctx, job, client.PropagationPolicy(metav1.DeletePropagationBackground)); err != nil && !apierrors.IsNotFound(err) {
				return false, fmt.Errorf("stopping the Job of iteration %s: %w", cf.Name, err)
			}
		case !apierrors.IsNotFound(err):
			return false, fmt.Errorf("reading the Job of iteration %s: %w", cf.Name, err)
		}
	}
	logf.FromContext(ctx).Info("Stopped an iteration past its per-iteration limit", "iteration", cf.Name, "reason", reason)
	done := metav1.NewTime(now)
	cf.Status.Phase = kubemootv1alpha1.CrewFitnessPhaseError
	cf.Status.Error = reason
	cf.Status.CompletedAt = &done
	cf.Status.DurationMs = now.Sub(cf.Status.StartedAt.Time).Milliseconds()
	if err := r.Status().Update(ctx, cf); err != nil {
		return false, fmt.Errorf("recording the timeout of iteration %s: %w", cf.Name, err)
	}
	return true, nil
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
