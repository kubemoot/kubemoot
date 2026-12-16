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
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// madeName is the name of what a request makes from a source: the source's name and the first characters of the
// request id. It is a function of the two, so a request replayed makes nothing twice.
func madeName(source, requestID string) string {
	suffix := requestID
	if len(suffix) > suffixLen {
		suffix = suffix[:suffixLen]
	}
	room := maxNameLen - len(suffix) - 1
	if len(source) > room {
		source = source[:room]
	}
	return source + "-" + suffix
}

// seatAgent is the Agent a template becomes at the crew's table: the template's spec as a live Agent of the
// requesting crew, owned by the Recruitment so it goes when the record goes.
func seatAgent(rec *kubemootv1alpha1.Recruitment, tmpl *kubemootv1alpha1.Agent) *kubemootv1alpha1.Agent {
	return copyAgent(rec, tmpl, madeName(tmpl.Name, rec.Spec.RequestID), rec.Spec.Crew, map[string]string{
		annoTemplateFrom: tmpl.Name,
		annoRecruitedFor: rec.Spec.ThreadID,
	})
}

// copyAgent copies a source Agent into a live Agent of a crew. Labels are the source's with the crew's in place of
// its own.
func copyAgent(rec *kubemootv1alpha1.Recruitment, src *kubemootv1alpha1.Agent, name, crew string, annotations map[string]string) *kubemootv1alpha1.Agent {
	a := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: rec.Namespace, Annotations: annotations}}
	a.Labels = map[string]string{}
	for k, v := range src.Labels {
		a.Labels[k] = v
	}
	a.Labels[labelCrew] = crew
	a.Labels[labelRecruitment] = rec.Name
	src.Spec.DeepCopyInto(&a.Spec)
	a.Spec.Template, a.Spec.Asleep = false, false
	return a
}

// ensureMade creates what the request asks for if it is not there yet, and returns the names of the Agents.
func (r *RecruitmentReconciler) ensureMade(ctx context.Context, rec *kubemootv1alpha1.Recruitment) ([]string, error) {
	if rec.Spec.Scope == kubemootv1alpha1.RecruitScopeCrew {
		return r.ensureSubcrew(ctx, rec)
	}
	names := make([]string, 0, len(rec.Spec.Templates))
	for _, name := range rec.Spec.Templates {
		tmpl := &kubemootv1alpha1.Agent{}
		if err := r.Get(ctx, client.ObjectKey{Namespace: rec.Namespace, Name: name}, tmpl); err != nil {
			return nil, fmt.Errorf("reading template %s: %w", name, err)
		}
		seat := seatAgent(rec, tmpl)
		if err := r.createOwned(ctx, rec, seat); err != nil {
			return nil, err
		}
		names = append(names, seat.Name)
	}
	return names, nil
}

// createOwned creates the object owned by the Recruitment, or accepts the one that is already there.
func (r *RecruitmentReconciler) createOwned(ctx context.Context, rec *kubemootv1alpha1.Recruitment, obj client.Object) error {
	if err := controllerutil.SetControllerReference(rec, obj, r.Scheme()); err != nil {
		return err
	}
	if err := r.Create(ctx, obj); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("creating %s: %w", obj.GetName(), err)
	}
	return nil
}

// ensureSubcrew forms the ephemeral crew from the definition, copies its Agents and the scheduling policies keyed
// to its name, and shares every other object by name: the prompt modules, tool servers and gateway of the
// namespace. Its streams, buckets and users come from the Crew controller as for any crew. Nothing of the parent's
// is granted to it and its crew-scope memory starts empty.
func (r *RecruitmentReconciler) ensureSubcrew(ctx context.Context, rec *kubemootv1alpha1.Recruitment) ([]string, error) {
	def := &kubemootv1alpha1.Crew{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: rec.Namespace, Name: rec.Spec.Definition}, def); err != nil {
		return nil, fmt.Errorf("reading crew definition %s: %w", rec.Spec.Definition, err)
	}
	name := madeName(def.Name, rec.Spec.RequestID)
	if err := r.ensureCrewObject(ctx, rec, def, name); err != nil {
		return nil, err
	}
	if err := r.copyPolicies(ctx, rec, def.Name, name); err != nil {
		return nil, err
	}
	agents, err := crewAgents(ctx, r.Client, rec.Namespace, def.Name)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(agents))
	for i := range agents {
		cp := copyAgent(rec, &agents[i], madeName(agents[i].Name, rec.Spec.RequestID), name, map[string]string{annoCopiedFrom: agents[i].Name})
		if err := r.createOwned(ctx, rec, cp); err != nil {
			return nil, err
		}
		names = append(names, cp.Name)
	}
	slices.Sort(names)
	return names, nil
}

// subcrew is the ephemeral Crew a definition becomes: owned by the Moot and the parent crew, and by the
// Recruitment, with the lifecycle the operator keeps (the requester's digest, the purpose, the parent).
func subcrew(rec *kubemootv1alpha1.Recruitment, def *kubemootv1alpha1.Crew, name string) *kubemootv1alpha1.Crew {
	c := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: rec.Namespace,
		Labels:      map[string]string{labelRecruitment: rec.Name},
		Annotations: map[string]string{annoCopiedFrom: def.Name}}}
	def.Spec.DeepCopyInto(&c.Spec)
	c.Spec.Purpose = rec.Spec.Purpose
	c.Spec.Lifecycle = &kubemootv1alpha1.CrewLifecycle{
		Mode: kubemootv1alpha1.CrewLifecycleEphemeral, Parent: rec.Spec.Crew, FormerHash: rec.Spec.RequesterHash}
	if rec.Spec.Memory == kubemootv1alpha1.RecruitmentMemoryCrewOnly {
		c.Annotations[annoMemoryScope] = string(kubemootv1alpha1.RecruitmentMemoryCrewOnly)
	}
	return c
}

func (r *RecruitmentReconciler) ensureCrewObject(ctx context.Context, rec *kubemootv1alpha1.Recruitment, def *kubemootv1alpha1.Crew, name string) error {
	c := subcrew(rec, def, name)
	parent := &kubemootv1alpha1.Crew{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: rec.Namespace, Name: rec.Spec.Crew}, parent); err != nil {
		return fmt.Errorf("reading the parent crew %s: %w", rec.Spec.Crew, err)
	}
	if err := controllerutil.SetOwnerReference(parent, c, r.Scheme()); err != nil {
		return err
	}
	if moot, err := r.moot(ctx, rec); err == nil && moot != nil {
		if err := controllerutil.SetOwnerReference(moot, c, r.Scheme()); err != nil {
			return err
		}
	}
	return r.createOwned(ctx, rec, c)
}

// copyPolicies copies each CrewSchedulingPolicy keyed to the definition, keyed to the sub-crew: a policy applies to
// a crew by name, so without the copy the sub-crew would run on the defaults, not on its definition's archetype and
// model rules. A policy that names no crew applies to every crew and needs no copy.
func (r *RecruitmentReconciler) copyPolicies(ctx context.Context, rec *kubemootv1alpha1.Recruitment, definition, crew string) error {
	list := &kubemootv1alpha1.CrewSchedulingPolicyList{}
	if err := r.List(ctx, list, client.InNamespace(rec.Namespace)); err != nil {
		return err
	}
	for i := range list.Items {
		src := &list.Items[i]
		if src.Spec.CrewRef != definition {
			continue
		}
		cp := &kubemootv1alpha1.CrewSchedulingPolicy{ObjectMeta: metav1.ObjectMeta{Name: madeName(src.Name, rec.Spec.RequestID),
			Namespace: rec.Namespace, Labels: map[string]string{labelRecruitment: rec.Name, labelCrew: crew},
			Annotations: map[string]string{annoCopiedFrom: src.Name}}}
		src.Spec.DeepCopyInto(&cp.Spec)
		cp.Spec.CrewRef = crew
		if err := r.createOwned(ctx, rec, cp); err != nil {
			return err
		}
	}
	return nil
}

// madeAgents are the Agents the recruitment made, found by its label.
func (r *RecruitmentReconciler) madeAgents(ctx context.Context, rec *kubemootv1alpha1.Recruitment) ([]kubemootv1alpha1.Agent, error) {
	list := &kubemootv1alpha1.AgentList{}
	if err := r.List(ctx, list, client.InNamespace(rec.Namespace), client.MatchingLabels{labelRecruitment: rec.Name}); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// removeMade deletes what the request started. The owner references would do it when the record goes; here the
// record stays, so the objects are deleted by name.
func (r *RecruitmentReconciler) removeMade(ctx context.Context, rec *kubemootv1alpha1.Recruitment) error {
	agents, err := r.madeAgents(ctx, rec)
	if err != nil {
		return err
	}
	for i := range agents {
		if err := client.IgnoreNotFound(r.Delete(ctx, &agents[i])); err != nil {
			return err
		}
	}
	return r.removeSubcrewObjects(ctx, rec)
}

func (r *RecruitmentReconciler) removeSubcrewObjects(ctx context.Context, rec *kubemootv1alpha1.Recruitment) error {
	if rec.Spec.Scope != kubemootv1alpha1.RecruitScopeCrew {
		return nil
	}
	sel := client.MatchingLabels{labelRecruitment: rec.Name}
	policies := &kubemootv1alpha1.CrewSchedulingPolicyList{}
	if err := r.List(ctx, policies, client.InNamespace(rec.Namespace), sel); err != nil {
		return err
	}
	for i := range policies.Items {
		if err := client.IgnoreNotFound(r.Delete(ctx, &policies.Items[i])); err != nil {
			return err
		}
	}
	crews := &kubemootv1alpha1.CrewList{}
	if err := r.List(ctx, crews, client.InNamespace(rec.Namespace), sel); err != nil {
		return err
	}
	for i := range crews.Items {
		if err := client.IgnoreNotFound(r.Delete(ctx, &crews.Items[i])); err != nil {
			return err
		}
	}
	return nil
}

// readiness is what the made agents say: ready when every one is Ready, failed with its message when one cannot
// be scheduled, and waiting otherwise.
type readiness int

const (
	madeWaiting readiness = iota
	madeReady
	madeUnschedulable
)

func (r *RecruitmentReconciler) readiness(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (readiness, string, error) {
	agents, err := r.madeAgents(ctx, rec)
	if err != nil {
		return madeWaiting, "", err
	}
	if len(agents) == 0 {
		return madeWaiting, "", nil
	}
	state := madeReady
	for i := range agents {
		switch {
		case agents[i].Status.Phase == phaseUnsched:
			return madeUnschedulable, fmt.Sprintf("agent %s: %s", agents[i].Name, agents[i].Status.Message), nil
		case !agents[i].Status.Ready:
			state = madeWaiting
		}
	}
	return state, "", nil
}

// stepMaking makes what the request asks for, then waits for the made agents to be Ready. A request still bound to
// its thread ends as Failed when the thread settles first; a woken recruit is not bound to it.
func (r *RecruitmentReconciler) stepMaking(ctx context.Context, rec *kubemootv1alpha1.Recruitment) (ctrl.Result, error) {
	first := rec.Status.Phase != kubemootv1alpha1.RecruitmentWaking
	if first {
		if ended, err := r.endIfThreadSettled(ctx, rec); ended || err != nil {
			return ctrl.Result{}, err
		}
	}
	names, err := r.ensureMade(ctx, rec)
	if err != nil {
		return ctrl.Result{}, err
	}
	state, msg, err := r.readiness(ctx, rec)
	if err != nil {
		return ctrl.Result{}, err
	}
	switch {
	case state == madeUnschedulable && first:
		if err := r.removeMade(ctx, rec); err != nil {
			return ctrl.Result{}, err
		}
		return r.settle(ctx, rec, kubemootv1alpha1.RecruitmentFailed, reasonUnschedule, msg)
	case state == madeReady:
		return r.becomeReady(ctx, rec, names)
	}
	return ctrl.Result{}, r.recordMade(ctx, rec, names)
}

// recordMade writes the names of what was made into the status once.
func (r *RecruitmentReconciler) recordMade(ctx context.Context, rec *kubemootv1alpha1.Recruitment, names []string) error {
	crew := ""
	if rec.Spec.Scope == kubemootv1alpha1.RecruitScopeCrew {
		crew = madeName(rec.Spec.Definition, rec.Spec.RequestID)
	}
	if slices.Equal(rec.Status.Agents, names) && rec.Status.Crew == crew {
		return nil
	}
	rec.Status.Agents, rec.Status.Crew = names, crew
	return r.Status().Update(ctx, rec)
}

func (r *RecruitmentReconciler) becomeReady(ctx context.Context, rec *kubemootv1alpha1.Recruitment, names []string) (ctrl.Result, error) {
	woken := rec.Status.Phase == kubemootv1alpha1.RecruitmentWaking
	rec.Status.Agents = names
	if rec.Spec.Scope == kubemootv1alpha1.RecruitScopeCrew {
		rec.Status.Crew = madeName(rec.Spec.Definition, rec.Spec.RequestID)
	}
	if !woken {
		r.record(ctx, rec, readyAction(rec.Spec.Scope), ReasonAdmitted)
	}
	return ctrl.Result{}, r.setPhase(ctx, rec, kubemootv1alpha1.RecruitmentReady, rec.Status.Reason, "the recruits are Ready")
}
