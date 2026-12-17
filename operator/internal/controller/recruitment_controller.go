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

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// +kubebuilder:rbac:groups=kubemoot.ai,resources=recruitments,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=recruitments/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=recruitments/finalizers,verbs=update

const (
	// annoRecruitRetire is set on a Recruitment by whoever decides it ends (the operator when the conversation
	// ended or a slot is needed). Its value is the reason. The recruitment controller carries the retirement out.
	annoRecruitRetire = "kubemoot.ai/retire"
	// annoRecruitPromote is set on a Recruitment by a person who promotes its recruits to standing members.
	annoRecruitPromote = "kubemoot.ai/promote"
	// annoTemplateFrom names the template a recruit was copied from. Placement and quality learning use it, so a
	// recruit starts with its template's history.
	annoTemplateFrom = "kubemoot.ai/template-from"
	// annoRecruitedFor names the thread a recruit was seated for.
	annoRecruitedFor = "kubemoot.ai/recruited-for"
	// annoCopiedFrom names the Agent or CrewSchedulingPolicy a sub-crew's copy was made from.
	annoCopiedFrom = "kubemoot.ai/copied-from"
	// annoMemoryScope is set on a sub-crew formed with memory crew-only.
	annoMemoryScope = "kubemoot.ai/memory-scope"
	// labelRecruitment marks what a Recruitment made, so its objects are found by one selector.
	labelRecruitment = "kubemoot.ai/recruitment"

	// suffixLen is how many characters of the request id end the name of what the request makes.
	suffixLen = 8
	// maxNameLen is the longest name a workload can carry (a Deployment's pod label).
	maxNameLen = 63

	reasonDeclined   = "Declined"
	reasonUnschedule = "AgentUnschedulable"
	reasonRetireEnd  = "ConversationEnded"
	reasonNoMoot     = "NoMoot"
	phaseUnsched     = "Unschedulable"
)

// ConversationState is where the conversation a recruit belongs to stands. A recruit retires by it, never by a clock.
type ConversationState int

const (
	// ConversationOpen: the conversation has an open thread.
	ConversationOpen ConversationState = iota
	// ConversationIdle: the conversation has no open thread and can have another.
	ConversationIdle
	// ConversationEnded: the person ended or deleted the conversation, or retention expired it.
	ConversationEnded
)

// ConversationStates reads where a recruitment's conversation stands.
type ConversationStates interface {
	State(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (ConversationState, error)
}

// RecruitmentReconciler carries a Recruitment from its request to its recruits, and through their life.
type RecruitmentReconciler struct {
	client.Client
	// Ledger keeps one content-free entry per outcome in the Moot store's audit trail. Nil keeps none.
	Ledger StoreOf[CrewLedger]
	// Conversations says where a recruitment's conversation stands. Nil reads the requesting crew's open threads.
	Conversations ConversationStates
	// StatusPublisherIn returns the publisher of a namespace's bus account, to tell a coordinator where its request stands.
	// Nil tells no one.
	StatusPublisherIn func(namespace string) busPublisher
}

type recruitStep func(r *RecruitmentReconciler, ctx context.Context, rec *kubemootv1alpha1.Recruitment) (ctrl.Result, error)

// recruitSteps is the state machine: the phase says which step runs.
var recruitSteps = map[kubemootv1alpha1.RecruitmentPhase]recruitStep{
	"":                                  (*RecruitmentReconciler).stepNew,
	kubemootv1alpha1.RecruitmentPending: (*RecruitmentReconciler).stepPending,
	kubemootv1alpha1.RecruitmentNeedsApproval: (*RecruitmentReconciler).stepNeedsApproval,
	kubemootv1alpha1.RecruitmentApproved:      (*RecruitmentReconciler).stepApproved,
	kubemootv1alpha1.RecruitmentSeating:       (*RecruitmentReconciler).stepMaking,
	kubemootv1alpha1.RecruitmentForming:       (*RecruitmentReconciler).stepMaking,
	kubemootv1alpha1.RecruitmentReady:         (*RecruitmentReconciler).stepLife,
}

// Reconcile takes the request one step. A final phase is left alone; every other phase is a state the step reads,
// so running a step again is safe.
func (r *RecruitmentReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	rec := &kubemootv1alpha1.Recruitment{}
	if err := r.Get(ctx, req.NamespacedName, rec); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !rec.DeletionTimestamp.IsZero() || rec.Status.Phase.IsFinal() {
		return ctrl.Result{}, nil
	}
	step, ok := recruitSteps[rec.Status.Phase]
	if !ok {
		return ctrl.Result{}, fmt.Errorf("recruitment %s is in phase %q, which has no step", rec.Name, rec.Status.Phase)
	}
	return step(r, ctx, rec)
}

// setPhase records a phase with its reason and message through the status client.
func (r *RecruitmentReconciler) setPhase(ctx context.Context, rec *kubemootv1alpha1.Recruitment, phase kubemootv1alpha1.RecruitmentPhase, reason, msg string) error {
	changed := rec.Status.Phase != phase
	rec.Status.Phase, rec.Status.Reason, rec.Status.Message = phase, reason, msg
	if err := r.Status().Update(ctx, rec); err != nil {
		return err
	}
	if changed {
		r.publishStatus(rec)
	}
	return nil
}

// settle ends the request with a final phase, after its ledger entry.
func (r *RecruitmentReconciler) settle(ctx context.Context, rec *kubemootv1alpha1.Recruitment, phase kubemootv1alpha1.RecruitmentPhase, reason, msg string) (ctrl.Result, error) {
	r.record(ctx, rec, outcomeAction(phase), reason)
	return ctrl.Result{}, r.setPhase(ctx, rec, phase, reason, msg)
}

func (r *RecruitmentReconciler) stepNew(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (ctrl.Result, error) {
	return ctrl.Result{}, r.setPhase(ctx, rec, kubemootv1alpha1.RecruitmentPending, "", "the request was recorded")
}

// moot is the Moot that owns the recruitment's namespace.
func (r *RecruitmentReconciler) moot(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (*kubemootv1alpha1.Moot, error) {
	return mootOf(ctx, r.Client, rec.Namespace)
}

// formationRequest is what admission is asked, from the record: the crew's archetype says how many requests
// a thread may hold.
func (r *RecruitmentReconciler) formationRequest(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (FormationRequest, error) {
	block, err := r.crewRecruitBlock(ctx, rec)
	if err != nil {
		return FormationRequest{}, err
	}
	return FormationRequest{
		Scope: rec.Spec.Scope, Crew: rec.Spec.Crew, ThreadID: rec.Spec.ThreadID, RequestID: rec.Spec.RequestID,
		Templates: rec.Spec.Templates, Definition: rec.Spec.Definition,
		MaxPerDiscussion: maxPerDiscussion(block),
		AllowedScope:     allowedScope(block),
	}, nil
}

// crewRecruitBlock is the recruit block of the MootArchetype of the Moot that owns the recruitment's namespace
// (the Moot admits a crew's request), nil when the archetype is not installed or has no block. A failed read is
// returned, so the recruitment is looked at again and never admitted under limits that were not read.
func (r *RecruitmentReconciler) crewRecruitBlock(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (*kubemootv1alpha1.ArchetypeRecruit, error) {
	archetype, err := mootArchetypeFor(ctx, r.Client, rec.Namespace)
	if err != nil || archetype == nil {
		return nil, err
	}
	return archetype.Spec.Recruit, nil
}

// allowedScope is what the Moot's archetype lets a request ask for: agent when the archetype sets none.
func allowedScope(block *kubemootv1alpha1.ArchetypeRecruit) kubemootv1alpha1.ArchetypeRecruitScope {
	if block == nil || block.Scope == "" {
		return kubemootv1alpha1.ArchetypeRecruitScope(kubemootv1alpha1.RecruitScopeAgent)
	}
	return block.Scope
}

// maxPerDiscussion is the archetype's limit on requests per thread. Its default lives in the CRD: with no recruit
// block the archetype sets no limit and only the Moot's quotas bound a thread.
func maxPerDiscussion(block *kubemootv1alpha1.ArchetypeRecruit) *int32 {
	if block == nil {
		return nil
	}
	return block.MaxPerDiscussion
}

func (r *RecruitmentReconciler) stepPending(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (ctrl.Result, error) {
	moot, err := r.moot(ctx, rec)
	if err != nil {
		return ctrl.Result{}, err
	}
	if moot == nil {
		return r.settle(ctx, rec, kubemootv1alpha1.RecruitmentRefused, reasonNoMoot, "no Moot owns namespace "+rec.Namespace)
	}
	req, err := r.formationRequest(ctx, rec)
	if err != nil {
		return ctrl.Result{}, err
	}
	d := AdmitRecruitment(ctx, r.Client, moot, req)
	return r.applyAdmission(ctx, rec, moot, d)
}

// applyAdmission moves the request by the decision: on, to a person, back to wait for a state to change, or out.
func (r *RecruitmentReconciler) applyAdmission(ctx context.Context, rec *kubemootv1alpha1.Recruitment, moot *kubemootv1alpha1.Moot, d Decision) (ctrl.Result, error) {
	switch {
	case d.Allowed && d.NeedsApproval:
		rec.Status.Approval = &kubemootv1alpha1.RecruitmentApproval{Mode: d.Approval, Moot: moot.Name}
		return ctrl.Result{}, r.setPhase(ctx, rec, kubemootv1alpha1.RecruitmentNeedsApproval, d.Reason, d.Message)
	case d.Allowed:
		return ctrl.Result{}, r.setPhase(ctx, rec, kubemootv1alpha1.RecruitmentApproved, d.Reason, d.Message)
	case d.Deferred:
		// A state that can change (quota headroom, a read): stay Pending. The watches on quotas, crews and
		// agents run this step again when it does.
		if rec.Status.Reason == d.Reason && rec.Status.Message == d.Message {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, r.setPhase(ctx, rec, kubemootv1alpha1.RecruitmentPending, d.Reason, d.Message)
	case d.Reason == ReasonThreadSettled:
		return r.settle(ctx, rec, kubemootv1alpha1.RecruitmentFailed, d.Reason, d.Message)
	}
	return r.settle(ctx, rec, kubemootv1alpha1.RecruitmentRefused, d.Reason, d.Message)
}

func (r *RecruitmentReconciler) stepNeedsApproval(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (ctrl.Result, error) {
	if refused, err := r.endIfThreadSettled(ctx, rec); refused || err != nil {
		return ctrl.Result{}, err
	}
	dec := rec.Status.Decision
	switch {
	case dec == nil:
		return ctrl.Result{}, nil
	case dec.Outcome == kubemootv1alpha1.RecruitmentApprove:
		return ctrl.Result{}, r.setPhase(ctx, rec, kubemootv1alpha1.RecruitmentApproved, ReasonAdmitted, "approved")
	}
	return r.settle(ctx, rec, kubemootv1alpha1.RecruitmentRefused, reasonDeclined, "a person declined the request")
}

func (r *RecruitmentReconciler) stepApproved(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (ctrl.Result, error) {
	if refused, err := r.endIfThreadSettled(ctx, rec); refused || err != nil {
		return ctrl.Result{}, err
	}
	phase := kubemootv1alpha1.RecruitmentSeating
	if rec.Spec.Scope == kubemootv1alpha1.RecruitScopeCrew {
		phase = kubemootv1alpha1.RecruitmentForming
	}
	return ctrl.Result{}, r.setPhase(ctx, rec, phase, rec.Status.Reason, rec.Status.Message)
}

// endIfThreadSettled ends the request as Failed when its thread is no longer open, and removes whatever it started.
// A request lives exactly as long as its thread: nothing is seated or formed after the end.
func (r *RecruitmentReconciler) endIfThreadSettled(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (bool, error) {
	crew := &kubemootv1alpha1.Crew{}
	err := r.Get(ctx, client.ObjectKey{Namespace: rec.Namespace, Name: rec.Spec.Crew}, crew)
	if err != nil && !apierrors.IsNotFound(err) {
		return false, err
	}
	if err == nil && threadOpen(crew, rec.Spec.ThreadID) {
		return false, nil
	}
	if err := r.removeMade(ctx, rec); err != nil {
		return false, err
	}
	_, err = r.settle(ctx, rec, kubemootv1alpha1.RecruitmentFailed, ReasonThreadSettled, "the thread the request served ended before the help was Ready")
	return true, err
}

// SetupWithManager registers the reconciler. Every wait of a recruitment is for a state that one of these
// watches reports: the Agents it made, the requesting crew's open threads, the namespace's quota, and the
// other recruitments of the namespace (a retired one frees room for a pending one).
func (r *RecruitmentReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&kubemootv1alpha1.Recruitment{}).
		Owns(&kubemootv1alpha1.Agent{}).
		Watches(&kubemootv1alpha1.Crew{}, handler.EnqueueRequestsFromMapFunc(r.recruitmentsOf)).
		Watches(&corev1.ResourceQuota{}, handler.EnqueueRequestsFromMapFunc(r.pendingIn)).
		Watches(&kubemootv1alpha1.Recruitment{}, handler.EnqueueRequestsFromMapFunc(r.pendingIn)).
		Complete(r)
}

// recruitmentsOf maps a crew to the recruitments that ask for it or live at its table.
func (r *RecruitmentReconciler) recruitmentsOf(ctx context.Context, obj client.Object) []reconcile.Request {
	list := &kubemootv1alpha1.RecruitmentList{}
	if err := r.List(ctx, list, client.InNamespace(obj.GetNamespace())); err != nil {
		return nil
	}
	var reqs []reconcile.Request
	for i := range list.Items {
		if list.Items[i].Spec.Crew == obj.GetName() && !list.Items[i].Status.Phase.IsFinal() {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
		}
	}
	return reqs
}

// pendingIn maps an object of a namespace to the recruitments of it that wait for room.
func (r *RecruitmentReconciler) pendingIn(ctx context.Context, obj client.Object) []reconcile.Request {
	list := &kubemootv1alpha1.RecruitmentList{}
	if err := r.List(ctx, list, client.InNamespace(obj.GetNamespace())); err != nil {
		return nil
	}
	var reqs []reconcile.Request
	for i := range list.Items {
		if list.Items[i].Status.Phase == kubemootv1alpha1.RecruitmentPending {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
		}
	}
	return reqs
}
