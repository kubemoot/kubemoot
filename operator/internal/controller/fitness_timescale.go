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

// fitness_timescale.go resolves the time scale of a fitness run. A scenario
// declares reference time gates (MAX_DURATION, "within N seconds"); the scale
// multiplies every one of them so the same scenario tests fairly on a slow single
// accelerator and on a large cluster. The scale comes from the run's own spec, else
// the suite's, else the cluster default (KubemootConfig spec.fitness.timeScale, else
// spec.timeScale), else 1. "auto" at any of these is the scale the operator derived from
// the measured generation speeds and published on KubemootConfig status (a number from then
// on: the run records it exactly as it records a fixed scale). The runner applies it to the gates (FITNESS_TIME_SCALE); internal safety
// timeouts are not scaled.
package controller

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
)

// envFitnessTimeScale is the runner env var that carries the effective scale.
const envFitnessTimeScale = "FITNESS_TIME_SCALE"

// GetFitnessTimeScale returns the cluster default time scale of fitness runs:
// spec.fitness.timeScale when set, else the cluster-wide spec.timeScale, with "auto"
// replaced by the scale the operator derived and published (1 before it has). It is ""
// when neither is set.
func (c *ConfigCache) GetFitnessTimeScale() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config == nil {
		return ""
	}
	raw := c.config.Spec.TimeScale
	if c.config.Spec.Fitness != nil && c.config.Spec.Fitness.TimeScale != "" {
		raw = c.config.Spec.Fitness.TimeScale
	}
	if fitnessscript.IsAutoTimeScale(raw) && c.config.Status.AutoTimeScale != "" {
		return c.config.Status.AutoTimeScale
	}
	if fitnessscript.IsAutoTimeScale(raw) {
		return fitnessscript.DefaultTimeScale
	}
	return raw
}

// resolveTimeScale picks the first non-empty scale of own and fallback, validates
// it, and returns its canonical spelling; with neither set it is the default "1".
func resolveTimeScale(own, fallback string) (string, error) {
	raw := own
	if raw == "" {
		raw = fallback
	}
	canonical, err := fitnessscript.CanonicalTimeScale(raw)
	if err != nil {
		return "", fmt.Errorf("fitness time scale: %w", err)
	}
	return canonical, nil
}

// suiteTimeScale is the scale a suite starts with: its spec, else the cluster default.
func (r *CrewFitnessSuiteReconciler) suiteTimeScale(suite *kubemootv1alpha1.CrewFitnessSuite) (string, error) {
	return resolveTimeScale(r.ConfigCache.ResolveAutoTimeScale(suite.Spec.TimeScale), r.ConfigCache.GetFitnessTimeScale())
}

// runnerTimeScale is the scale a standalone or suite-owned run gives its runner. A
// suite child carries the scale its suite resolved in spec.timeScale.
func (r *CrewFitnessReconciler) runnerTimeScale(cf *kubemootv1alpha1.CrewFitness) (string, error) {
	return resolveTimeScale(r.ConfigCache.ResolveAutoTimeScale(cf.Spec.TimeScale), r.ConfigCache.GetFitnessTimeScale())
}

// timeScaleEnv is the runner env var for a scale; none for an empty scale.
func timeScaleEnv(scale string) []corev1.EnvVar {
	if scale == "" {
		return nil
	}
	return []corev1.EnvVar{{Name: envFitnessTimeScale, Value: scale}}
}

// declaredPerIterationTimeout is spec.perIterationTimeout, or its default.
func declaredPerIterationTimeout(suite *kubemootv1alpha1.CrewFitnessSuite) time.Duration {
	if suite.Spec.PerIterationTimeout != nil {
		return suite.Spec.PerIterationTimeout.Duration
	}
	return defaultPerIterationTimeout
}

// scaledPerIterationTimeout is the per-iteration timeout with the scale applied. A
// scale below 1 never takes it under the declared value: the fixed costs of an
// iteration do not shrink with the scale.
func scaledPerIterationTimeout(suite *kubemootv1alpha1.CrewFitnessSuite) time.Duration {
	declared := declaredPerIterationTimeout(suite)
	scale, err := fitnessscript.ParseTimeScale(suite.Status.TimeScale)
	if err != nil {
		return declared
	}
	return max(declared, fitnessscript.ScaleDuration(declared, scale))
}

// ensureTimeScale resolves and records the scale of a running suite that has none: a
// suite already running when the operator was upgraded started without one. Its
// runs get the scale from the first tick on, and its scenario rows their limits. An
// invalid cluster default leaves the default scale of 1. The caller saves status.
func (r *CrewFitnessSuiteReconciler) ensureTimeScale(ctx context.Context, suite *kubemootv1alpha1.CrewFitnessSuite) {
	if suite.Status.TimeScale != "" {
		return
	}
	scale, err := r.suiteTimeScale(suite)
	if err != nil {
		logf.FromContext(ctx).Info("time scale not resolved for a running suite; using 1", "suite", suite.Name, "err", err.Error())
		scale = fitnessscript.DefaultTimeScale
	}
	suite.Status.TimeScale = scale
	r.recordScenarioLimits(ctx, suite)
}

// scenarioLimits turns a scenario's time gates, scaled, into the status row form.
func scenarioLimits(ft fitnessscript.FitnessTest, scale float64) *kubemootv1alpha1.ScenarioLimits {
	limits := ft.Limits(scale)
	out := &kubemootv1alpha1.ScenarioLimits{
		MaxDuration:          metav1.Duration{Duration: limits.MaxDuration},
		ReferenceMaxDuration: metav1.Duration{Duration: ft.ReferenceMaxDuration()},
	}
	for _, secs := range limits.Within {
		out.WithinSeconds = append(out.WithinSeconds, int32(min(secs, 1<<30)))
	}
	return out
}

// recordScenarioLimits sets the effective time gates on each scenario row of
// status.scenarios. A scenario whose text cannot be read now keeps no limits: the
// run reports them when it can, and never fails for the lack.
func (r *CrewFitnessSuiteReconciler) recordScenarioLimits(ctx context.Context, suite *kubemootv1alpha1.CrewFitnessSuite) {
	scale, err := fitnessscript.ParseTimeScale(suite.Status.TimeScale)
	if err != nil {
		return
	}
	byName := map[string]*kubemootv1alpha1.ScenarioLimits{}
	for _, s := range suite.Spec.Scripts {
		content, err := r.scriptContent(ctx, suite.Namespace, s)
		if err != nil {
			continue
		}
		byName[statusName(s.TestRef)] = scenarioLimits(fitnessscript.ParseFitnessTest(content), scale)
	}
	for i := range suite.Status.Scenarios {
		suite.Status.Scenarios[i].Limits = byName[suite.Status.Scenarios[i].Name]
	}
}

// keepScenarioLimits copies the limits of the rows already on status onto freshly
// rolled-up rows, which are rebuilt from results on every tick and carry none.
func keepScenarioLimits(old, rows []kubemootv1alpha1.SuiteScenarioResult) {
	limits := make(map[string]*kubemootv1alpha1.ScenarioLimits, len(old))
	for _, row := range old {
		if row.Limits != nil {
			limits[row.Name] = row.Limits
		}
	}
	for i := range rows {
		if rows[i].Limits == nil {
			rows[i].Limits = limits[rows[i].Name]
		}
	}
}
