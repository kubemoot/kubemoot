package controller

import (
	"context"
	"errors"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// fakePurger records every trial scope erased as "crew/trial". It has no way to erase a crew's own
// scope, as the real interface has none.
type fakePurger struct {
	prefixes []string
	err      error
}

func (p *fakePurger) Namespace() string { return testCrewTest }

func (p *fakePurger) EraseTrial(_ context.Context, crew, trial string) error {
	p.prefixes = append(p.prefixes, crew+"/"+trial)
	return p.err
}

func trialSuite(iterations int32) *kubemootv1alpha1.CrewFitnessSuite {
	return &kubemootv1alpha1.CrewFitnessSuite{
		ObjectMeta: metav1.ObjectMeta{Name: testBaseline, Namespace: testCrewTest},
		Spec: kubemootv1alpha1.CrewFitnessSuiteSpec{
			SkipToolSmoke: true,
			CrewRef:       testCrewName, Iterations: iterations, Scripts: scripts("a"),
		},
		Status: kubemootv1alpha1.CrewFitnessSuiteStatus{RunID: testDeadbeef},
	}
}

func trialReconciler(t *testing.T, p MemoryPurger) (*CrewFitnessSuiteReconciler, client.Client) {
	t.Helper()
	scheme := reapScheme(t)
	cli := fake.NewClientBuilder().WithScheme(scheme).Build()
	return &CrewFitnessSuiteReconciler{Client: cli, Scheme: scheme, MemoryStore: fixedStore[MemoryPurger](p)}, cli
}

func TestTrialIsolationDefaultsToPerTrial(t *testing.T) {
	suite := trialSuite(2)
	if trialIsolation(suite) != kubemootv1alpha1.FitnessTrialIsolationPerTrial || !purgesPerTrial(suite) {
		t.Fatal("an unset trialIsolation must isolate each trial")
	}
}

func TestPurgesPerTrialMatrix(t *testing.T) {
	cases := []struct {
		name  string
		purge *bool
		iso   kubemootv1alpha1.FitnessTrialIsolation
		want  bool
	}{
		{"no fields set", nil, "", true},
		{"explicit per trial", ptr.To(true), kubemootv1alpha1.FitnessTrialIsolationPerTrial, true},
		{caseSuite, nil, kubemootv1alpha1.FitnessTrialIsolationPerSuite, false},
		{casePurgeOff, ptr.To(false), kubemootv1alpha1.FitnessTrialIsolationPerTrial, false},
	}
	for _, c := range cases {
		suite := trialSuite(2)
		suite.Spec.PurgeMemory, suite.Spec.TrialIsolation = c.purge, c.iso
		if got := purgesPerTrial(suite); got != c.want {
			t.Errorf("%s: purgesPerTrial = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestEffectiveConcurrency(t *testing.T) {
	suite := trialSuite(2)
	suite.Spec.Concurrency = 4
	if got := effectiveConcurrency(suite); got != 1 {
		t.Errorf("isolated trials run one at a time, got %d", got)
	}
	suite.Spec.TrialIsolation = kubemootv1alpha1.FitnessTrialIsolationPerSuite
	if got := effectiveConcurrency(suite); got != 4 {
		t.Errorf("shared-memory suite keeps its concurrency, got %d", got)
	}
	suite.Spec.Concurrency = 0
	if got := effectiveConcurrency(suite); got != 1 {
		t.Errorf("unset concurrency is 1, got %d", got)
	}
}

func TestScheduleBatchPurgesBeforeEachTrialAndRunsOne(t *testing.T) {
	p := &fakePurger{}
	r, cli := trialReconciler(t, p)
	suite := trialSuite(3)
	suite.Spec.Concurrency = 3

	if err := r.scheduleBatch(context.Background(), suite, nil, 0); err != nil {
		t.Fatalf("scheduleBatch: %v", err)
	}
	var list kubemootv1alpha1.CrewFitnessList
	if err := cli.List(context.Background(), &list); err != nil || len(list.Items) != 1 {
		t.Fatalf("one trial at a time: got %d children (err %v)", len(list.Items), err)
	}
	if len(p.prefixes) != 1 || p.prefixes[0] != testCrewName+"/"+list.Items[0].Name {
		t.Fatalf("expected one erase of the trial's own scope before the trial, never the crew's, got %v", p.prefixes)
	}
	if _, set := list.Items[0].Annotations[trialScopeAnnotation]; set || trialScopeOf(&list.Items[0]) != list.Items[0].Name {
		t.Fatalf("a PerTrial trial runs in the scope named by its CrewFitness: %v", list.Items[0].Annotations)
	}
	assertNoPurgeWhileInFlight(t, r, suite, p, list.Items)
	// Next trial after the first finished: purge again.
	done := list.Items
	done[0].Status.Phase = kubemootv1alpha1.CrewFitnessPhasePassed
	if err := r.scheduleBatch(context.Background(), suite, done, 0); err != nil {
		t.Fatalf("scheduleBatch: %v", err)
	}
	if len(p.prefixes) != 2 {
		t.Errorf("second trial must follow a second purge, got %d", len(p.prefixes))
	}
}

// assertNoPurgeWhileInFlight checks that a trial in flight blocks the next one and no purge happens meanwhile.
func assertNoPurgeWhileInFlight(t *testing.T, r *CrewFitnessSuiteReconciler, suite *kubemootv1alpha1.CrewFitnessSuite, p *fakePurger, items []kubemootv1alpha1.CrewFitness) {
	t.Helper()
	before := len(p.prefixes)
	if err := r.scheduleBatch(context.Background(), suite, items, 1); err != nil {
		t.Fatalf("scheduleBatch: %v", err)
	}
	if len(p.prefixes) != before {
		t.Errorf("must not purge while a trial is in flight, purges: %v", p.prefixes)
	}
}

func TestScheduleBatchDoesNotCreateTrialWhenPurgeFails(t *testing.T) {
	p := &fakePurger{err: errors.New("store down")}
	r, cli := trialReconciler(t, p)
	err := r.scheduleBatch(context.Background(), trialSuite(2), nil, 0)
	if err == nil || !strings.Contains(err.Error(), "store down") {
		t.Fatalf("want the purge error, got %v", err)
	}
	var list kubemootv1alpha1.CrewFitnessList
	_ = cli.List(context.Background(), &list)
	if len(list.Items) != 0 {
		t.Fatalf("a trial must not start on unpurged memory, got %d", len(list.Items))
	}
}

func TestScheduleBatchPerSuiteNeverPurges(t *testing.T) {
	p := &fakePurger{}
	r, cli := trialReconciler(t, p)
	suite := trialSuite(3)
	suite.Spec.TrialIsolation = kubemootv1alpha1.FitnessTrialIsolationPerSuite
	suite.Spec.Concurrency = 2
	if err := r.scheduleBatch(context.Background(), suite, nil, 0); err != nil {
		t.Fatal(err)
	}
	var list kubemootv1alpha1.CrewFitnessList
	_ = cli.List(context.Background(), &list)
	if len(list.Items) != 2 || len(p.prefixes) != 0 {
		t.Errorf("PerSuite: want 2 trials and no purge, got %d trials, %v", len(list.Items), p.prefixes)
	}
}

func TestPurgeBeforeTrialWithoutAStoreIsSkipped(t *testing.T) {
	r, _ := trialReconciler(t, nil)
	if err := r.purgeBeforeTrial(context.Background(), trialSuite(2), "t-0"); err != nil {
		t.Fatalf("no store: the condition reports it, the suite still runs: %v", err)
	}
}

func TestTrialsIndependentCondition(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*kubemootv1alpha1.CrewFitnessSuite)
		purger MemoryPurger
		status metav1.ConditionStatus
		reason string
	}{
		{"no fields set", func(*kubemootv1alpha1.CrewFitnessSuite) {}, &fakePurger{}, metav1.ConditionTrue, reasonPerTrialPurge},
		{caseSuite, func(s *kubemootv1alpha1.CrewFitnessSuite) {
			s.Spec.TrialIsolation = kubemootv1alpha1.FitnessTrialIsolationPerSuite
		}, &fakePurger{}, metav1.ConditionFalse, reasonSharedMemory},
		{casePurgeOff, func(s *kubemootv1alpha1.CrewFitnessSuite) { s.Spec.PurgeMemory = ptr.To(false) },
			&fakePurger{}, metav1.ConditionFalse, reasonPurgeDisabled},
		{"no purger", func(*kubemootv1alpha1.CrewFitnessSuite) {}, nil, metav1.ConditionFalse, reasonNoMemoryStore},
	}
	for _, c := range cases {
		r := &CrewFitnessSuiteReconciler{MemoryStore: fixedStore[MemoryPurger](c.purger)}
		suite := trialSuite(2)
		c.mutate(suite)
		r.recordTrialIsolation(suite)
		got := meta.FindStatusCondition(suite.Status.Conditions, kubemootv1alpha1.ConditionTrialsIndependent)
		if got == nil || got.Status != c.status || got.Reason != c.reason {
			t.Errorf("%s: got %+v, want %s/%s", c.name, got, c.status, c.reason)
		}
	}
}

func TestTrialsIndependentConditionSaysConcurrencyIgnored(t *testing.T) {
	r := &CrewFitnessSuiteReconciler{MemoryStore: fixedStore[MemoryPurger](&fakePurger{})}
	suite := trialSuite(2)
	suite.Spec.Concurrency = 3
	got := r.trialsIndependentCondition(suite)
	if !strings.Contains(got.Message, "concurrency 3 does not apply") {
		t.Errorf("message must say the concurrency is not used: %q", got.Message)
	}
}

// staleCacheClient lists no CrewFitness from the cache, as an informer that has not
// yet seen a child created on the previous tick.
func staleCacheClient(cli client.WithWatch) client.Client {
	return interceptor.NewClient(cli, interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if _, ok := list.(*kubemootv1alpha1.CrewFitnessList); ok {
				return nil
			}
			return c.List(ctx, list, opts...)
		},
	})
}

func TestAdvanceRunningDoesNotPurgeWhileATrialRunsUnseenByTheCache(t *testing.T) {
	p := &fakePurger{}
	scheme := reapScheme(t)
	suite := trialSuite(3)
	suite.Spec.Concurrency = 1
	suite.Status.Phase = kubemootv1alpha1.CrewFitnessSuitePhaseRunning
	suite.Status.IterationsTotal = 3
	live := childCR(iterationCRName(testDeadbeef, 0, 1), testBaseline)
	live.Labels[suiteIterationIndexLabel] = "1"
	live.Labels[suiteScriptIndexLabel] = "0"
	live.Status.Phase = kubemootv1alpha1.CrewFitnessPhaseRunning
	base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(suite, live).
		WithStatusSubresource(&kubemootv1alpha1.CrewFitnessSuite{}).Build()
	r := &CrewFitnessSuiteReconciler{Client: staleCacheClient(base), APIReader: base, Scheme: scheme, MemoryStore: fixedStore[MemoryPurger](p)}

	if _, err := r.advanceRunning(context.Background(), suite); err != nil {
		t.Fatalf("advanceRunning: %v", err)
	}
	if len(p.prefixes) != 0 {
		t.Fatalf("a trial's memory was erased while trial 1 was running: %v", p.prefixes)
	}
	var list kubemootv1alpha1.CrewFitnessList
	_ = base.List(context.Background(), &list)
	if len(list.Items) != 1 {
		t.Fatalf("no second trial may start while one is in flight, got %d", len(list.Items))
	}
}

func TestAdvanceRunningRecordsAFailedEraseOnTheCondition(t *testing.T) {
	p := &fakePurger{err: errors.New("store down")}
	scheme := reapScheme(t)
	suite := trialSuite(2)
	suite.Status.Phase = kubemootv1alpha1.CrewFitnessSuitePhaseRunning
	suite.Status.IterationsTotal = 2
	base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(suite).
		WithStatusSubresource(&kubemootv1alpha1.CrewFitnessSuite{}).Build()
	r := &CrewFitnessSuiteReconciler{Client: base, APIReader: base, Scheme: scheme, MemoryStore: fixedStore[MemoryPurger](p)}

	if _, err := r.advanceRunning(context.Background(), suite); err == nil {
		t.Fatal("a failed clear must be retried")
	}
	got := &kubemootv1alpha1.CrewFitnessSuite{}
	if err := base.Get(context.Background(), client.ObjectKeyFromObject(suite), got); err != nil {
		t.Fatal(err)
	}
	c := meta.FindStatusCondition(got.Status.Conditions, kubemootv1alpha1.ConditionTrialsIndependent)
	if c == nil || c.Status != metav1.ConditionFalse || c.Reason != reasonPurgeFailed || !strings.Contains(c.Message, "store down") {
		t.Fatalf("condition = %+v", c)
	}

	p.err = nil // the bus recovers
	if _, err := r.advanceRunning(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	c = meta.FindStatusCondition(got.Status.Conditions, kubemootv1alpha1.ConditionTrialsIndependent)
	if c == nil || c.Status != metav1.ConditionTrue {
		t.Fatalf("the condition must recover, got %+v", c)
	}
}

func TestTrialScopeAnnotationsFollowTheSuiteSettings(t *testing.T) {
	cases := []struct {
		name  string
		purge *bool
		iso   kubemootv1alpha1.FitnessTrialIsolation
		want  map[string]string
	}{
		{"per trial: the CrewFitness's own scope, nothing stamped", nil, "", nil},
		{"per suite: the suite's scope", nil, kubemootv1alpha1.FitnessTrialIsolationPerSuite,
			map[string]string{trialScopeAnnotation: testBaseline}},
		{"purge off: the crew's own memory, as asked", ptr.To(false), "", map[string]string{trialScopeAnnotation: ""}},
		{"purge off and per suite: still the crew's own", ptr.To(false), kubemootv1alpha1.FitnessTrialIsolationPerSuite,
			map[string]string{trialScopeAnnotation: ""}},
	}
	for _, c := range cases {
		suite := trialSuite(2)
		suite.Spec.PurgeMemory, suite.Spec.TrialIsolation = c.purge, c.iso
		got := buildIterationCR(suite, &nextIteration{crName: "cr-1"})
		if len(got.Annotations) != len(c.want) || (len(c.want) > 0 && got.Annotations[trialScopeAnnotation] != c.want[trialScopeAnnotation]) {
			t.Errorf("%s: annotations %v, want %v", c.name, got.Annotations, c.want)
		}
	}
}

func TestTrialScopeOfAnUnstampedCrewFitnessIsItsName(t *testing.T) {
	cf := &kubemootv1alpha1.CrewFitness{ObjectMeta: metav1.ObjectMeta{Name: "cf-1"}}
	if trialScopeOf(cf) != "cf-1" || !ownsTrialScope(cf) {
		t.Fatal("a standalone CrewFitness runs in a scope of its own")
	}
	cf.Annotations = map[string]string{trialScopeAnnotation: ""}
	if trialScopeOf(cf) != "" || ownsTrialScope(cf) {
		t.Fatal("an empty annotation means the crew's own memory")
	}
	cf.Annotations[trialScopeAnnotation] = testBaseline
	if trialScopeOf(cf) != testBaseline || ownsTrialScope(cf) {
		t.Fatal("a shared scope belongs to its suite, not to one CrewFitness")
	}
}

// The crew's own memory is never what a run erases: PerSuite erases the suite's scope once at the start,
// PerTrial erases nothing at the start, and purgeMemory false erases nothing at all.
func TestColdStartErasesOnlyTheSuitesSharedScope(t *testing.T) {
	for name, c := range map[string]struct {
		purge *bool
		iso   kubemootv1alpha1.FitnessTrialIsolation
		want  []string
	}{
		"per trial":        {nil, "", nil},
		caseSuite:          {nil, kubemootv1alpha1.FitnessTrialIsolationPerSuite, []string{testCrewName + "/" + testBaseline}},
		casePurgeOff:       {ptr.To(false), "", nil},
		"purge off, suite": {ptr.To(false), kubemootv1alpha1.FitnessTrialIsolationPerSuite, nil},
	} {
		p := &fakePurger{}
		r, _ := trialReconciler(t, p)
		suite := trialSuite(2)
		suite.Spec.PurgeMemory, suite.Spec.TrialIsolation = c.purge, c.iso
		r.coldStart(context.Background(), suite)
		if strings.Join(p.prefixes, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s: erased %v, want %v", name, p.prefixes, c.want)
		}
	}
	// A store that fails, or none at all, never fails the suite.
	r, _ := trialReconciler(t, &fakePurger{err: errors.New("store down")})
	suite := trialSuite(2)
	suite.Spec.TrialIsolation = kubemootv1alpha1.FitnessTrialIsolationPerSuite
	r.coldStart(context.Background(), suite)
	r, _ = trialReconciler(t, nil)
	r.coldStart(context.Background(), suite)
}

func TestTrialsIndependentConditionSaysTheCrewsMemoryIsNotDeleted(t *testing.T) {
	r := &CrewFitnessSuiteReconciler{MemoryStore: fixedStore[MemoryPurger](&fakePurger{})}
	got := r.trialsIndependentCondition(trialSuite(2))
	if got.Reason != reasonPerTrialPurge || got.Status != metav1.ConditionTrue ||
		!strings.Contains(got.Message, "own memory is not deleted") || strings.Contains(got.Message, "is deleted before") {
		t.Errorf("the message must say the crew's memory is left alone: %+v", got)
	}
}

func TestSuiteDeletionErasesTheSharedScopeAndAFailureHoldsIt(t *testing.T) {
	scheme := reapScheme(t)
	suite := trialSuite(2)
	suite.Spec.TrialIsolation = kubemootv1alpha1.FitnessTrialIsolationPerSuite
	suite.Finalizers = []string{crewFitnessSuiteFinalizer}
	now := metav1.Now()
	suite.DeletionTimestamp = &now
	p := &fakePurger{err: errors.New("store down")}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(suite).Build()
	r := &CrewFitnessSuiteReconciler{Client: cli, Scheme: scheme, MemoryStore: fixedStore[MemoryPurger](p)}
	if _, err := r.finalizeSuite(context.Background(), suite); err == nil || !strings.Contains(err.Error(), "store down") {
		t.Fatalf("an unreachable store holds the deletion: %v", err)
	}
	p.err = nil
	if _, err := r.finalizeSuite(context.Background(), suite); err != nil {
		t.Fatal(err)
	}
	want := testCrewName + "/" + testBaseline
	if len(p.prefixes) != 2 || p.prefixes[1] != want {
		t.Fatalf("erased %v, want the suite's scope %s", p.prefixes, want)
	}
	// PerTrial suites erase nothing at the suite's deletion: each trial ended its own.
	perTrial := trialSuite(2)
	perTrial.Finalizers = []string{crewFitnessSuiteFinalizer}
	perTrial.DeletionTimestamp = &now
	q := &fakePurger{}
	cli2 := fake.NewClientBuilder().WithScheme(scheme).WithObjects(perTrial).Build()
	r2 := &CrewFitnessSuiteReconciler{Client: cli2, Scheme: scheme, MemoryStore: fixedStore[MemoryPurger](q)}
	if _, err := r2.finalizeSuite(context.Background(), perTrial); err != nil || len(q.prefixes) != 0 {
		t.Fatalf("PerTrial: %v, erased %v", err, q.prefixes)
	}
}

// Names of the isolation cases the tests below share, and of a second container the Job template carries.
const (
	caseSuite    = "per suite"
	casePurgeOff = "purge off"
	sidecarName  = "sidecar"
)
