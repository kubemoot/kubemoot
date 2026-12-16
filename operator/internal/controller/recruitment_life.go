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
	"sort"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// crewThreadStates reads a recruitment's conversation from the requesting crew's open threads, the state the
// operator already tracks: open while the crew has an open thread, idle when it has none, ended when the crew is
// gone. It is the default until the door's conversation state is wired in.
type crewThreadStates struct{ c client.Reader }

// State implements ConversationStates.
func (s crewThreadStates) State(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (ConversationState, error) {
	crew := &kubemootv1alpha1.Crew{}
	err := s.c.Get(ctx, client.ObjectKey{Namespace: rec.Namespace, Name: rec.Spec.Crew}, crew)
	switch {
	case apierrors.IsNotFound(err):
		return ConversationEnded, nil
	case err != nil:
		return ConversationOpen, err
	case len(crew.Status.OpenThreads) > 0 || crew.Status.OpenThreadsOverflow > 0:
		return ConversationOpen, nil
	}
	return ConversationIdle, nil
}

func (r *RecruitmentReconciler) conversations() ConversationStates {
	if r.Conversations != nil {
		return r.Conversations
	}
	return crewThreadStates{c: r.Client}
}

// stepLife is the life of a Ready or Asleep recruitment, by the state of its conversation: active while it has
// an open thread, asleep when it has none, retired when it ended or a slot is needed, promoted by a person.
// No duration and no count decides any of it.
func (r *RecruitmentReconciler) stepLife(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (ctrl.Result, error) {
	if reason, ok := rec.Annotations[annoRecruitRetire]; ok {
		return r.retire(ctx, rec, reason)
	}
	if _, ok := rec.Annotations[annoRecruitPromote]; ok && rec.Spec.Scope == kubemootv1alpha1.RecruitScopeAgent {
		return r.promote(ctx, rec)
	}
	state, err := r.conversations().State(ctx, rec)
	if err != nil {
		return ctrl.Result{}, err
	}
	asleep := rec.Status.Phase == kubemootv1alpha1.RecruitmentAsleep
	switch {
	case state == ConversationEnded:
		return r.retire(ctx, rec, reasonRetireEnd)
	case state == ConversationOpen && asleep:
		return r.wake(ctx, rec)
	case state == ConversationIdle && !asleep:
		return r.sleep(ctx, rec)
	}
	return ctrl.Result{}, nil
}

// setAsleep holds the recruits' workloads at zero replicas or releases them. A sub-crew's Agents are the ones its
// Recruitment made.
func (r *RecruitmentReconciler) setAsleep(ctx context.Context, rec *kubemootv1alpha1.Recruitment, asleep bool) error {
	agents, err := r.madeAgents(ctx, rec)
	if err != nil {
		return err
	}
	for i := range agents {
		if agents[i].Spec.Asleep == asleep {
			continue
		}
		agents[i].Spec.Asleep = asleep
		if err := r.Update(ctx, &agents[i]); err != nil {
			return err
		}
	}
	return nil
}

func (r *RecruitmentReconciler) sleep(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (ctrl.Result, error) {
	if err := r.setAsleep(ctx, rec, true); err != nil {
		return ctrl.Result{}, err
	}
	now := r.now()
	rec.Status.LastActiveTime = &now
	return ctrl.Result{}, r.setPhase(ctx, rec, kubemootv1alpha1.RecruitmentAsleep, "NoOpenThread", "the conversation has no open thread: the recruits are scaled to zero and kept")
}

func (r *RecruitmentReconciler) wake(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (ctrl.Result, error) {
	if err := r.setAsleep(ctx, rec, false); err != nil {
		return ctrl.Result{}, err
	}
	rec.Status.WakeCount++
	return ctrl.Result{}, r.setPhase(ctx, rec, kubemootv1alpha1.RecruitmentWaking, "FollowUp", "a follow-up woke the recruits")
}

// retire carries a retirement out: the ledger entry, then the recruits are deleted. A seat is deleted by name
// and a sub-crew is told to retire, so the Crew controller's write-up promotes its facts to the Moot before it goes.
func (r *RecruitmentReconciler) retire(ctx context.Context, rec *kubemootv1alpha1.Recruitment, reason string) (ctrl.Result, error) {
	if rec.Spec.Scope == kubemootv1alpha1.RecruitScopeCrew {
		done, err := r.retireSubcrew(ctx, rec)
		if err != nil || !done {
			return ctrl.Result{}, err
		}
	} else if err := r.removeMade(ctx, rec); err != nil {
		return ctrl.Result{}, err
	}
	return r.settle(ctx, rec, kubemootv1alpha1.RecruitmentRetired, reason, "the recruits were retired")
}

// retireSubcrew marks the sub-crew for retirement, and reports done once the crew is gone. The mark is the state
// the Crew controller reads: a sub-crew formed by recruitment does not retire on an idle window.
func (r *RecruitmentReconciler) retireSubcrew(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (bool, error) {
	crew := &kubemootv1alpha1.Crew{}
	err := r.Get(ctx, client.ObjectKey{Namespace: rec.Namespace, Name: rec.Status.Crew}, crew)
	if apierrors.IsNotFound(err) {
		return true, r.removeMade(ctx, rec)
	}
	if err != nil {
		return false, err
	}
	if _, marked := crew.Annotations[annoRecruitRetire]; marked {
		return false, nil
	}
	if crew.Annotations == nil {
		crew.Annotations = map[string]string{}
	}
	crew.Annotations[annoRecruitRetire] = rec.Name
	return false, r.Update(ctx, crew)
}

// promote makes the recruits standing members of the crew by removing their owner reference to the Recruitment and
// their recruited-for annotation. Only a person sets the promote annotation, and no threshold decides it.
func (r *RecruitmentReconciler) promote(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (ctrl.Result, error) {
	agents, err := r.madeAgents(ctx, rec)
	if err != nil {
		return ctrl.Result{}, err
	}
	for i := range agents {
		a := &agents[i]
		a.OwnerReferences = withoutOwner(a.OwnerReferences, rec.UID)
		delete(a.Annotations, annoRecruitedFor)
		delete(a.Labels, labelRecruitment)
		if err := r.Update(ctx, a); err != nil {
			return ctrl.Result{}, err
		}
	}
	return r.settle(ctx, rec, kubemootv1alpha1.RecruitmentPromoted, "Promoted", "a person made the recruits standing members of the crew")
}

// freeSlot retires the least recently active sleeping recruitment of the namespace to make room for this one. It
// reports whether it asked one to go. Order is by when a recruit last had an open thread, never by a threshold.
func (r *RecruitmentReconciler) freeSlot(ctx context.Context, rec *kubemootv1alpha1.Recruitment) bool {
	list := &kubemootv1alpha1.RecruitmentList{}
	if err := r.List(ctx, list, client.InNamespace(rec.Namespace)); err != nil {
		return false
	}
	var sleeping []*kubemootv1alpha1.Recruitment
	for i := range list.Items {
		c := &list.Items[i]
		if c.Name != rec.Name && c.Status.Phase == kubemootv1alpha1.RecruitmentAsleep && c.Annotations[annoRecruitRetire] == "" {
			sleeping = append(sleeping, c)
		}
	}
	if len(sleeping) == 0 {
		return false
	}
	sort.Slice(sleeping, func(i, j int) bool { return lessActive(sleeping[i], sleeping[j]) })
	victim := sleeping[0]
	if victim.Annotations == nil {
		victim.Annotations = map[string]string{}
	}
	victim.Annotations[annoRecruitRetire] = reasonSlotNeeded
	return r.Update(ctx, victim) == nil
}

// lessActive orders by last activity, oldest first; a recruitment with no recorded activity goes first, then by
// name so the order is the same every time.
func lessActive(a, b *kubemootv1alpha1.Recruitment) bool {
	ta, tb := a.Status.LastActiveTime, b.Status.LastActiveTime
	switch {
	case ta == nil && tb != nil:
		return true
	case ta != nil && tb == nil:
		return false
	case ta != nil && tb != nil && !ta.Equal(tb):
		return ta.Before(tb)
	}
	return a.Name < b.Name
}
