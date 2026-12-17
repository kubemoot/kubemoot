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

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// crewThreadStates reads a recruitment's conversation from the requesting crew's open threads, the state the
// operator already tracks: open while the crew has an open thread, idle when it has none, ended when the crew is
// gone. The Recruitment's own record of an ended conversation comes first.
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

// recordedStates is where a recruitment's conversation stands: ended when the Recruitment records it (the door
// does when a person deletes the conversation, and the retention cleanup does when it expires one), else what the
// requesting crew's threads say.
type recordedStates struct{ crews ConversationStates }

// State implements ConversationStates.
func (s recordedStates) State(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (ConversationState, error) {
	if rec.Status.ConversationEnded {
		return ConversationEnded, nil
	}
	return s.crews.State(ctx, rec)
}

// conversations is where a recruitment's conversation stands: the wired source, or the record and the requesting
// crew's threads.
func (r *RecruitmentReconciler) conversations() ConversationStates {
	if r.Conversations != nil {
		return r.Conversations
	}
	return recordedStates{crews: crewThreadStates{c: r.Client}}
}

// stepLife is the life of a Ready recruitment, by the state of its conversation: active while the conversation
// is open, retired when it ended or a person retires it, promoted by a person. No duration and no count decides
// any of it.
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
	if state == ConversationEnded {
		return r.retire(ctx, rec, reasonRetireEnd)
	}
	return ctrl.Result{}, nil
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
