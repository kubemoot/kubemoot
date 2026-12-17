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
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The reasons a request for help is refused with, beside the ones of the pool.
const (
	// ReasonThreadSettled: the thread the request serves is no longer open. A request lives exactly as long as its thread.
	ReasonThreadSettled = "ThreadSettled"
	// ReasonCrewMissing: the crew that asked does not exist or is being deleted.
	ReasonCrewMissing = "CrewMissing"
	// ReasonOverMaxPerDiscussion: the thread already holds the requests the archetype allows.
	ReasonOverMaxPerDiscussion = "OverMaxPerDiscussion"
	// ReasonToolsBeyondCrew: a template names a tool or tool server no Agent of the crew has.
	ReasonToolsBeyondCrew = "ToolsBeyondCrew"
	// ReasonToolsBeyondParent: a sub-crew's definition names a tool or tool server the parent crew lacks.
	ReasonToolsBeyondParent = "ToolsBeyondParent"
	// ReasonDefinitionEphemeral: the definition is itself an ephemeral crew; a sub-crew is formed from a standing one.
	ReasonDefinitionEphemeral = "DefinitionEphemeral"
	// ReasonNoTemplates: a seat names no template.
	ReasonNoTemplates = "NoTemplates"
	// ReasonScopeNotAllowed: the crew's archetype does not let a request ask for what this one asks for.
	ReasonScopeNotAllowed = "ScopeNotAllowed"
)

// seatChecks are the checks of a request for a seat at the crew's table, in order.
var seatChecks = []formationCheck{
	checkFormationEnabled,
	checkMootLive,
	checkRequestingCrew,
	checkScopeAllowed,
	checkThreadOpen,
	checkPerDiscussion,
	checkTemplatesNamed,
	checkTemplateInPool,
	checkSeatAgentCount,
	checkToolsWithinCrew,
	checkQuotaHeadroom,
}

// subcrewChecks are the checks of a request for an independent sub-crew, in order.
var subcrewChecks = []formationCheck{
	checkFormationEnabled,
	checkMootLive,
	checkRequestingCrew,
	checkScopeAllowed,
	checkThreadOpen,
	checkPerDiscussion,
	checkDefinitionExists,
	checkDefinitionStanding,
	checkDefinitionBaseline,
	checkCrewCount,
	checkAgentCount,
	checkDepth,
	checkToolsWithinParent,
	checkQuotaHeadroom,
}

// AdmitRecruitment answers whether a coordinator's request for help may go ahead now. It is the one gate
// the recruitment controller asks before it seats or forms anything, it reads the cluster and it creates
// nothing. The pool's limits, the budget's room and the approval mode apply to both scopes; each scope adds
// its own checks.
func AdmitRecruitment(ctx context.Context, c client.Reader, moot *kubemootv1alpha1.Moot, req FormationRequest) Decision {
	if req.Scope == kubemootv1alpha1.RecruitScopeAgent {
		req.Agents = int32(len(req.Templates))
		return runAdmission(ctx, c, moot, req, seatChecks)
	}
	req.Parent = req.Crew
	if n, err := countDefinitionAgents(ctx, c, moot.Status.Namespace, req.Definition); err == nil {
		req.Agents = n
	}
	return runAdmission(ctx, c, moot, req, subcrewChecks)
}

func checkRequestingCrew(ctx context.Context, v *poolView) *Decision {
	crew := &kubemootv1alpha1.Crew{}
	err := v.reader.Get(ctx, client.ObjectKey{Namespace: v.moot.Status.Namespace, Name: v.req.Crew}, crew)
	if apierrors.IsNotFound(err) || (err == nil && !crew.DeletionTimestamp.IsZero()) {
		return refuse(ReasonCrewMissing, "crew %s does not exist in namespace %s or is being deleted", v.req.Crew, v.moot.Status.Namespace)
	}
	if err != nil {
		return deferRefusal(ReasonCrewMissing, "crew %s could not be read: %v", v.req.Crew, err)
	}
	v.asker = crew
	return nil
}

// checkThreadOpen refuses when the crew's status no longer lists the thread as open, so nothing is seated or
// formed after the thread's end. A crew with more open threads than its status lists (the overflow) cannot say,
// and the thread is taken as open.
func checkThreadOpen(_ context.Context, v *poolView) *Decision {
	if threadOpen(v.asker, v.req.ThreadID) {
		return nil
	}
	return refuse(ReasonThreadSettled, "thread %s of crew %s is no longer open", v.req.ThreadID, v.req.Crew)
}

func threadOpen(crew *kubemootv1alpha1.Crew, thread string) bool {
	if crew == nil || crew.Status.OpenThreadsOverflow > 0 {
		return true
	}
	return slices.ContainsFunc(crew.Status.OpenThreads, func(o kubemootv1alpha1.OpenThread) bool { return o.ID == thread })
}

// checkPerDiscussion counts the thread's requests the operator has honored, so the limit does not rest on the
// coordinator's own count.
func checkPerDiscussion(ctx context.Context, v *poolView) *Decision {
	if v.req.MaxPerDiscussion == nil {
		return nil
	}
	list := &kubemootv1alpha1.RecruitmentList{}
	if err := v.reader.List(ctx, list, client.InNamespace(v.moot.Status.Namespace)); err != nil {
		return deferRefusal(ReasonOverMaxPerDiscussion, "the requests of thread %s could not be listed: %v", v.req.ThreadID, err)
	}
	var honored int32
	for i := range list.Items {
		r := &list.Items[i]
		if r.Spec.ThreadID == v.req.ThreadID && r.Spec.RequestID != v.req.RequestID && countsAsHonored(r.Status.Phase) {
			honored++
		}
	}
	if honored >= *v.req.MaxPerDiscussion {
		return refuse(ReasonOverMaxPerDiscussion, "thread %s holds %d requests, limit %d", v.req.ThreadID, honored, *v.req.MaxPerDiscussion)
	}
	return nil
}

// countsAsHonored: only a request that passed admission uses the thread's allowance. A request that waits to be
// judged (Pending, NeedsApproval) or was refused or failed made nothing yet, so two requests that arrive together
// are judged one after the other and the second sees the first once it is Approved.
func countsAsHonored(p kubemootv1alpha1.RecruitmentPhase) bool {
	switch p {
	case kubemootv1alpha1.RecruitmentApproved, kubemootv1alpha1.RecruitmentSeating, kubemootv1alpha1.RecruitmentForming,
		kubemootv1alpha1.RecruitmentReady, kubemootv1alpha1.RecruitmentRetired, kubemootv1alpha1.RecruitmentPromoted:
		return true
	}
	return false
}

// checkScopeAllowed refuses a request for what the crew's archetype does not allow: a seat under scope crew, or
// a sub-crew under scope agent (the default). Scope both allows either.
func checkScopeAllowed(_ context.Context, v *poolView) *Decision {
	allowed := v.req.AllowedScope
	if allowed == "" {
		allowed = kubemootv1alpha1.ArchetypeRecruitScope(kubemootv1alpha1.RecruitScopeAgent)
	}
	if allowed == kubemootv1alpha1.ArchetypeRecruitBoth || string(allowed) == string(v.req.Scope) {
		return nil
	}
	return refuse(ReasonScopeNotAllowed, "the archetype of crew %s lets a request ask for scope %s, not %s",
		v.req.Crew, allowed, v.req.Scope)
}

func checkTemplatesNamed(_ context.Context, v *poolView) *Decision {
	if len(v.req.Templates) > 0 {
		return nil
	}
	return refuse(ReasonNoTemplates, "a seat names no template")
}

// checkSeatAgentCount counts the crew's own live Agents and the seats already made with the new ones.
func checkSeatAgentCount(ctx context.Context, v *poolView) *Decision {
	have, err := countCrewAgents(ctx, v.reader, v.moot.Status.Namespace, v.req.Crew)
	if err != nil {
		return deferRefusal(ReasonOverMaxAgents, "the agents of crew %s could not be listed: %v", v.req.Crew, err)
	}
	if have+v.req.Agents > v.policy.MaxAgentsPerCrew {
		return refuse(ReasonOverMaxAgents, "crew %s holds %d agents and the seat adds %d, limit %d per crew", v.req.Crew, have, v.req.Agents, v.policy.MaxAgentsPerCrew)
	}
	return nil
}

func checkDefinitionStanding(ctx context.Context, v *poolView) *Decision {
	def := &kubemootv1alpha1.Crew{}
	if err := v.reader.Get(ctx, client.ObjectKey{Namespace: v.moot.Status.Namespace, Name: v.req.Definition}, def); err != nil {
		return deferRefusal(ReasonDefinitionMissing, "crew definition %s could not be read: %v", v.req.Definition, err)
	}
	if def.IsEphemeral() {
		return refuse(ReasonDefinitionEphemeral, "crew definition %s is an ephemeral crew: a sub-crew is formed from a standing one", v.req.Definition)
	}
	return nil
}

func checkToolsWithinCrew(ctx context.Context, v *poolView) *Decision {
	allowed, err := crewToolSet(ctx, v.reader, v.moot.Status.Namespace, v.req.Crew)
	if err != nil {
		return deferRefusal(ReasonToolsBeyondCrew, "the tools of crew %s could not be read: %v", v.req.Crew, err)
	}
	for _, name := range v.req.Templates {
		tmpl := &kubemootv1alpha1.Agent{}
		if err := v.reader.Get(ctx, client.ObjectKey{Namespace: v.moot.Status.Namespace, Name: name}, tmpl); err != nil {
			return deferRefusal(ReasonToolsBeyondCrew, "template %s could not be read: %v", name, err)
		}
		if extra := toolsBeyond(agentToolSet(tmpl), allowed); len(extra) > 0 {
			return refuse(ReasonToolsBeyondCrew, "template %s names %v, which no agent of crew %s has", name, extra, v.req.Crew)
		}
	}
	return nil
}

func checkToolsWithinParent(ctx context.Context, v *poolView) *Decision {
	ns := v.moot.Status.Namespace
	allowed, err := crewToolSet(ctx, v.reader, ns, v.req.Crew)
	if err != nil {
		return deferRefusal(ReasonToolsBeyondParent, "the tools of crew %s could not be read: %v", v.req.Crew, err)
	}
	wanted, err := crewToolSet(ctx, v.reader, ns, v.req.Definition)
	if err != nil {
		return deferRefusal(ReasonToolsBeyondParent, "the tools of crew definition %s could not be read: %v", v.req.Definition, err)
	}
	if extra := toolsBeyond(wanted, allowed); len(extra) > 0 {
		return refuse(ReasonToolsBeyondParent, "crew definition %s names %v, which no agent of parent crew %s has", v.req.Definition, extra, v.req.Crew)
	}
	return nil
}

// crewAgents lists a crew's Agents that run: those of the namespace labeled for the crew, templates left out.
func crewAgents(ctx context.Context, c client.Reader, namespace, crew string) ([]kubemootv1alpha1.Agent, error) {
	return liveAgents(ctx, c, client.InNamespace(namespace), client.MatchingLabels{labelCrew: crew})
}

func countCrewAgents(ctx context.Context, c client.Reader, namespace, crew string) (int32, error) {
	agents, err := crewAgents(ctx, c, namespace, crew)
	return int32(len(agents)), err
}

func countDefinitionAgents(ctx context.Context, c client.Reader, namespace, definition string) (int32, error) {
	return countCrewAgents(ctx, c, namespace, definition)
}

// toolSet is the tools and tool servers an Agent names: each enabledTools entry, and each MCPServer it references.
type toolSet map[string]struct{}

func agentToolSet(a *kubemootv1alpha1.Agent) toolSet {
	set := toolSet{}
	for _, t := range a.Spec.EnabledTools {
		set["tool:"+t] = struct{}{}
	}
	for _, s := range a.Spec.MCPServers {
		set["server:"+s.Name] = struct{}{}
	}
	return set
}

func crewToolSet(ctx context.Context, c client.Reader, namespace, crew string) (toolSet, error) {
	agents, err := crewAgents(ctx, c, namespace, crew)
	if err != nil {
		return nil, err
	}
	set := toolSet{}
	for i := range agents {
		for k := range agentToolSet(&agents[i]) {
			set[k] = struct{}{}
		}
	}
	return set, nil
}

// toolsBeyond are the entries of want that allowed lacks, sorted.
func toolsBeyond(want, allowed toolSet) []string {
	var extra []string
	for k := range want {
		if _, ok := allowed[k]; !ok {
			extra = append(extra, k)
		}
	}
	slices.Sort(extra)
	return extra
}
