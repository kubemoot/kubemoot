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
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/fitnessrealm"
	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
)

const scaleTwoPointFive = "2.5"

const scaleTestScenario = `DESCRIPTION scaled
DEFINE CONST MAX_DURATION AS 600 seconds
DEFINE CONST QUESTION AS "q"
ASSERT(SSE stream emits "thread_found" event within 30 seconds)
ASSERT(synthesis is non-empty)
`

func configWithScale(scale string) *ConfigCache {
	cache := NewConfigCache()
	cache.Update(&kubemootv1alpha1.KubemootConfig{Spec: kubemootv1alpha1.KubemootConfigSpec{
		Fitness: &kubemootv1alpha1.FitnessConfig{TimeScale: scale},
	}})
	return cache
}

func TestResolveTimeScalePrecedence(t *testing.T) {
	cases := []struct{ own, fallback, want string }{
		{"", "", "1"},
		{"", "3", "3"},
		{"2.50", "3", scaleTwoPointFive},
		{"1", "3", "1"},
	}
	for _, c := range cases {
		got, err := resolveTimeScale(c.own, c.fallback)
		if err != nil || got != c.want {
			t.Errorf("resolveTimeScale(%q, %q) = %q, %v; want %q", c.own, c.fallback, got, err, c.want)
		}
	}
	for _, bad := range []string{"0", "-2", "words", "1e2"} {
		if _, err := resolveTimeScale(bad, ""); err == nil {
			t.Errorf("resolveTimeScale(%q) must fail", bad)
		}
		if _, err := resolveTimeScale("", bad); err == nil {
			t.Errorf("a bad cluster default %q must fail, not run at the wrong scale", bad)
		}
	}
}

func TestClusterDefaultTimeScale(t *testing.T) {
	if got := NewConfigCache().GetFitnessTimeScale(); got != "" {
		t.Errorf("no config has no default, got %q", got)
	}
	var nilCache *ConfigCache
	if got := nilCache.GetFitnessTimeScale(); got != "" {
		t.Errorf("a nil cache has no default, got %q", got)
	}
	if got := configWithScale("4").GetFitnessTimeScale(); got != "4" {
		t.Errorf("default = %q, want 4", got)
	}
}

func configWithScales(cluster, fitness string) *ConfigCache {
	cache := NewConfigCache()
	spec := kubemootv1alpha1.KubemootConfigSpec{TimeScale: cluster}
	if fitness != "" {
		spec.Fitness = &kubemootv1alpha1.FitnessConfig{TimeScale: fitness}
	}
	cache.Update(&kubemootv1alpha1.KubemootConfig{Spec: spec})
	return cache
}

// TestFitnessTimeScalePrecedence pins the whole order: run, suite, spec.fitness.timeScale,
// the cluster-wide spec.timeScale, then 1.
func TestFitnessTimeScalePrecedence(t *testing.T) {
	cases := []struct{ name, run, suite, fitness, cluster, want string }{
		{"no scale anywhere", "", "", "", "", "1"},
		{"cluster only", "", "", "", "2", "2"},
		{"the default value 1 of the cluster", "", "", "", "1", "1"},
		{"fitness overrides cluster", "", "", "3", "2", "3"},
		{"suite overrides both", "", "4", "3", "2", "4"},
		{"run overrides all", "5", "4", "3", "2", "5"},
		{"suite child carries the suite's scale", "4", "", "3", "2", "4"},
	}
	for _, c := range cases {
		cache := configWithScales(c.cluster, c.fitness)
		suite := &kubemootv1alpha1.CrewFitnessSuite{Spec: kubemootv1alpha1.CrewFitnessSuiteSpec{TimeScale: c.suite}}
		sr := &CrewFitnessSuiteReconciler{ConfigCache: cache}
		if got, err := sr.suiteTimeScale(suite); err != nil || got != resolveOr(c.suite, c.fitness, c.cluster) {
			t.Errorf("%s: suite scale = %q, %v", c.name, got, err)
		}
		cf := &kubemootv1alpha1.CrewFitness{Spec: kubemootv1alpha1.CrewFitnessSpec{TimeScale: firstSet(c.run, c.suite)}}
		rr := &CrewFitnessReconciler{ConfigCache: cache}
		if got, err := rr.runnerTimeScale(cf); err != nil || got != c.want {
			t.Errorf("%s: run scale = %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}

func firstSet(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// resolveOr is the expected suite scale: the suite's own, else fitness, else cluster, else 1.
func resolveOr(suite, fitness, cluster string) string {
	if v := firstSet(suite, firstSet(fitness, cluster)); v != "" {
		return v
	}
	return "1"
}

func TestClusterTimeScaleAloneIsTheFitnessDefault(t *testing.T) {
	if got := configWithScales("2", "").GetFitnessTimeScale(); got != "2" {
		t.Errorf("fitness default with only spec.timeScale = %q, want 2", got)
	}
	if got := configWithScales("2", "6").GetFitnessTimeScale(); got != "6" {
		t.Errorf("spec.fitness.timeScale must override spec.timeScale, got %q", got)
	}
}

func TestValidateSuiteSpecRejectsABadTimeScale(t *testing.T) {
	suite := trialSuite(1)
	suite.Spec.Scripts = []kubemootv1alpha1.SuiteScript{{TestRef: "a", TestContent: scaleTestScenario}}
	for _, bad := range []string{"0", "-1", "quick", "1,5"} {
		suite.Spec.TimeScale = bad
		if err := validateSuiteSpec(suite); err == nil || !strings.Contains(err.Error(), "spec.timeScale") {
			t.Errorf("timeScale %q: want a spec.timeScale error, got %v", bad, err)
		}
	}
	for _, ok := range []string{"", "1", scaleTwoPointFive, "0.75"} {
		suite.Spec.TimeScale = ok
		if err := validateSuiteSpec(suite); err != nil {
			t.Errorf("timeScale %q should be valid: %v", ok, err)
		}
	}
}

func startedScaledSuite(t *testing.T) *kubemootv1alpha1.CrewFitnessSuite {
	t.Helper()
	suite := tierSuite("", kubemootv1alpha1.SuiteScript{TestRef: "a", TestContent: scaleTestScenario})
	suite.Spec.TimeScale = scaleTwoPointFive
	r := tierReconciler(t, suite)
	r.ConfigCache = configWithScale("9")
	if _, err := r.startSuite(context.Background(), suite); err != nil {
		t.Fatal(err)
	}
	return reload(t, r)
}

func TestStartSuiteResolvesTheScaleFromItsOwnSpecFirst(t *testing.T) {
	got := startedScaledSuite(t)
	if got.Status.TimeScale != scaleTwoPointFive {
		t.Errorf("status.timeScale = %q, want the suite's own 2.5 over the cluster 9", got.Status.TimeScale)
	}
	if got.Status.Realm != nil && got.Status.Realm.Start != nil && got.Status.Realm.Start.TimeScale != scaleTwoPointFive {
		t.Errorf("realm scale = %q", got.Status.Realm.Start.TimeScale)
	}
}

func TestStartSuiteShowsEachScenarioLimits(t *testing.T) {
	got := startedScaledSuite(t)
	if len(got.Status.Scenarios) != 1 || got.Status.Scenarios[0].Limits == nil {
		t.Fatalf("scenario limits not shown: %+v", got.Status.Scenarios)
	}
	l := got.Status.Scenarios[0].Limits
	if l.MaxDuration.Duration != 1500*time.Second || l.ReferenceMaxDuration.Duration != 600*time.Second {
		t.Errorf("limits = %+v, want 1500s scaled from 600s", l)
	}
	if len(l.WithinSeconds) != 1 || l.WithinSeconds[0] != 75 {
		t.Errorf("within = %v, want [75]", l.WithinSeconds)
	}
}

func TestStartSuiteUsesTheClusterDefaultThenOne(t *testing.T) {
	for _, c := range []struct {
		cache *ConfigCache
		want  string
	}{{configWithScale("4"), "4"}, {NewConfigCache(), "1"}, {nil, "1"}} {
		suite := tierSuite("", kubemootv1alpha1.SuiteScript{TestRef: "a", TestContent: scaleTestScenario})
		r := tierReconciler(t, suite)
		r.ConfigCache = c.cache
		if _, err := r.startSuite(context.Background(), suite); err != nil {
			t.Fatal(err)
		}
		if got := reload(t, r).Status.TimeScale; got != c.want {
			t.Errorf("status.timeScale = %q, want %q", got, c.want)
		}
	}
}

func TestStartSuiteRejectsAnInvalidClusterDefault(t *testing.T) {
	suite := tierSuite("", kubemootv1alpha1.SuiteScript{TestRef: "a", TestContent: scaleTestScenario})
	r := tierReconciler(t, suite)
	r.ConfigCache = configWithScale("0")
	if _, err := r.startSuite(context.Background(), suite); err != nil {
		t.Fatal(err)
	}
	if got := reload(t, r); got.Status.Phase != kubemootv1alpha1.CrewFitnessSuitePhaseError || got.Status.IterationsTotal != 0 {
		t.Errorf("an invalid scale must fail the suite before any run: %+v", got.Status)
	}
}

func TestScenarioLimitsSurviveTheRollupEveryTickRebuilds(t *testing.T) {
	suite := tierSuite("", kubemootv1alpha1.SuiteScript{TestRef: "a", TestContent: scaleTestScenario})
	suite.Status.Scenarios = []kubemootv1alpha1.SuiteScenarioResult{{Name: "a", Limits: &kubemootv1alpha1.ScenarioLimits{
		MaxDuration: metav1.Duration{Duration: time.Minute},
	}}}
	setScenarioRollup(suite, scenarioResults(suite.Spec.Scripts, nil))
	if suite.Status.Scenarios[0].Limits == nil || suite.Status.Scenarios[0].Limits.MaxDuration.Duration != time.Minute {
		t.Errorf("limits lost on a tick: %+v", suite.Status.Scenarios[0])
	}
}

func TestIterationCRCarriesTheSuiteScale(t *testing.T) {
	suite := trialSuite(1)
	suite.Spec.TimeScale = "7" // the spec may change mid-run; the run keeps what it started with
	suite.Status.TimeScale = "2"
	next := &nextIteration{crName: "c", script: kubemootv1alpha1.SuiteScript{TestRef: "x", TestContent: scaleTestScenario}}
	if got := buildIterationCR(suite, next).Spec.TimeScale; got != "2" {
		t.Errorf("child timeScale = %q, want the resolved 2", got)
	}
}

func jobScaleEnv(t *testing.T, cf *kubemootv1alpha1.CrewFitness, cache *ConfigCache) (string, bool) {
	t.Helper()
	r := &CrewFitnessReconciler{ConfigCache: cache}
	job := r.buildJob(cf, "j", "http://gw", "k", "cm")
	for _, e := range job.Spec.Template.Spec.Containers[0].Env {
		if e.Name == envFitnessTimeScale {
			return e.Value, true
		}
	}
	return "", false
}

func TestRunnerGetsTheScaleInItsEnv(t *testing.T) {
	cf := &kubemootv1alpha1.CrewFitness{
		ObjectMeta: metav1.ObjectMeta{Name: "x", Namespace: "ns"},
		Spec:       kubemootv1alpha1.CrewFitnessSpec{CrewRef: "c", TimeScale: "3"},
	}
	if v, ok := jobScaleEnv(t, cf, configWithScale("9")); !ok || v != "3" {
		t.Errorf("env = %q, %v; want the run's own 3", v, ok)
	}
	cf.Spec.TimeScale = ""
	if v, ok := jobScaleEnv(t, cf, configWithScale("9")); !ok || v != "9" {
		t.Errorf("env = %q, %v; want the cluster default 9", v, ok)
	}
	// With no scale anywhere the runner gets "1": the limits as declared.
	if v, ok := jobScaleEnv(t, cf, NewConfigCache()); !ok || v != "1" {
		t.Errorf("env = %q, %v; want 1", v, ok)
	}
}

func TestStartTestRejectsAnInvalidScaleBeforeAnyJob(t *testing.T) {
	r := &CrewFitnessReconciler{ConfigCache: NewConfigCache()}
	cf := &kubemootv1alpha1.CrewFitness{Spec: kubemootv1alpha1.CrewFitnessSpec{TimeScale: "0"}}
	if _, err := r.runnerTimeScale(cf); err == nil {
		t.Error("a zero scale must be rejected")
	}
}

func TestPerIterationTimeoutScales(t *testing.T) {
	suite := trialSuite(1)
	if got := scaledPerIterationTimeout(suite); got != defaultPerIterationTimeout {
		t.Errorf("no scale, no timeout declared: %v, want the 10m default", got)
	}
	suite.Spec.PerIterationTimeout = &metav1.Duration{Duration: 4 * time.Minute}
	suite.Status.TimeScale = scaleTwoPointFive
	if got := scaledPerIterationTimeout(suite); got != 10*time.Minute {
		t.Errorf("4m at 2.5 = %v, want 10m", got)
	}
	suite.Status.TimeScale = "1"
	if got := scaledPerIterationTimeout(suite); got != 4*time.Minute {
		t.Errorf("scale 1 must not change the timeout: %v", got)
	}
}

// The safety nets that are not gates keep their values at any scale.
func TestInternalTimeoutsAreNotScaled(t *testing.T) {
	if endpointWaitDeadline != 3*time.Minute || toolSmokeTotalTimeout != 3*time.Minute ||
		toolSmokeDefaultTimeout != 5*time.Second || toolSmokeListTimeout != 10*time.Second ||
		toolSmokeMaxTimeout != 60*time.Second || judgeStatusWriteTimeout != 30*time.Second {
		t.Error("an internal safety timeout changed; they are not time gates and must not scale")
	}
}

func TestRealmRecordsTheScaleAndDigestChangesWithIt(t *testing.T) {
	suite := realmSuite("s")
	at := func(scale string) *kubemootv1alpha1.RealmSnapshot {
		suite.Status.TimeScale = scale
		return buildRealmSnapshot(realmInputs{suite: suite})
	}
	one, slow, same := at("1"), at("2.5"), at("2.5")
	if slow.TimeScale != "2.5" || one.TimeScale != "1" {
		t.Errorf("snapshot scales = %q, %q", one.TimeScale, slow.TimeScale)
	}
	d1, d2, d3 := fitnessrealm.DigestsOf(one), fitnessrealm.DigestsOf(slow), fitnessrealm.DigestsOf(same)
	if d1.TimeScale == d2.TimeScale {
		t.Error("runs at different scales must not digest alike")
	}
	if d2.TimeScale != d3.TimeScale || len(fitnessrealm.DifferingParts(d2, d3)) != 0 {
		t.Error("runs at the same scale must compare equal")
	}
	if parts := fitnessrealm.DifferingParts(d1, d2); len(parts) != 1 || parts[0] != fitnessrealm.PartTimeScale {
		t.Errorf("the differing part must be the time scale, got %v", parts)
	}
	if got := at("").TimeScale; got != "1" {
		t.Errorf("a suite with no resolved scale ran at the default, got %q", got)
	}
}

func TestRecordedRealmCarriesTheScale(t *testing.T) {
	suite := realmSuite("s")
	suite.Status.TimeScale = scaleTwoPointFive
	cli, scheme := realmClient(t, &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: realmCrew, Namespace: realmNS}})
	r := &CrewFitnessSuiteReconciler{Client: cli, Scheme: scheme}
	r.recordRealmStart(context.Background(), suite)
	if suite.Status.Realm == nil || suite.Status.Realm.Start.TimeScale != "2.5" || suite.Status.Realm.Digests.TimeScale == "" {
		t.Fatalf("realm lacks the scale: %+v", suite.Status.Realm)
	}
}

func TestCRDsRejectBadScalesAndAcceptGoodOnes(t *testing.T) {
	files, err := filepath.Glob("../../config/crd/bases/kubemoot.ai_*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, file := range files {
		pattern := timeScalePatternOf(t, file)
		if pattern == "" {
			continue
		}
		checked++
		re := regexp.MustCompile(pattern)
		for _, ok := range []string{"1", scaleTwoPointFive, "0.5", "0.05", "0.001", "0.0011", "10", "100.25"} {
			if !re.MatchString(ok) {
				t.Errorf("%s: %q should validate", file, ok)
			}
		}
		for _, bad := range []string{"0", "0.0", "00", "-1", "quick", "", "1e3", "1.", ".5", "1,5", "auto ", "0.0009", "0.0001", "0.000"} {
			if re.MatchString(bad) {
				t.Errorf("%s: %q must be rejected", file, bad)
			}
		}
	}
	if checked != 3 {
		t.Errorf("timeScale is declared on a run, a suite and the cluster config: found %d CRDs", checked)
	}
}

// timeScalePatternOf reads the pattern of the timeScale property from a CRD file.
func timeScalePatternOf(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return findTimeScalePattern(doc)
}

func findTimeScalePattern(node any) string {
	switch v := node.(type) {
	case map[string]any:
		if p := ownTimeScalePattern(v); p != "" {
			return p
		}
		for _, child := range v {
			if p := findTimeScalePattern(child); p != "" {
				return p
			}
		}
	case []any:
		for _, child := range v {
			if p := findTimeScalePattern(child); p != "" {
				return p
			}
		}
	}
	return ""
}

// ownTimeScalePattern is the pattern of a timeScale property held directly by this schema node, or "".
func ownTimeScalePattern(node map[string]any) string {
	ts, ok := node["timeScale"].(map[string]any)
	if !ok {
		return ""
	}
	p, _ := ts["pattern"].(string)
	return p
}

func runningIteration(name, job string, startedAgo time.Duration) *kubemootv1alpha1.CrewFitness {
	started := metav1.NewTime(time.Now().Add(-startedAgo))
	return &kubemootv1alpha1.CrewFitness{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: tierTestNS},
		Spec:       kubemootv1alpha1.CrewFitnessSpec{CrewRef: tierTestCrew},
		Status: kubemootv1alpha1.CrewFitnessStatus{
			Phase: kubemootv1alpha1.CrewFitnessPhaseRunning, StartedAt: &started, JobRef: job,
		},
	}
}

func iterationJob(name string) *batchv1.Job {
	return &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: tierTestNS}}
}

func timeoutSuite(timeout time.Duration, scale string) *kubemootv1alpha1.CrewFitnessSuite {
	suite := tierSuite("", kubemootv1alpha1.SuiteScript{TestRef: "a", TestContent: scaleTestScenario})
	suite.Spec.PerIterationTimeout = &metav1.Duration{Duration: timeout}
	suite.Status.TimeScale = scale
	return suite
}

func TestIterationOverdue(t *testing.T) {
	now := time.Now()
	run := runningIteration("r", "j", 11*time.Minute)
	if !iterationOverdue(run, 10*time.Minute, now) {
		t.Error("a running iteration past the limit is overdue")
	}
	if iterationOverdue(runningIteration("r", "j", time.Minute), 10*time.Minute, now) {
		t.Error("an iteration inside the limit is not overdue")
	}
	run.Status.Phase = kubemootv1alpha1.CrewFitnessPhasePassed
	if iterationOverdue(run, time.Second, now) {
		t.Error("a finished iteration is never overdue")
	}
	pending := runningIteration("p", "", time.Hour)
	pending.Status.StartedAt = nil
	if iterationOverdue(pending, time.Second, now) {
		t.Error("an iteration that has not started has no start to measure from")
	}
}

func TestAnOverdueIterationIsStoppedAndRecordedWithItsLimit(t *testing.T) {
	suite := timeoutSuite(4*time.Minute, scaleTwoPointFive) // limit 10m
	slow := runningIteration("slow", "job-slow", 11*time.Minute)
	fresh := runningIteration("fresh", "job-fresh", time.Minute)
	r := timeoutReconciler(t, slow, fresh, iterationJob("job-slow"), iterationJob("job-fresh"))
	children := []kubemootv1alpha1.CrewFitness{*slow, *fresh}

	progress, err := r.enforceIterationTimeouts(context.Background(), suite, children, summarizeChildren(children))
	if err != nil {
		t.Fatal(err)
	}
	if progress.errored != 1 || progress.inFlight != 1 {
		t.Errorf("progress = %+v, want one errored and one still in flight", progress)
	}
	assertStopped(t, r, slow)
	assertJobs(t, r)
}

func assertStopped(t *testing.T, r *CrewFitnessSuiteReconciler, slow *kubemootv1alpha1.CrewFitness) {
	t.Helper()
	got := &kubemootv1alpha1.CrewFitness{}
	if err := r.Get(context.Background(), client.ObjectKeyFromObject(slow), got); err != nil {
		t.Fatal(err)
	}
	if got.Status.Phase != kubemootv1alpha1.CrewFitnessPhaseError || got.Status.CompletedAt == nil || got.Status.DurationMs < 11*60*1000 {
		t.Errorf("slow iteration not recorded as stopped: %+v", got.Status)
	}
	for _, want := range []string{"timed out", "10m0s", "4m0s", scaleTwoPointFive} {
		if !strings.Contains(got.Status.Error, want) {
			t.Errorf("the result must name the limit; %q missing from %q", want, got.Status.Error)
		}
	}
}

func assertJobs(t *testing.T, r *CrewFitnessSuiteReconciler) {
	t.Helper()
	if err := r.Get(context.Background(), client.ObjectKey{Namespace: tierTestNS, Name: "job-slow"}, &batchv1.Job{}); err == nil {
		t.Error("the stopped iteration's Job must be deleted")
	}
	if err := r.Get(context.Background(), client.ObjectKey{Namespace: tierTestNS, Name: "job-fresh"}, &batchv1.Job{}); err != nil {
		t.Errorf("an iteration inside its limit keeps its Job: %v", err)
	}
}

func TestTheNormalPathNeverReachesTheIterationLimit(t *testing.T) {
	suite := timeoutSuite(10*time.Minute, "1")
	inside := runningIteration("inside", "job-inside", 9*time.Minute)
	r := timeoutReconciler(t, inside, iterationJob("job-inside"))
	children := []kubemootv1alpha1.CrewFitness{*inside}
	before := summarizeChildren(children)
	after, err := r.enforceIterationTimeouts(context.Background(), suite, children, before)
	if err != nil || after != before {
		t.Fatalf("nothing is stopped inside the limit: %+v, %v", after, err)
	}
	// The scale widens the limit: the same age is overdue at scale 1 and not at 2.
	old := runningIteration("old", "job-old", 11*time.Minute)
	if !iterationOverdue(old, scaledPerIterationTimeout(timeoutSuite(10*time.Minute, "1")), time.Now()) ||
		iterationOverdue(old, scaledPerIterationTimeout(timeoutSuite(10*time.Minute, "2")), time.Now()) {
		t.Error("the limit must scale with the time scale")
	}
}

func TestAMissingJobStillRecordsTheTimeout(t *testing.T) {
	suite := timeoutSuite(time.Minute, "1")
	slow := runningIteration("slow", "gone", 5*time.Minute)
	r := timeoutReconciler(t, slow)
	children := []kubemootv1alpha1.CrewFitness{*slow}
	if _, err := r.enforceIterationTimeouts(context.Background(), suite, children, summarizeChildren(children)); err != nil {
		t.Fatal(err)
	}
	if children[0].Status.Phase != kubemootv1alpha1.CrewFitnessPhaseError {
		t.Errorf("phase = %s", children[0].Status.Phase)
	}
}

func timeoutReconciler(t *testing.T, objs ...client.Object) *CrewFitnessSuiteReconciler {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := batchv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&kubemootv1alpha1.CrewFitness{}).Build()
	return &CrewFitnessSuiteReconciler{Client: cli, Scheme: scheme}
}

func withScenarioLimit(suite *kubemootv1alpha1.CrewFitnessSuite, max time.Duration) {
	suite.Status.Scenarios = []kubemootv1alpha1.SuiteScenarioResult{{Name: "a", Limits: &kubemootv1alpha1.ScenarioLimits{
		MaxDuration: metav1.Duration{Duration: max},
	}}}
}

func iterationOf(name string, startedAgo time.Duration) *kubemootv1alpha1.CrewFitness {
	cf := runningIteration(name, "job-"+name, startedAgo)
	cf.Spec.TestRef = "a"
	return cf
}

func TestTheLimitNeverFallsBelowTheDeclaredTimeoutAtASmallScale(t *testing.T) {
	suite := timeoutSuite(10*time.Minute, "0.1")
	if got := scaledPerIterationTimeout(suite); got != 10*time.Minute {
		t.Errorf("scale 0.1 must not shorten the declared 10m, got %v", got)
	}
	withScenarioLimit(suite, 30*time.Second) // MAX_DURATION 300s at scale 0.1
	want := scenarioBudget(30 * time.Second) // three short attempts, still above the declared 10m
	if got := iterationLimit(suite, iterationOf("x", 0)); got != want || got < 10*time.Minute {
		t.Errorf("limit = %v, want %v and never below the declared 10m", got, want)
	}
	// A normal iteration at scale 0.1 spends its fixed waits: it is not killed.
	r := timeoutReconciler(t, iterationOf("x", 4*time.Minute), iterationJob("job-x"))
	children := []kubemootv1alpha1.CrewFitness{*iterationOf("x", 4*time.Minute)}
	if stopped, err := r.stopOverdueIterations(context.Background(), suite, children); err != nil || stopped {
		t.Errorf("a normal iteration at a small scale was stopped: %v, %v", stopped, err)
	}
}

func TestTheLimitFollowsAScenarioLongerThanThePerIterationTimeout(t *testing.T) {
	suite := timeoutSuite(10*time.Minute, "1")
	withScenarioLimit(suite, 30*time.Minute)
	want := 3*(30*time.Minute+fitnessscript.ReadinessWait+fitnessscript.StragglerWait) + 30*time.Second + iterationMargin
	if got := iterationLimit(suite, iterationOf("x", 0)); got != want {
		t.Fatalf("limit = %v, want %v: three attempts of MAX_DURATION plus the fixed waits, the backoff delays and a margin", got, want)
	}
	r := timeoutReconciler(t, iterationOf("x", 20*time.Minute), iterationOf("y", 110*time.Minute), iterationJob("job-x"), iterationJob("job-y"))
	list := &kubemootv1alpha1.CrewFitnessList{}
	if err := r.List(context.Background(), list); err != nil {
		t.Fatal(err)
	}
	children := list.Items // x then y, with the versions the API server holds
	if _, err := r.stopOverdueIterations(context.Background(), suite, children); err != nil {
		t.Fatal(err)
	}
	if children[0].Status.Phase != kubemootv1alpha1.CrewFitnessPhaseRunning {
		t.Error("20m is inside a 30m scenario: it must keep running")
	}
	if children[1].Status.Phase != kubemootv1alpha1.CrewFitnessPhaseError {
		t.Error("110m is past three attempts of the scenario: it must be stopped")
	}
	// A scenario with no recorded limit falls back to the scaled timeout.
	suite.Status.Scenarios = nil
	if got := iterationLimit(suite, iterationOf("x", 0)); got != 10*time.Minute {
		t.Errorf("limit without a scenario row = %v", got)
	}
}

func TestAnIterationWhoseJobHasEndedIsLeftForItsOwnReconcile(t *testing.T) {
	for _, cond := range []batchv1.JobConditionType{batchv1.JobComplete, batchv1.JobFailed} {
		suite := timeoutSuite(time.Minute, "1")
		job := iterationJob("job-x")
		job.Annotations = map[string]string{fitnessResultAnnotation: `[{"raw":"a","passed":true}]`, fitnessQualityAnnotation: "{}"}
		job.Status.Conditions = []batchv1.JobCondition{{Type: cond, Status: corev1.ConditionTrue}}
		r := timeoutReconciler(t, iterationOf("x", time.Hour), job)
		children := []kubemootv1alpha1.CrewFitness{*iterationOf("x", time.Hour)}
		if stopped, err := r.stopOverdueIterations(context.Background(), suite, children); err != nil || stopped {
			t.Fatalf("%s: a finished Job must not be stopped: %v, %v", cond, stopped, err)
		}
		kept := &batchv1.Job{}
		if err := r.Get(context.Background(), client.ObjectKey{Namespace: tierTestNS, Name: "job-x"}, kept); err != nil {
			t.Fatalf("%s: the finished Job and its results must survive: %v", cond, err)
		}
		if kept.Annotations[fitnessResultAnnotation] == "" || children[0].Status.Phase != kubemootv1alpha1.CrewFitnessPhaseRunning {
			t.Errorf("%s: the iteration stays Running for checkJob to record: %+v", cond, children[0].Status)
		}
	}
}

func TestEvidenceOfADeletedJobIsIgnoredOnceTheIterationIsAnError(t *testing.T) {
	cf := iterationOf("x", time.Hour)
	cf.Status.Phase = kubemootv1alpha1.CrewFitnessPhaseError
	cf.Status.Error = "timed out: the iteration ran past the per-iteration limit"
	job := iterationJob("job-x") // a half-written result from a runner stopped mid-write
	job.Annotations = map[string]string{fitnessResultAnnotation: `[{"raw":"a","passed":true}]`, fitnessQualityAnnotation: `{"work":"gather"`}
	job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}
	r := timeoutReconciler(t, cf, job)
	cfr := &CrewFitnessReconciler{Client: r.Client, Scheme: r.Scheme, ConfigCache: NewConfigCache()}
	if _, err := cfr.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(cf)}); err != nil {
		t.Fatal(err)
	}
	got := &kubemootv1alpha1.CrewFitness{}
	if err := r.Get(context.Background(), client.ObjectKeyFromObject(cf), got); err != nil {
		t.Fatal(err)
	}
	if got.Status.Phase != kubemootv1alpha1.CrewFitnessPhaseError || len(got.Status.Assertions) != 0 || got.Status.Quality != nil {
		t.Errorf("a stopped iteration keeps its Error and takes nothing from the Job: %+v", got.Status)
	}
}

func TestARunningSuiteWithoutAScaleResolvesAndRecordsItOnTheFirstTick(t *testing.T) {
	suite := tierSuite("", kubemootv1alpha1.SuiteScript{TestRef: "a", TestContent: scaleTestScenario})
	suite.Status.Scenarios = []kubemootv1alpha1.SuiteScenarioResult{{Name: "a"}}
	r := tierReconciler(t, suite)
	r.ConfigCache = configWithScale("4")
	r.ensureTimeScale(context.Background(), suite)
	if suite.Status.TimeScale != "4" {
		t.Errorf("scale = %q, want the cluster default 4", suite.Status.TimeScale)
	}
	if l := suite.Status.Scenarios[0].Limits; l == nil || l.MaxDuration.Duration != 2400*time.Second {
		t.Errorf("limits = %+v, want 2400s", l)
	}
	suite.Status.TimeScale = "2"
	r.ensureTimeScale(context.Background(), suite)
	if suite.Status.TimeScale != "2" {
		t.Error("a suite that has a scale keeps it")
	}
	bad := tierSuite("", kubemootv1alpha1.SuiteScript{TestRef: "a", TestContent: scaleTestScenario})
	r.ConfigCache = configWithScale("0")
	r.ensureTimeScale(context.Background(), bad)
	if bad.Status.TimeScale != "1" {
		t.Errorf("an invalid default leaves scale 1, got %q", bad.Status.TimeScale)
	}
}

func TestAnIterationBetweenOneAndThreeAttemptsIsNotStopped(t *testing.T) {
	suite := timeoutSuite(10*time.Minute, "1")
	withScenarioLimit(suite, 30*time.Minute)
	oneAttempt := 30*time.Minute + fitnessscript.ReadinessWait + fitnessscript.StragglerWait
	for _, age := range []time.Duration{oneAttempt + time.Minute, 2*oneAttempt + 5*time.Minute, 3*oneAttempt + time.Minute} {
		it := iterationOf("x", age)
		r := timeoutReconciler(t, it, iterationJob("job-x"))
		children := []kubemootv1alpha1.CrewFitness{*it}
		if stopped, err := r.stopOverdueIterations(context.Background(), suite, children); err != nil || stopped {
			t.Errorf("age %v: a Job retrying within its backoff limit was stopped: %v, %v", age, stopped, err)
		}
	}
	if got := jobBackoffDelays(JobBackoffLimit); got != 30*time.Second {
		t.Errorf("backoff delays for %d retries = %v, want 30s", JobBackoffLimit, got)
	}
	if got := jobBackoffDelays(10); got != 34*time.Minute+30*time.Second {
		t.Errorf("each delay is capped at 6m: %v", got)
	}
}

func TestTheJobBackoffLimitIsSharedWithBuildJob(t *testing.T) {
	cf := &kubemootv1alpha1.CrewFitness{ObjectMeta: metav1.ObjectMeta{Name: "x", Namespace: "ns"}, Spec: kubemootv1alpha1.CrewFitnessSpec{CrewRef: "c"}}
	job := (&CrewFitnessReconciler{ConfigCache: NewConfigCache()}).buildJob(cf, "j", "http://gw", "k", "cm")
	if job.Spec.BackoffLimit == nil || *job.Spec.BackoffLimit != JobBackoffLimit {
		t.Errorf("Job backoffLimit = %v, want %d", job.Spec.BackoffLimit, JobBackoffLimit)
	}
}
