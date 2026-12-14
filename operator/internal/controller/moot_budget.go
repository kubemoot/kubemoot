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
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

// msPerSecond converts the accelerator seconds of the Moot's spec to the milliseconds the meter counts in.
const msPerSecond = int64(time.Second / time.Millisecond)

// BudgetMeter is the operator's side of the Moot budget meter. The operator writes the limits of a Moot and
// reads what the placement service counted; it never writes a use figure.
type BudgetMeter interface {
	// Limits reads the limits the meter holds for the namespace, and false when it holds none.
	Limits(ctx context.Context, namespace string) (bus.MootBudgetLimits, bool, error)
	// PutLimits writes the limits of the namespace's Moot.
	PutLimits(ctx context.Context, namespace string, l bus.MootBudgetLimits) error
	// DeleteLimits removes the limits: the Moot has no budget.
	DeleteLimits(ctx context.Context, namespace string) error
	// DeleteUsed removes the use record of a deleted Moot.
	DeleteUsed(ctx context.Context, namespace string) error
	// Used reads what the window has used, and false when nothing has been counted.
	Used(ctx context.Context, namespace string) (bus.MootBudgetUsed, bool, error)
}

// budgetLimitsOf is the limits the policy asks the meter to hold, and false for a Moot that sets no budget.
func budgetLimitsOf(p kubemootv1alpha1.EffectiveCrewsPolicy) (bus.MootBudgetLimits, bool) {
	if !p.Metered() {
		return bus.MootBudgetLimits{}, false
	}
	return bus.MootBudgetLimits{WindowMs: p.BudgetWindow.Milliseconds(), Tokens: p.Tokens,
		AcceleratorMs: p.AcceleratorSeconds * msPerSecond}, true
}

// syncBudgetLimits makes the meter hold exactly the limits the Moot declares: written when they differ (the first
// write clears any use an earlier Moot left), removed when the Moot has no budget. Nothing is stopped or reset: a lowered limit takes effect at the next call the
// placement service places, and the window and the use it holds are kept.
func (r *MootReconciler) syncBudgetLimits(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	want, metered := budgetLimitsOf(moot.EffectiveCrews())
	ns := moot.Status.Namespace
	held, has, err := r.Meter.Limits(ctx, ns)
	if err != nil {
		return err
	}
	switch {
	case !metered && has:
		return r.Meter.DeleteLimits(ctx, ns)
	case metered && !has:
		return r.startBudget(ctx, ns, want)
	case metered && held != want:
		return r.Meter.PutLimits(ctx, ns, want)
	}
	return nil
}

// startBudget writes the first limits of a namespace. A use record found before any limits were written
// belongs to an earlier Moot of the namespace (the placement service can recreate it after the operator
// deleted both keys), so it is removed first: a new Moot starts with nothing used. Until the limits exist the
// meter counts nothing, so no use is lost between the two writes.
func (r *MootReconciler) startBudget(ctx context.Context, ns string, want bus.MootBudgetLimits) error {
	if err := r.Meter.DeleteUsed(ctx, ns); err != nil {
		return fmt.Errorf("clearing a use record left by an earlier Moot: %w", err)
	}
	return r.Meter.PutLimits(ctx, ns, want)
}

// reportBudget sets status.budget and the Budget condition from the meter. A reconciler with no meter (a
// status-only test) reports nothing.
func (r *MootReconciler) reportBudget(ctx context.Context, moot *kubemootv1alpha1.Moot, now time.Time) error {
	if r.Meter == nil {
		return nil
	}
	if err := r.syncBudgetLimits(ctx, moot); err != nil {
		return fmt.Errorf("writing the budget limits: %w", err)
	}
	policy := moot.EffectiveCrews()
	limits, metered := budgetLimitsOf(policy)
	if !metered {
		moot.Status.Budget = nil
		setMootCondition(moot, kubemootv1alpha1.MootConditionBudget, metav1.ConditionTrue,
			kubemootv1alpha1.MootReasonUnmetered, "the Moot sets no budget: model use is not limited")
		return nil
	}
	used, ok, err := r.Meter.Used(ctx, moot.Status.Namespace)
	if err != nil {
		return fmt.Errorf("reading the budget use: %w", err)
	}
	moot.Status.Budget = budgetStatusOf(used, ok, limits)
	setBudgetCondition(moot, used, ok, limits, now)
	return nil
}

// budgetStatusOf is status.budget for the use the meter holds.
func budgetStatusOf(used bus.MootBudgetUsed, ok bool, l bus.MootBudgetLimits) *kubemootv1alpha1.MootBudgetStatus {
	if !ok {
		return &kubemootv1alpha1.MootBudgetStatus{}
	}
	start := metav1.NewTime(time.UnixMilli(used.WindowStart))
	end := metav1.NewTime(time.UnixMilli(used.WindowStart + l.WindowMs))
	return &kubemootv1alpha1.MootBudgetStatus{WindowStart: &start, WindowEnd: &end, TokensUsed: used.Tokens,
		AcceleratorSecondsUsed: used.AcceleratorMs / msPerSecond}
}

// exhaustedDimension names the dimension of the window that has reached its limit, with its figures, or "".
func exhaustedDimension(used bus.MootBudgetUsed, l bus.MootBudgetLimits) string {
	if l.Tokens > 0 && used.Tokens >= l.Tokens {
		return fmt.Sprintf("tokens: %d used of %d", used.Tokens, l.Tokens)
	}
	if l.AcceleratorMs > 0 && used.AcceleratorMs >= l.AcceleratorMs {
		return fmt.Sprintf("accelerator call-seconds: %d used of %d", used.AcceleratorMs/msPerSecond, l.AcceleratorMs/msPerSecond)
	}
	return ""
}

// setBudgetCondition is True while the window has room, and False with the figures and the reset time once a
// dimension has reached its limit. A window that has ended counts as reset: the next call starts a fresh one.
func setBudgetCondition(moot *kubemootv1alpha1.Moot, used bus.MootBudgetUsed, ok bool, l bus.MootBudgetLimits, now time.Time) {
	end := time.UnixMilli(used.WindowStart + l.WindowMs)
	if dim := exhaustedDimension(used, l); ok && dim != "" && now.Before(end) {
		setMootCondition(moot, kubemootv1alpha1.MootConditionBudget, metav1.ConditionFalse, kubemootv1alpha1.MootReasonExhausted,
			fmt.Sprintf("the budget is used up (%s); the window resets at %s", dim, end.UTC().Format(time.RFC3339)))
		return
	}
	setMootCondition(moot, kubemootv1alpha1.MootConditionBudget, metav1.ConditionTrue, kubemootv1alpha1.MootReasonAvailable,
		"the budget has room in this window")
}

// budgetResetIn is how long until an exhausted budget's window ends, so the condition clears when the window
// does: a known deadline of the state, not a poll. Zero when the budget is not exhausted.
func budgetResetIn(moot *kubemootv1alpha1.Moot, now time.Time) time.Duration {
	cond := mootConditionOf(moot, kubemootv1alpha1.MootConditionBudget)
	b := moot.Status.Budget
	if cond == nil || cond.Status != metav1.ConditionFalse || b == nil || b.WindowEnd == nil {
		return 0
	}
	return max(b.WindowEnd.Sub(now), 0) + time.Second
}

func mootConditionOf(moot *kubemootv1alpha1.Moot, t string) *metav1.Condition {
	for i := range moot.Status.Conditions {
		if moot.Status.Conditions[i].Type == t {
			return &moot.Status.Conditions[i]
		}
	}
	return nil
}

// removeBudget deletes a deleted Moot's meter keys. Both deletes are tried and a failure is returned, so the
// Moot's deletion retries: the deletes are idempotent, and a use record left behind would be inherited by a
// later Moot of the same namespace.
func (r *MootReconciler) removeBudget(ctx context.Context, namespace string) error {
	if r.Meter == nil {
		return nil
	}
	return errors.Join(
		wrapBudgetErr("deleting the budget limits", r.Meter.DeleteLimits(ctx, namespace)),
		wrapBudgetErr("deleting the budget use", r.Meter.DeleteUsed(ctx, namespace)))
}

// reasonBudgetCleanup is the Event reason of a Moot whose deletion waits on the budget meter.
const reasonBudgetCleanup = "BudgetCleanupWaiting"

// removeBudgetOf deletes the Moot's meter keys and, when that fails, says why its deletion waits: a Warning
// Event on the Moot and a log line. The Event text is the same on every retry, so the recorder folds a retry
// storm into one repeating Event, and the failure itself is in the log.
func (r *MootReconciler) removeBudgetOf(ctx context.Context, moot *kubemootv1alpha1.Moot, namespace string) error {
	err := r.removeBudget(ctx, namespace)
	if err == nil {
		return nil
	}
	logf.FromContext(ctx).Error(err, "Moot deletion waits: the budget keys could not be deleted from NATS",
		"moot", moot.Name, "namespace", namespace)
	if r.Recorder != nil {
		r.Recorder.Eventf(moot, nil, corev1.EventTypeWarning, reasonBudgetCleanup, "Delete",
			"Deletion waits for NATS: the budget limits and use of namespace %s could not be deleted yet", namespace)
	}
	return err
}

func wrapBudgetErr(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s of a deleted Moot: %w", what, err)
}
