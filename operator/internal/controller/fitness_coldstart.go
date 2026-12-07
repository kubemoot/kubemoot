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

package controller

import (
	"context"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// coldStart brings the shared memory of the suite to a clean starting state once, before the suite's
// first iteration runs, when the suite's trials share one scope (PerSuite): the scope is named by the
// suite, so a run of an earlier suite of the same name cannot bias the baseline. With PerTrial every
// trial has a scope of its own, emptied before the trial is created (purgeBeforeTrial), so there is
// nothing to do here. It never touches the crew's own memory. It is best-effort: a failure is logged
// but does not fail the suite.
//
// It deliberately does NOT touch model residency. Loading and unloading models
// on the GPUs is the exclusive concern of the JIT scheduler, which weighs the
// best model per inference and tracks residency in its own state. A fitness run
// evicting models directly via Ollama would bypass that accounting (leaving the
// scheduler with a stale view) and, because servers are cluster-shared, would
// also disturb every other crew's resident models. Cold-start convergence is the
// system's job: a cold start must perform as well as a warm one.
func (r *CrewFitnessSuiteReconciler) coldStart(ctx context.Context, suite *kubemootv1alpha1.CrewFitnessSuite) {
	if !sharesTrialScope(suite) {
		return
	}
	r.eraseSharedScope(ctx, suite, "cold-start")
}

// eraseSharedScope erases the scope the suite's trials share, and says so in the log. It is best-effort.
func (r *CrewFitnessSuiteReconciler) eraseSharedScope(ctx context.Context, suite *kubemootv1alpha1.CrewFitnessSuite, when string) {
	log := logf.FromContext(ctx)
	purger := r.memoryPurgerFor(suite.Namespace)
	if purger == nil {
		log.Info(when + ": the suite shares a trial scope but no Moot store serves the namespace; skipping")
		return
	}
	if err := purger.EraseTrial(ctx, suite.Spec.CrewRef, suite.Name); err != nil {
		log.Info(when+": erasing the suite's trial memory failed", "suite", suite.Name, "error", err)
		return
	}
	log.Info(when+": erased the suite's trial memory", "suite", suite.Name)
}
