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
	"fmt"
	"time"

	"github.com/google/uuid"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

const (
	// DefaultIdleWindow is how long an ephemeral crew that sets no idleWindow is idle before it retires.
	DefaultIdleWindow = 15 * time.Minute
	// DefaultWriteupSafetyWindow is the longest the operator waits for a retiring crew's write-up. It
	// is a safety net: the normal path ends when the request's thread closes.
	DefaultWriteupSafetyWindow = 30 * time.Minute

	// retireSender is the agent name of the retire request on the bus: the platform asks, no agent does.
	retireSender = "kubemoot"
	// ledgerRetry is how soon a failed ledger write is tried again.
	ledgerRetry = 5 * time.Second

	reasonRetireRequested = "RetireRequested"
	reasonCrewRetired     = "CrewRetired"
	reasonRetiredNoWrite  = "CrewRetiredWithoutWriteup"
	reasonLedgerFailed    = "LedgerWriteFailed"
)

// LifecycleSettings are the operator's defaults for ephemeral crews. A zero value takes the defaults.
type LifecycleSettings struct {
	// DefaultIdleWindow applies to an ephemeral crew that sets no spec.lifecycle.idleWindow.
	DefaultIdleWindow time.Duration
	// WriteupSafetyWindow ends a retirement whose write-up never came.
	WriteupSafetyWindow time.Duration
}

// idleWindow is the crew's idle window: its own, else the operator's default.
func (s LifecycleSettings) idleWindow(crew *kubemootv1alpha1.Crew) time.Duration {
	if l := crew.Spec.Lifecycle; l != nil && l.IdleWindow != nil && l.IdleWindow.Duration > 0 {
		return l.IdleWindow.Duration
	}
	if s.DefaultIdleWindow > 0 {
		return s.DefaultIdleWindow
	}
	return DefaultIdleWindow
}

func (s LifecycleSettings) safetyWindow() time.Duration {
	if s.WriteupSafetyWindow > 0 {
		return s.WriteupSafetyWindow
	}
	return DefaultWriteupSafetyWindow
}

// retireRequester asks a crew's coordinator channel for the write-up.
type retireRequester interface {
	RequestWriteup(crew *kubemootv1alpha1.Crew, threadID string, at time.Time) error
}

// lifecycleStep is what the operator does next for an ephemeral crew.
type lifecycleStep int

const (
	// stepWait: nothing to do until the state changes, or until the deadline in after.
	stepWait lifecycleStep = iota
	// stepAsk: the crew has been idle for its window; ask for the write-up.
	stepAsk
	// stepEnd: the retirement is decided; record it and delete the crew.
	stepEnd
)

type lifecycleDecision struct {
	step    lifecycleStep
	after   time.Duration
	outcome string
}

// decideLifecycle reads the crew's state and says what comes next. Idle is a state: no open
// thread, and the last turn settled before the window. The deadline it returns is only when to look again.
func decideLifecycle(crew *kubemootv1alpha1.Crew, s LifecycleSettings, now time.Time) lifecycleDecision {
	if ret := crew.Status.Retirement; ret != nil {
		return decideRetirement(ret, s, now)
	}
	if len(crew.Status.OpenThreads) > 0 {
		return lifecycleDecision{step: stepWait}
	}
	if crew.Spec.Purpose == "" {
		return lifecycleDecision{step: stepEnd, outcome: kubemootv1alpha1.CrewOutcomeNoWriteup}
	}
	since := crew.CreationTimestamp.Time
	if last := crew.Status.LastActivityTime; last != nil && last.After(since) {
		since = last.Time
	}
	if due := since.Add(s.idleWindow(crew)); now.Before(due) {
		return lifecycleDecision{step: stepWait, after: due.Sub(now)}
	}
	return lifecycleDecision{step: stepAsk}
}

// decideRetirement ends a retirement when the request's thread answered or closed, and on the safety
// window otherwise.
func decideRetirement(ret *kubemootv1alpha1.CrewRetirementStatus, s LifecycleSettings, now time.Time) lifecycleDecision {
	switch {
	case ret.WrittenUpAt != nil:
		return lifecycleDecision{step: stepEnd, outcome: kubemootv1alpha1.CrewOutcomeWriteup}
	case ret.ClosedAt != nil:
		return lifecycleDecision{step: stepEnd, outcome: kubemootv1alpha1.CrewOutcomeNoWriteup}
	}
	if due := ret.RequestedAt.Add(s.safetyWindow()); now.Before(due) {
		return lifecycleDecision{step: stepWait, after: due.Sub(now)}
	}
	return lifecycleDecision{step: stepEnd, outcome: kubemootv1alpha1.CrewOutcomeNoWriteup}
}

// lifecycleActive says whether idleness can be known: the operator watches the bus for the crew's
// settled threads. Without the bus nothing is ever recorded, so no crew is ever called idle.
func (r *CrewReconciler) lifecycleActive() bool {
	return r.retire != nil || (r.NATS != nil && r.NATS.Configured())
}

func (r *CrewReconciler) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (r *CrewReconciler) requester() retireRequester {
	if r.retire != nil {
		return r.retire
	}
	return busRetireRequester{publisherIn: func(namespace string) busPublisher { return r.NATS.In(namespace) }}
}

// reconcileLifecycle takes an ephemeral crew a step toward retirement: it waits while the crew
// works, asks for the write-up once the crew has been idle for its window, and ends the retirement
// when the request is answered. A standing crew is never touched. It requeues for the next deadline
// only; the settle signal that changes the state requeues the crew itself.
func (r *CrewReconciler) reconcileLifecycle(ctx context.Context, crew *kubemootv1alpha1.Crew) (ctrl.Result, error) {
	if !crew.IsEphemeral() || !r.lifecycleActive() {
		return ctrl.Result{}, nil
	}
	now := r.clock()
	d := decideLifecycle(crew, r.Lifecycle, now)
	switch d.step {
	case stepAsk:
		return r.askWriteup(ctx, crew, now)
	case stepEnd:
		return r.endRetirement(ctx, crew, d.outcome, now)
	}
	return ctrl.Result{RequeueAfter: d.after}, nil
}

// askWriteup records the request on the crew, then publishes it on the crew's coordinator channel.
// The record comes first, so a request is never made twice.
func (r *CrewReconciler) askWriteup(ctx context.Context, crew *kubemootv1alpha1.Crew, now time.Time) (ctrl.Result, error) {
	threadID := uuid.NewString()
	crew.Status.Retirement = &kubemootv1alpha1.CrewRetirementStatus{ThreadID: threadID, RequestedAt: metav1.NewTime(now)}
	if err := r.Status().Update(ctx, crew); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.requester().RequestWriteup(crew, threadID, now); err != nil {
		logf.FromContext(ctx).Error(err, "Could not ask the crew for its write-up; the safety window ends the retirement", "crew", crew.Name)
	}
	r.note(crew, reasonRetireRequested, "The crew has been idle for its window: its coordinator is asked to write up before the crew retires.")
	return ctrl.Result{RequeueAfter: r.Lifecycle.safetyWindow()}, nil
}

// endRetirement writes the ledger entry, then deletes the crew, so the finalizer's promotion of the
// crew's facts to the Moot still runs. A failed ledger write is retried and the crew is kept.
func (r *CrewReconciler) endRetirement(ctx context.Context, crew *kubemootv1alpha1.Crew, outcome string, now time.Time) (ctrl.Result, error) {
	ret := crew.Status.Retirement
	if ret == nil {
		// A retirement ends by a request that was recorded; never delete a crew that was not asked.
		return ctrl.Result{}, fmt.Errorf("crew %s has no retirement to end", crew.Name)
	}
	if ret.LedgerRecordedAt == nil {
		entry := ledgerEntry{Crew: crew.Name, Purpose: crew.Spec.Purpose, FormedAt: crew.CreationTimestamp.Time,
			RetiredAt: now, FormerHash: formerHashOf(crew), Outcome: outcome}
		if err := r.appendLedger(ctx, crew, entry); err != nil {
			logf.FromContext(ctx).Error(err, "Could not write the crew's ledger entry; keeping the crew", "crew", crew.Name)
			r.warn(crew, reasonLedgerFailed, "Writing the crew's ledger entry to the Moot store failed and is retried.")
			return ctrl.Result{RequeueAfter: ledgerRetry}, nil
		}
		at := metav1.NewTime(now)
		ret.LedgerRecordedAt, ret.Outcome = &at, outcome
		if err := r.Status().Update(ctx, crew); err != nil {
			return ctrl.Result{}, err
		}
	}
	r.announceRetired(crew, outcome)
	return ctrl.Result{}, client.IgnoreNotFound(r.Delete(ctx, crew))
}

// appendLedger writes the entry to the Moot store's audit trail. An install with no store keeps the
// Event alone.
func (r *CrewReconciler) appendLedger(ctx context.Context, crew *kubemootv1alpha1.Crew, e ledgerEntry) error {
	store := r.Ledger.of(crew.Namespace)
	if store == nil {
		return nil
	}
	return store.AppendAudit(ctx, "", ledgerAction, e.objects())
}

// announceRetired is the Event that carries the readable purpose the ledger keeps only as a digest.
// A retirement with no write-up is a failure signal, so it is a warning.
func (r *CrewReconciler) announceRetired(crew *kubemootv1alpha1.Crew, outcome string) {
	msg := fmt.Sprintf("The crew retired (%s). Its purpose was: %s", outcome, crew.Spec.Purpose)
	if outcome == kubemootv1alpha1.CrewOutcomeNoWriteup {
		r.warn(crew, reasonRetiredNoWrite, msg)
		return
	}
	r.note(crew, reasonCrewRetired, msg)
}

func formerHashOf(crew *kubemootv1alpha1.Crew) string {
	if crew.Spec.Lifecycle == nil {
		return ""
	}
	return crew.Spec.Lifecycle.FormerHash
}

// retireRequestText is the request, in ADL, put to the crew: it says what the write-up is for and
// leaves how to write it to the agents' declared roles.
const retireRequestText = `DEFINE COMPONENT crew-retirement
DESCRIPTION This crew is retiring: its facts move to the Moot's memory when it ends
ASSERT the purpose of this crew was: %s
ALWAYS write up what you learned that a colleague on this project should know
ALWAYS keep a fact you want kept in the crew's memory, so it moves to the Moot
NEVER start new work: this is the crew's last thread`

// busPublisher is the slice of a namespace's bus connection the retire request uses.
type busPublisher interface {
	Publish(subject string, payload interface{}) error
}

// busRetireRequester publishes the request as a thread_start on the crew's broadcast channel, the
// coordinator's channel, which the coordinator takes up like any thread started from outside.
type busRetireRequester struct {
	publisherIn func(namespace string) busPublisher
}

// RequestWriteup publishes the thread_start that asks the crew's coordinator to settle the write-up.
func (b busRetireRequester) RequestWriteup(crew *kubemootv1alpha1.Crew, threadID string, at time.Time) error {
	if b.publisherIn == nil {
		return nil
	}
	subject := crewscope.Scope{Namespace: crew.Namespace, Crew: crew.Name}.DiscussSubject(mesh.BroadcastChannel, threadID)
	return b.publisherIn(crew.Namespace).Publish(subject, map[string]any{
		"messageId":   uuid.NewString(),
		"threadId":    threadID,
		"agentName":   retireSender,
		"messageType": "thread_start",
		"content":     fmt.Sprintf(retireRequestText, crew.Spec.Purpose),
		"channel":     mesh.BroadcastChannel,
		"timestamp":   at.UTC().Format(time.RFC3339),
		"metadata": map[string]any{
			"kind": "retire", "crew": crew.Name, "namespace": crew.Namespace,
		},
	})
}
