/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

// fakeMeter is the budget bucket in memory: one limits and one used record per namespace.
type fakeMeter struct {
	limits map[string]bus.MootBudgetLimits
	used   map[string]bus.MootBudgetUsed
	puts   int
	err    error
}

func newFakeMeter() *fakeMeter {
	return &fakeMeter{limits: map[string]bus.MootBudgetLimits{}, used: map[string]bus.MootBudgetUsed{}}
}

func (f *fakeMeter) Limits(_ context.Context, ns string) (bus.MootBudgetLimits, bool, error) {
	l, ok := f.limits[ns]
	return l, ok, f.err
}

func (f *fakeMeter) PutLimits(_ context.Context, ns string, l bus.MootBudgetLimits) error {
	f.puts++
	f.limits[ns] = l
	return f.err
}

func (f *fakeMeter) DeleteLimits(_ context.Context, ns string) error {
	delete(f.limits, ns)
	return f.err
}

func (f *fakeMeter) DeleteUsed(_ context.Context, ns string) error {
	delete(f.used, ns)
	return f.err
}

func (f *fakeMeter) Used(_ context.Context, ns string) (bus.MootBudgetUsed, bool, error) {
	u, ok := f.used[ns]
	return u, ok, f.err
}

const budgetNS = "budget-team"

func budgetMoot(tokens, accelSeconds int64, window time.Duration) *kubemootv1alpha1.Moot {
	m := mootIn(budgetNS)
	b := &kubemootv1alpha1.MootBudget{Window: &metav1.Duration{Duration: window}}
	if tokens > 0 {
		b.Tokens = &tokens
	}
	if accelSeconds > 0 {
		b.AcceleratorSeconds = &accelSeconds
	}
	m.Spec.Crews = &kubemootv1alpha1.MootCrews{Limits: &kubemootv1alpha1.MootLimits{Budget: b}}
	return m
}

func TestBudgetLimitsOfConvertsSecondsToMillisecondsAndSkipsAMootWithNoBudget(t *testing.T) {
	got, ok := budgetLimitsOf(budgetMoot(1000, 60, time.Hour).EffectiveCrews())
	if !ok || got != (bus.MootBudgetLimits{WindowMs: 3_600_000, Tokens: 1000, AcceleratorMs: 60_000}) {
		t.Errorf("limits = %+v ok=%v", got, ok)
	}
	if _, ok := budgetLimitsOf(mootIn(budgetNS).EffectiveCrews()); ok {
		t.Error("a Moot with no budget asked the meter for limits")
	}
	one, _ := budgetLimitsOf(budgetMoot(0, 5, time.Minute).EffectiveCrews())
	if one.Tokens != 0 || one.AcceleratorMs != 5000 {
		t.Errorf("a budget of one dimension = %+v", one)
	}
}

func syncBudgetOnce(t *testing.T, r *MootReconciler, m *kubemootv1alpha1.Moot) {
	t.Helper()
	if err := r.syncBudgetLimits(context.Background(), m); err != nil {
		t.Fatal(err)
	}
}

func TestSyncBudgetLimitsWritesOnlyOnChange(t *testing.T) {
	meter := newFakeMeter()
	r := &MootReconciler{Meter: meter}
	m := budgetMoot(1000, 0, time.Hour)
	for i := 0; i < 3; i++ {
		syncBudgetOnce(t, r, m)
	}
	if meter.puts != 1 || meter.limits[budgetNS].Tokens != 1000 {
		t.Fatalf("an unchanged budget was written %d times: %+v", meter.puts, meter.limits)
	}
}

// Lowering the limit below the use rewrites the limits and keeps the use and its window.
func TestSyncBudgetLimitsKeepsTheUseWhenTheLimitIsLowered(t *testing.T) {
	meter := newFakeMeter()
	meter.limits[budgetNS] = bus.MootBudgetLimits{WindowMs: time.Hour.Milliseconds(), Tokens: 2000}
	meter.used[budgetNS] = bus.MootBudgetUsed{WindowStart: 5, Tokens: 900}
	r := &MootReconciler{Meter: meter}
	syncBudgetOnce(t, r, budgetMoot(1000, 0, time.Hour))
	syncBudgetOnce(t, r, budgetMoot(500, 0, time.Hour))
	if meter.puts != 2 || meter.limits[budgetNS].Tokens != 500 || meter.used[budgetNS].Tokens != 900 {
		t.Errorf("limits %+v used %+v puts %d", meter.limits, meter.used, meter.puts)
	}
}

// A Moot with no budget has no limits key, which the service reads as unmetered.
func TestSyncBudgetLimitsRemovesTheKeyWhenTheMootHasNoBudget(t *testing.T) {
	meter := newFakeMeter()
	r := &MootReconciler{Meter: meter}
	syncBudgetOnce(t, r, budgetMoot(1000, 0, time.Hour))
	syncBudgetOnce(t, r, mootIn(budgetNS))
	if _, has := meter.limits[budgetNS]; has {
		t.Error("the limits of a Moot with no budget were kept")
	}
}

func TestSyncBudgetLimitsReturnsTheMeterError(t *testing.T) {
	meter := newFakeMeter()
	meter.err = errors.New("nats is away")
	if err := (&MootReconciler{Meter: meter}).syncBudgetLimits(context.Background(), budgetMoot(1, 0, time.Hour)); err == nil {
		t.Error("a failed read of the limits was swallowed")
	}
}

// holdLimitsOf makes the meter already hold the limits the Moot declares, as it does once a Moot has run.
func holdLimitsOf(meter *fakeMeter, m *kubemootv1alpha1.Moot) {
	l, _ := budgetLimitsOf(m.EffectiveCrews())
	meter.limits[budgetNS] = l
}

func reportedMoot(t *testing.T, m *kubemootv1alpha1.Moot, meter *fakeMeter, now time.Time) *kubemootv1alpha1.Moot {
	t.Helper()
	if err := (&MootReconciler{Meter: meter}).reportBudget(context.Background(), m, now); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestReportBudgetUnmeteredHasNoFigures(t *testing.T) {
	m := reportedMoot(t, mootIn(budgetNS), newFakeMeter(), time.Now())
	cond := mootConditionOf(m, kubemootv1alpha1.MootConditionBudget)
	if cond == nil || cond.Status != metav1.ConditionTrue || cond.Reason != kubemootv1alpha1.MootReasonUnmetered || m.Status.Budget != nil {
		t.Errorf("condition %+v budget %+v", cond, m.Status.Budget)
	}
}

func TestReportBudgetAvailableUntilADimensionReachesItsLimit(t *testing.T) {
	now := time.UnixMilli(2_000_000)
	start := now.Add(-10 * time.Minute).UnixMilli()
	tests := []struct {
		name      string
		used      bus.MootBudgetUsed
		has       bool
		exhausted bool
		contains  string
	}{
		{"nothing counted yet", bus.MootBudgetUsed{}, false, false, ""},
		{"room in both", bus.MootBudgetUsed{WindowStart: start, Tokens: 10, AcceleratorMs: 1000}, true, false, ""},
		{"tokens at the limit", bus.MootBudgetUsed{WindowStart: start, Tokens: 100}, true, true, "tokens: 100 used of 100"},
		{"tokens past the limit", bus.MootBudgetUsed{WindowStart: start, Tokens: 130}, true, true, "tokens: 130 used of 100"},
		{"accelerator seconds at the limit", bus.MootBudgetUsed{WindowStart: start, AcceleratorMs: 60_000}, true, true, "accelerator call-seconds: 60 used of 60"},
		{"a window that has ended is reset", bus.MootBudgetUsed{WindowStart: now.Add(-2 * time.Hour).UnixMilli(), Tokens: 500}, true, false, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			meter := newFakeMeter()
			if tc.has {
				meter.used[budgetNS] = tc.used
			}
			holdLimitsOf(meter, budgetMoot(100, 60, time.Hour))
			m := reportedMoot(t, budgetMoot(100, 60, time.Hour), meter, now)
			if tc.exhausted {
				assertBudgetExhausted(t, m, tc.contains, now)
				return
			}
			assertBudgetAvailable(t, m, now)
		})
	}
}

func assertBudgetExhausted(t *testing.T, m *kubemootv1alpha1.Moot, contains string, now time.Time) {
	t.Helper()
	cond := mootConditionOf(m, kubemootv1alpha1.MootConditionBudget)
	if cond.Status != metav1.ConditionFalse || cond.Reason != kubemootv1alpha1.MootReasonExhausted ||
		!strings.Contains(cond.Message, contains) || !strings.Contains(cond.Message, "resets at") {
		t.Errorf("condition %+v", cond)
	}
	if reset := budgetResetIn(m, now); reset <= 0 || reset > time.Hour+time.Minute {
		t.Errorf("reset in %s", reset)
	}
}

func assertBudgetAvailable(t *testing.T, m *kubemootv1alpha1.Moot, now time.Time) {
	t.Helper()
	cond := mootConditionOf(m, kubemootv1alpha1.MootConditionBudget)
	if cond.Status != metav1.ConditionTrue || cond.Reason != kubemootv1alpha1.MootReasonAvailable || budgetResetIn(m, now) != 0 {
		t.Errorf("condition %+v", cond)
	}
}

func TestReportBudgetFiguresReachStatus(t *testing.T) {
	meter := newFakeMeter()
	meter.used[budgetNS] = bus.MootBudgetUsed{WindowStart: 1_000_000, Tokens: 42, AcceleratorMs: 7_500}
	holdLimitsOf(meter, budgetMoot(100, 0, time.Hour))
	m := reportedMoot(t, budgetMoot(100, 0, time.Hour), meter, time.UnixMilli(1_000_100))
	b := m.Status.Budget
	if b == nil || b.TokensUsed != 42 || b.AcceleratorSecondsUsed != 7 || b.WindowStart.UnixMilli() != 1_000_000 ||
		b.WindowEnd.UnixMilli() != 1_000_000+3_600_000 {
		t.Errorf("status = %+v", b)
	}
}

func TestReportBudgetWithNoMeterReportsNothing(t *testing.T) {
	m := budgetMoot(1, 0, time.Hour)
	if err := (&MootReconciler{}).reportBudget(context.Background(), m, time.Now()); err != nil || len(m.Status.Conditions) != 0 {
		t.Errorf("err %v conditions %v", err, m.Status.Conditions)
	}
}

func TestRemoveBudgetDeletesBothKeysAndNeverBlocks(t *testing.T) {
	meter := newFakeMeter()
	meter.limits[budgetNS] = bus.MootBudgetLimits{WindowMs: 1}
	meter.used[budgetNS] = bus.MootBudgetUsed{Tokens: 1}
	if err := (&MootReconciler{Meter: meter}).removeBudget(context.Background(), budgetNS); err != nil {
		t.Fatal(err)
	}
	if len(meter.limits)+len(meter.used) != 0 {
		t.Errorf("keys left: %v %v", meter.limits, meter.used)
	}
	if err := (&MootReconciler{}).removeBudget(context.Background(), budgetNS); err != nil {
		t.Errorf("a reconciler with no meter has nothing to delete: %v", err)
	}
}

// A delete that fails is returned so the Moot's deletion retries; the deletes are idempotent.
func TestRemoveBudgetReturnsAFailedDeleteSoTheDeletionRetries(t *testing.T) {
	meter := newFakeMeter()
	meter.used[budgetNS] = bus.MootBudgetUsed{Tokens: 1}
	meter.err = errors.New("nats is away")
	err := (&MootReconciler{Meter: meter}).removeBudget(context.Background(), budgetNS)
	if err == nil || !strings.Contains(err.Error(), "nats is away") {
		t.Fatalf("the failure must be returned, got %v", err)
	}

	meter.err = nil
	if err := (&MootReconciler{Meter: meter}).removeBudget(context.Background(), budgetNS); err != nil {
		t.Fatal(err)
	}
	if err := (&MootReconciler{Meter: meter}).removeBudget(context.Background(), budgetNS); err != nil {
		t.Errorf("deleting again is harmless: %v", err)
	}
	if len(meter.used) != 0 {
		t.Errorf("the use is gone after the retry: %v", meter.used)
	}
}

// A deletion that waits on NATS says so on the Moot, and says nothing when the delete worked.
func TestRemoveBudgetOfWarnsOnTheMootWhileNATSIsAway(t *testing.T) {
	meter := newFakeMeter()
	meter.err = errors.New("nats is away")
	rec := events.NewFakeRecorder(5)
	moot := &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: "m"}}
	r := &MootReconciler{Meter: meter, Recorder: rec}

	if err := r.removeBudgetOf(context.Background(), moot, budgetNS); err == nil {
		t.Fatal("the failure must still be returned so the deletion retries")
	}
	got := <-rec.Events
	for _, want := range []string{"Warning", reasonBudgetCleanup, "NATS"} {
		if !strings.Contains(got, want) {
			t.Errorf("event %q must say %q", got, want)
		}
	}

	meter.err = nil
	if err := r.removeBudgetOf(context.Background(), moot, budgetNS); err != nil {
		t.Fatal(err)
	}
	if len(rec.Events) != 0 {
		t.Errorf("a delete that worked sends no event: %v", <-rec.Events)
	}
}

// The placement service can recreate <ns>.used after the operator deleted both keys. A Moot created later
// in the same namespace must not inherit it.
func TestANewMootInARecreatedNamespaceStartsWithNothingUsed(t *testing.T) {
	meter := newFakeMeter()
	meter.used[budgetNS] = bus.MootBudgetUsed{WindowStart: 1_000_000, Tokens: 90, AcceleratorMs: 5_000}
	m := reportedMoot(t, budgetMoot(100, 0, time.Hour), meter, time.UnixMilli(1_000_100))
	if _, left := meter.used[budgetNS]; left {
		t.Errorf("the earlier Moot's use survived: %+v", meter.used[budgetNS])
	}
	if b := m.Status.Budget; b == nil || b.TokensUsed != 0 {
		t.Errorf("status.budget = %+v, want nothing used", b)
	}
	if _, ok := meter.limits[budgetNS]; !ok {
		t.Error("the limits are written after the use is cleared")
	}
}

// A Moot whose limits are already held keeps its use: only the first write of the limits clears it.
func TestChangingTheLimitsOfARunningMootKeepsItsUse(t *testing.T) {
	meter := newFakeMeter()
	meter.limits[budgetNS] = bus.MootBudgetLimits{WindowMs: time.Hour.Milliseconds(), Tokens: 100}
	meter.used[budgetNS] = bus.MootBudgetUsed{WindowStart: 1_000_000, Tokens: 40}
	reportedMoot(t, budgetMoot(500, 0, time.Hour), meter, time.UnixMilli(1_000_100))
	if meter.used[budgetNS].Tokens != 40 {
		t.Errorf("a changed limit must not reset the window: %+v", meter.used[budgetNS])
	}
}

// A failed clearing writes no limits, so the meter counts nothing until it is retried.
func TestAFailedClearOfAnEarlierUseWritesNoLimits(t *testing.T) {
	meter := newFakeMeter()
	meter.used[budgetNS] = bus.MootBudgetUsed{Tokens: 90}
	meter.err = errors.New("nats is away")
	m := budgetMoot(100, 0, time.Hour)
	err := (&MootReconciler{Meter: meter}).syncBudgetLimits(context.Background(), m)
	if err == nil {
		t.Fatal("expected the failure")
	}
	if len(meter.limits) != 0 {
		t.Errorf("limits were written despite the failure: %v", meter.limits)
	}
}

// The Moot controller reports the pool and the budget on one reconcile, and keeps Ready out of it.
func TestMootReconcileReportsPoolAndBudgetAndDeletesNoCrew(t *testing.T) {
	m := budgetMoot(10, 0, time.Hour)
	m.Name, m.Generation = budgetNS, 1
	m.Spec.Crews.Limits.MaxCrews = poolPtr(int32(1))
	m.Spec.Crews.Formation = &kubemootv1alpha1.MootFormation{Enabled: true}
	crew1, crew2 := mootCrew("one"), mootCrew("two")
	crew1.Namespace, crew2.Namespace = budgetNS, budgetNS
	meter := newFakeMeter()
	meter.used[budgetNS] = bus.MootBudgetUsed{WindowStart: time.Now().UnixMilli(), Tokens: 10}
	holdLimitsOf(meter, m)
	quota := poolQuota(3, 3)
	quota.Namespace = budgetNS
	c := mootFakeClient(t, m, crew1, crew2, quota)
	r := &MootReconciler{Client: c, Meter: meter}
	if _, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Name: budgetNS}}); err != nil {
		t.Fatal(err)
	}
	got := &kubemootv1alpha1.Moot{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: budgetNS}, got); err != nil {
		t.Fatal(err)
	}
	assertOverLimitReport(t, got)
	crews := &kubemootv1alpha1.CrewList{}
	if err := c.List(context.Background(), crews); err != nil || len(crews.Items) != 2 {
		t.Errorf("an over-limit Moot lost crews: %d err %v", len(crews.Items), err)
	}
}

func assertOverLimitReport(t *testing.T, got *kubemootv1alpha1.Moot) {
	t.Helper()
	assertCondition(t, got, kubemootv1alpha1.MootConditionPool, metav1.ConditionFalse, "")
	if pool := mootConditionOf(got, kubemootv1alpha1.MootConditionPool); pool != nil && !strings.Contains(pool.Message, "2 crews, limit 1") {
		t.Errorf("pool message %q", pool.Message)
	}
	assertCondition(t, got, kubemootv1alpha1.MootConditionBudget, metav1.ConditionFalse, kubemootv1alpha1.MootReasonExhausted)
	if got.Status.Pool == nil || got.Status.Pool.PodsRemaining == nil || *got.Status.Pool.PodsRemaining != 0 {
		t.Errorf("pool status %+v", got.Status.Pool)
	}
	if ready := mootConditionOf(got, kubemootv1alpha1.MootConditionReady); ready != nil && ready.Status == metav1.ConditionFalse {
		t.Errorf("Ready followed the pool: %+v", ready)
	}
}

func assertCondition(t *testing.T, m *kubemootv1alpha1.Moot, kind string, status metav1.ConditionStatus, reason string) {
	t.Helper()
	c := mootConditionOf(m, kind)
	if c == nil || c.Status != status || (reason != "" && c.Reason != reason) {
		t.Errorf("%s condition %+v, want %s %s", kind, c, status, reason)
	}
}
