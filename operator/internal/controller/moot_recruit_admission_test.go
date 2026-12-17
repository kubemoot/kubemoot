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
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	recruitTable  = "table"
	recruitThread = "thread-1"
	recruitReq    = "req-00000001"
	recruitTool   = "workspace_grep"
)

// recruitTableCrew is the crew that asks: it has the thread open.
func recruitTableCrew(threads ...string) *kubemootv1alpha1.Crew {
	c := poolCrew(recruitTable, "", false)
	for _, id := range threads {
		c.Status.OpenThreads = append(c.Status.OpenThreads, kubemootv1alpha1.OpenThread{ID: id})
	}
	return c
}

func recruitAgent(name, crew string, tools ...string) *kubemootv1alpha1.Agent {
	a := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: poolNS, Labels: map[string]string{labelCrew: crew}}}
	a.Spec.EnabledTools = tools
	return a
}

func recruitTemplate(tools ...string) *kubemootv1alpha1.Agent {
	a := poolTemplateAgent(true)
	a.Spec.EnabledTools = tools
	return a
}

func seatReq() FormationRequest {
	return FormationRequest{Scope: kubemootv1alpha1.RecruitScopeAgent, Crew: recruitTable, ThreadID: recruitThread,
		RequestID: recruitReq, Templates: []string{poolTemplate}, MaxPerDiscussion: poolPtr(int32(1))}
}

func subcrewReq() FormationRequest {
	return FormationRequest{Scope: kubemootv1alpha1.RecruitScopeCrew, Crew: recruitTable, ThreadID: recruitThread,
		RequestID: recruitReq, Definition: poolDefinition, MaxPerDiscussion: poolPtr(int32(1)),
		AllowedScope: kubemootv1alpha1.ArchetypeRecruitBoth}
}

func recruitment(thread, id string, phase kubemootv1alpha1.RecruitmentPhase) *kubemootv1alpha1.Recruitment {
	return &kubemootv1alpha1.Recruitment{
		ObjectMeta: metav1.ObjectMeta{Name: "r-" + id, Namespace: poolNS},
		Spec:       kubemootv1alpha1.RecruitmentSpec{ThreadID: thread, RequestID: id},
		Status:     kubemootv1alpha1.RecruitmentStatus{Phase: phase},
	}
}

type recruitCase struct {
	name   string
	moot   *kubemootv1alpha1.Moot
	req    FormationRequest
	objs   []client.Object
	reason string
}

func seatObjects(extra ...client.Object) []client.Object {
	return append([]client.Object{recruitTableCrew(recruitThread), recruitAgent("lead", recruitTable, recruitTool), recruitTemplate(recruitTool)}, extra...)
}

func subcrewObjects(def *kubemootv1alpha1.Crew) []client.Object {
	return []client.Object{recruitTableCrew(recruitThread), recruitAgent("lead", recruitTable, recruitTool), def,
		recruitAgent("reviewer", poolDefinition, recruitTool), poolSuite(poolDefinition, kubemootv1alpha1.CrewFitnessSuitePhaseCompleted, 5)}
}

func seatCases() []recruitCase {
	withReq := func(f func(*FormationRequest)) FormationRequest { r := seatReq(); f(&r); return r }
	return []recruitCase{
		{"a seat that fits is admitted", poolMoot(nil), seatReq(), seatObjects(), ReasonAdmitted},
		{"formation off", mootIn(poolNS), seatReq(), seatObjects(), ReasonFormationOff},
		{"the asking crew is gone", poolMoot(nil), seatReq(), seatObjects()[1:], ReasonCrewMissing},
		{"the thread is settled", poolMoot(nil), seatReq(), append([]client.Object{recruitTableCrew()}, seatObjects()[1:]...), ReasonThreadSettled},
		{"the thread is another", poolMoot(nil), withReq(func(r *FormationRequest) { r.ThreadID = "other" }), seatObjects(), ReasonThreadSettled},
		{"no template named", poolMoot(nil), withReq(func(r *FormationRequest) { r.Templates = nil }), seatObjects(), ReasonNoTemplates},
		{"template missing", poolMoot(nil), withReq(func(r *FormationRequest) { r.Templates = []string{"ghost"} }), seatObjects(), ReasonTemplateMissing},
		{"a template without the flag", poolMoot(nil), seatReq(), []client.Object{recruitTableCrew(recruitThread), recruitAgent("lead", recruitTable, recruitTool),
			recruitAgent(poolTemplate, "x", recruitTool)}, ReasonTemplateMissing},
		{"template outside the pool", poolMoot(nil), seatReq(), []client.Object{recruitTableCrew(recruitThread), recruitAgent("lead", recruitTable, recruitTool),
			poolTemplateAgent(false)}, ReasonTemplateNotInPool},
		{"the crew would hold too many agents", poolMoot(func(c *kubemootv1alpha1.MootCrews) {
			c.Limits = &kubemootv1alpha1.MootLimits{MaxAgentsPerCrew: poolPtr(int32(1))}
		}),
			seatReq(), seatObjects(), ReasonOverMaxAgents},
		{"a tool beyond the crew's", poolMoot(nil), seatReq(), []client.Object{recruitTableCrew(recruitThread), recruitAgent("lead", recruitTable, recruitTool),
			recruitTemplate(recruitTool, "execute_code")}, ReasonToolsBeyondCrew},
		{"the thread's allowance is used", poolMoot(nil), seatReq(), seatObjects(recruitment(recruitThread, "req-00000002", kubemootv1alpha1.RecruitmentReady)), ReasonOverMaxPerDiscussion},
		{"a refused request leaves the allowance", poolMoot(nil), seatReq(), seatObjects(recruitment(recruitThread, "req-00000002", kubemootv1alpha1.RecruitmentRefused)), ReasonAdmitted},
		{"a request still waiting to be judged leaves the allowance", poolMoot(nil), seatReq(), seatObjects(recruitment(recruitThread, "req-00000002", kubemootv1alpha1.RecruitmentPending)), ReasonAdmitted},
		{"a request waiting for approval leaves the allowance", poolMoot(nil), seatReq(), seatObjects(recruitment(recruitThread, "req-00000002", kubemootv1alpha1.RecruitmentNeedsApproval)), ReasonAdmitted},
		{"an approved request uses the allowance", poolMoot(nil), seatReq(), seatObjects(recruitment(recruitThread, "req-00000002", kubemootv1alpha1.RecruitmentApproved)), ReasonOverMaxPerDiscussion},
		{"the request itself is not counted", poolMoot(nil), seatReq(), seatObjects(recruitment(recruitThread, recruitReq, kubemootv1alpha1.RecruitmentPending)), ReasonAdmitted},
		{"no allowance set means the Moot's quotas alone bound the thread", poolMoot(nil), withReq(func(r *FormationRequest) { r.MaxPerDiscussion = nil }),
			seatObjects(recruitment(recruitThread, "req-00000002", kubemootv1alpha1.RecruitmentReady)), ReasonAdmitted},
		{"an allowance of zero honors none", poolMoot(nil), withReq(func(r *FormationRequest) { r.MaxPerDiscussion = poolPtr(int32(0)) }), seatObjects(), ReasonOverMaxPerDiscussion},
	}
}

func subcrewCases() []recruitCase {
	standing := poolCrew(poolDefinition, "", false)
	ephemeral := poolCrew(poolDefinition, recruitTable, true)
	return []recruitCase{
		{"a sub-crew that fits is admitted", poolMoot(nil), subcrewReq(), subcrewObjects(standing), ReasonAdmitted},
		{"an ephemeral definition", poolMoot(nil), subcrewReq(), subcrewObjects(ephemeral), ReasonDefinitionEphemeral},
		{"a definition that is gone", poolMoot(nil), subcrewReq(), subcrewObjects(standing)[:2], ReasonDefinitionMissing},
		{"a definition with no baseline", poolMoot(nil), subcrewReq(), subcrewObjects(standing)[:4], ReasonNoBaseline},
		{"too many crews", poolMoot(func(c *kubemootv1alpha1.MootCrews) {
			c.Limits = &kubemootv1alpha1.MootLimits{MaxCrews: poolPtr(int32(2))}
		}),
			subcrewReq(), subcrewObjects(standing), ReasonOverMaxCrews},
		{"too deep", poolMoot(func(c *kubemootv1alpha1.MootCrews) {
			c.Limits = &kubemootv1alpha1.MootLimits{MaxDepth: poolPtr(int32(1))}
		}),
			subcrewReq(), subcrewObjects(standing), ReasonOverMaxDepth},
		{"a tool beyond the parent's", poolMoot(nil), subcrewReq(), append(subcrewObjects(standing), recruitAgent("extra", poolDefinition, "execute_code")), ReasonToolsBeyondParent},
		{"the thread is settled", poolMoot(nil), subcrewReq(), append([]client.Object{recruitTableCrew()}, subcrewObjects(standing)[1:]...), ReasonThreadSettled},
	}
}

func TestAdmitRecruitmentSeatEveryCase(t *testing.T) { runRecruitCases(t, seatCases()) }

func TestAdmitRecruitmentSubcrewEveryCase(t *testing.T) { runRecruitCases(t, subcrewCases()) }

func runRecruitCases(t *testing.T, cases []recruitCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := AdmitRecruitment(context.Background(), mootFakeClient(t, tc.objs...), tc.moot, tc.req)
			if got.Reason != tc.reason {
				t.Fatalf("reason %q (%s), want %q", got.Reason, got.Message, tc.reason)
			}
			if got.Allowed != (tc.reason == ReasonAdmitted) {
				t.Errorf("allowed %v for reason %s", got.Allowed, got.Reason)
			}
		})
	}
}

// The approval mode asks a person after every limit holds, and never before.
func TestAdmitRecruitmentAsksApprovalOnlyAfterTheLimitsHold(t *testing.T) {
	asker := poolMoot(func(c *kubemootv1alpha1.MootCrews) { c.Formation.Approval = kubemootv1alpha1.FormationApprovalAsker })
	got := AdmitRecruitment(context.Background(), mootFakeClient(t, seatObjects()...), asker, seatReq())
	if !got.NeedsApproval || got.Reason != ReasonNeedsApproval {
		t.Errorf("fitting seat: %+v", got)
	}
	over := seatReq()
	over.Templates = []string{"ghost"}
	got = AdmitRecruitment(context.Background(), mootFakeClient(t, seatObjects()...), asker, over)
	if got.NeedsApproval || got.Allowed {
		t.Errorf("a request over a limit is never put to a person: %+v", got)
	}
}

// The archetype's scope says what a request may ask for: agent (the default) a seat, crew a sub-crew, both either.
func TestAdmissionHoldsARequestToTheScopeOfTheArchetype(t *testing.T) {
	standing := poolCrew(poolDefinition, "", false)
	cases := []struct {
		name    string
		allowed kubemootv1alpha1.ArchetypeRecruitScope
		sub     bool
		reason  string
	}{
		{"a seat under the default scope", "", false, ReasonAdmitted},
		{"a sub-crew under the default scope", "", true, ReasonScopeNotAllowed},
		{"a seat under agent", kubemootv1alpha1.ArchetypeRecruitScope("agent"), false, ReasonAdmitted},
		{"a sub-crew under agent", kubemootv1alpha1.ArchetypeRecruitScope("agent"), true, ReasonScopeNotAllowed},
		{"a seat under crew", kubemootv1alpha1.ArchetypeRecruitScope("crew"), false, ReasonScopeNotAllowed},
		{"a sub-crew under crew", kubemootv1alpha1.ArchetypeRecruitScope("crew"), true, ReasonAdmitted},
		{"a seat under both", kubemootv1alpha1.ArchetypeRecruitBoth, false, ReasonAdmitted},
		{"a sub-crew under both", kubemootv1alpha1.ArchetypeRecruitBoth, true, ReasonAdmitted},
	}
	for _, c := range cases {
		req, objs := seatReq(), seatObjects()
		if c.sub {
			req, objs = subcrewReq(), subcrewObjects(standing)
		}
		req.AllowedScope = c.allowed
		d := AdmitRecruitment(context.Background(), mootFakeClient(t, objs...), poolMoot(nil), req)
		if d.Reason != c.reason {
			t.Errorf("%s: reason %q (%s), want %q", c.name, d.Reason, d.Message, c.reason)
		}
		if c.reason == ReasonScopeNotAllowed && !strings.Contains(d.Message, "lets a request ask for scope") {
			t.Errorf("%s: the refusal does not say why: %q", c.name, d.Message)
		}
	}
}
