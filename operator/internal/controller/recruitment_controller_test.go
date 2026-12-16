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
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	recruitName = "r-seat"
)

// recruitFixture is a reconciler over a namespace that holds a Moot with formation on, the table crew with the
// thread open, its lead agent, a template and the given recruitment.
type recruitFixture struct {
	t    *testing.T
	r    *RecruitmentReconciler
	conv *fakeConversation
}

type fakeConversation struct{ state ConversationState }

func (f *fakeConversation) State(context.Context, *kubemootv1alpha1.Recruitment) (ConversationState, error) {
	return f.state, nil
}

func newRecruitFixture(t *testing.T, moot *kubemootv1alpha1.Moot, objs ...client.Object) *recruitFixture {
	t.Helper()
	s := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	all := append([]client.Object{moot, recruitTableCrew(recruitThread), recruitAgent("lead", recruitTable, recruitTool), recruitTemplate(recruitTool)}, objs...)
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(all...).
		WithStatusSubresource(&kubemootv1alpha1.Recruitment{}, &kubemootv1alpha1.Agent{}, &kubemootv1alpha1.Crew{}, &kubemootv1alpha1.Moot{}).Build()
	conv := &fakeConversation{state: ConversationOpen}
	return &recruitFixture{t: t, r: &RecruitmentReconciler{Client: c, Conversations: conv}, conv: conv}
}

func seatRecruitment(templates ...string) *kubemootv1alpha1.Recruitment {
	return &kubemootv1alpha1.Recruitment{
		ObjectMeta: metav1.ObjectMeta{Name: recruitName, Namespace: poolNS, UID: "uid-1"},
		Spec: kubemootv1alpha1.RecruitmentSpec{RequestID: "req-00000001", ThreadID: recruitThread, Crew: recruitTable,
			Scope: kubemootv1alpha1.RecruitScopeAgent, Templates: templates, Purpose: "a second look", RequesterHash: kubemootv1alpha1.Digest("p")},
	}
}

func subcrewRecruitment() *kubemootv1alpha1.Recruitment {
	rec := seatRecruitment()
	rec.Spec.Scope, rec.Spec.Definition = kubemootv1alpha1.RecruitScopeCrew, poolDefinition
	return rec
}

// step reconciles once and returns the recruitment as stored.
func (f *recruitFixture) step() *kubemootv1alpha1.Recruitment {
	f.t.Helper()
	if _, err := f.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: poolNS, Name: recruitName}}); err != nil {
		f.t.Fatalf("reconcile: %v", err)
	}
	return f.get()
}

func (f *recruitFixture) get() *kubemootv1alpha1.Recruitment {
	f.t.Helper()
	rec := &kubemootv1alpha1.Recruitment{}
	if err := f.r.Get(context.Background(), types.NamespacedName{Namespace: poolNS, Name: recruitName}, rec); err != nil {
		f.t.Fatalf("get: %v", err)
	}
	return rec
}

// until steps until the phase is the one wanted, in at most ten steps (each step moves one state).
func (f *recruitFixture) until(want kubemootv1alpha1.RecruitmentPhase) *kubemootv1alpha1.Recruitment {
	f.t.Helper()
	for i := 0; i < 10; i++ {
		if rec := f.step(); rec.Status.Phase == want {
			return rec
		}
	}
	f.t.Fatalf("phase %q, want %q (reason %s)", f.get().Status.Phase, want, f.get().Status.Reason)
	return nil
}

func (f *recruitFixture) markReady(name string) {
	f.t.Helper()
	a := &kubemootv1alpha1.Agent{}
	if err := f.r.Get(context.Background(), types.NamespacedName{Namespace: poolNS, Name: name}, a); err != nil {
		f.t.Fatalf("agent %s: %v", name, err)
	}
	a.Status.Ready = true
	if err := f.r.Status().Update(context.Background(), a); err != nil {
		f.t.Fatal(err)
	}
}

func (f *recruitFixture) agent(name string) (*kubemootv1alpha1.Agent, error) {
	a := &kubemootv1alpha1.Agent{}
	return a, f.r.Get(context.Background(), types.NamespacedName{Namespace: poolNS, Name: name}, a)
}

// assertSeatShape checks a seat: a live copy of its template, labeled for the crew, owned by the Recruitment.
func assertSeatShape(t *testing.T, seat *kubemootv1alpha1.Agent) {
	t.Helper()
	if seat.Spec.Template || seat.Labels[labelCrew] != recruitTable || seat.Annotations[annoTemplateFrom] != poolTemplate ||
		seat.Annotations[annoRecruitedFor] != recruitThread {
		t.Errorf("seat: labels %v annotations %v template %v", seat.Labels, seat.Annotations, seat.Spec.Template)
	}
	if ref := metav1.GetControllerOf(seat); ref == nil || ref.Kind != "Recruitment" || ref.Name != recruitName {
		t.Errorf("owner %+v, want the Recruitment", ref)
	}
}

func TestRecruitmentSeatsATemplateAndIsReadyWhenItsAgentIs(t *testing.T) {
	f := newRecruitFixture(t, poolMoot(nil), seatRecruitment(poolTemplate))
	f.until(kubemootv1alpha1.RecruitmentSeating)
	f.step() // makes the seat
	seat, err := f.agent(madeName(poolTemplate, "req-00000001"))
	if err != nil {
		t.Fatalf("the seat was not made: %v", err)
	}
	assertSeatShape(t, seat)
	if got := f.get().Status.Phase; got != kubemootv1alpha1.RecruitmentSeating {
		t.Errorf("phase %s before the agent is Ready", got)
	}
	f.markReady(seat.Name)
	rec := f.until(kubemootv1alpha1.RecruitmentReady)
	if len(rec.Status.Agents) != 1 || rec.Status.Agents[0] != seat.Name {
		t.Errorf("agents %v", rec.Status.Agents)
	}
}

// A request replayed makes nothing twice: the names are a function of the template and the request id.
func TestRecruitmentReplayMakesNothingTwice(t *testing.T) {
	f := newRecruitFixture(t, poolMoot(nil), seatRecruitment(poolTemplate))
	f.until(kubemootv1alpha1.RecruitmentSeating)
	for i := 0; i < 3; i++ {
		f.step()
	}
	list := &kubemootv1alpha1.AgentList{}
	if err := f.r.List(context.Background(), list, client.InNamespace(poolNS), client.MatchingLabels{labelRecruitment: recruitName}); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 {
		t.Errorf("%d seats after replays, want 1", len(list.Items))
	}
}

func TestRecruitmentRefusedByAdmissionIsFinalWithItsReason(t *testing.T) {
	f := newRecruitFixture(t, poolMoot(nil), seatRecruitment("ghost"))
	rec := f.until(kubemootv1alpha1.RecruitmentRefused)
	if rec.Status.Reason != ReasonTemplateMissing {
		t.Errorf("reason %s", rec.Status.Reason)
	}
	if again := f.step(); again.Status.Phase != kubemootv1alpha1.RecruitmentRefused {
		t.Errorf("a final phase moved to %s", again.Status.Phase)
	}
}

func TestRecruitmentApprovalApproveDeclineAndRepeatedDecision(t *testing.T) {
	asker := poolMoot(func(c *kubemootv1alpha1.MootCrews) { c.Formation.Approval = kubemootv1alpha1.FormationApprovalAsker })
	f := newRecruitFixture(t, asker, seatRecruitment(poolTemplate))
	rec := f.until(kubemootv1alpha1.RecruitmentNeedsApproval)
	if a := rec.Status.Approval; a == nil || a.Mode != kubemootv1alpha1.FormationApprovalAsker || a.Moot != poolNS {
		t.Errorf("approval %+v, want asker on Moot %s", a, poolNS)
	}
	if f.step().Status.Phase != kubemootv1alpha1.RecruitmentNeedsApproval {
		t.Fatal("moved without a decision")
	}
	f.decide(kubemootv1alpha1.RecruitmentApprove)
	f.until(kubemootv1alpha1.RecruitmentSeating)
	f.decide(kubemootv1alpha1.RecruitmentDecline) // arrives after the approval: changes nothing
	if got := f.step().Status.Phase; got != kubemootv1alpha1.RecruitmentSeating {
		t.Errorf("a late decision moved the phase to %s", got)
	}
}

func TestRecruitmentDeclineIsRefused(t *testing.T) {
	asker := poolMoot(func(c *kubemootv1alpha1.MootCrews) { c.Formation.Approval = kubemootv1alpha1.FormationApprovalAsker })
	f := newRecruitFixture(t, asker, seatRecruitment(poolTemplate))
	f.until(kubemootv1alpha1.RecruitmentNeedsApproval)
	f.decide(kubemootv1alpha1.RecruitmentDecline)
	if rec := f.until(kubemootv1alpha1.RecruitmentRefused); rec.Status.Reason != reasonDeclined {
		t.Errorf("reason %s", rec.Status.Reason)
	}
	if _, err := f.agent(madeName(poolTemplate, "req-00000001")); !apierrors.IsNotFound(err) {
		t.Errorf("a declined request made a seat: %v", err)
	}
}

func (f *recruitFixture) decide(o kubemootv1alpha1.RecruitmentDecisionOutcome) {
	f.t.Helper()
	rec := f.get()
	rec.Status.Decision = &kubemootv1alpha1.RecruitmentDecision{Outcome: o, ApproverHash: kubemootv1alpha1.Digest("approver")}
	if err := f.r.Status().Update(context.Background(), rec); err != nil {
		f.t.Fatal(err)
	}
}

// A thread that settles before the seat is Ready ends the request as Failed and removes what it started.
func TestRecruitmentEndsWhenItsThreadSettlesBeforeReady(t *testing.T) {
	f := newRecruitFixture(t, poolMoot(nil), seatRecruitment(poolTemplate))
	f.until(kubemootv1alpha1.RecruitmentSeating)
	f.step()
	crew := &kubemootv1alpha1.Crew{}
	if err := f.r.Get(context.Background(), types.NamespacedName{Namespace: poolNS, Name: recruitTable}, crew); err != nil {
		t.Fatal(err)
	}
	crew.Status.OpenThreads = nil
	if err := f.r.Status().Update(context.Background(), crew); err != nil {
		t.Fatal(err)
	}
	rec := f.until(kubemootv1alpha1.RecruitmentFailed)
	if rec.Status.Reason != ReasonThreadSettled {
		t.Errorf("reason %s", rec.Status.Reason)
	}
	if _, err := f.agent(madeName(poolTemplate, "req-00000001")); !apierrors.IsNotFound(err) {
		t.Errorf("the seat was kept: %v", err)
	}
}

func TestRecruitmentFailsWithTheAgentsReasonWhenItCannotBeScheduled(t *testing.T) {
	f := newRecruitFixture(t, poolMoot(nil), seatRecruitment(poolTemplate))
	f.until(kubemootv1alpha1.RecruitmentSeating)
	f.step()
	seat, _ := f.agent(madeName(poolTemplate, "req-00000001"))
	seat.Status.Phase, seat.Status.Message = phaseUnsched, "no accelerator has room"
	if err := f.r.Status().Update(context.Background(), seat); err != nil {
		t.Fatal(err)
	}
	rec := f.until(kubemootv1alpha1.RecruitmentFailed)
	if rec.Status.Reason != reasonUnschedule || rec.Status.Message == "" {
		t.Errorf("reason %s message %q", rec.Status.Reason, rec.Status.Message)
	}
}

func TestRecruitmentWithNoMootIsRefused(t *testing.T) {
	f := newRecruitFixture(t, mootIn("elsewhere"), seatRecruitment(poolTemplate))
	if rec := f.until(kubemootv1alpha1.RecruitmentRefused); rec.Status.Reason != reasonNoMoot {
		t.Errorf("reason %s", rec.Status.Reason)
	}
}

func TestRecruitmentOfAnUnknownPhaseIsAnError(t *testing.T) {
	rec := seatRecruitment(poolTemplate)
	rec.Status.Phase = "Wandering"
	f := newRecruitFixture(t, poolMoot(nil), rec)
	_, err := f.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: poolNS, Name: recruitName}})
	if err == nil {
		t.Error("an unknown phase was accepted")
	}
}
