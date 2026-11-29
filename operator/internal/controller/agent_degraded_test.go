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

	corev1 "k8s.io/api/core/v1"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// weakCatalog is a catalog whose models lack tool calling (the pilot's policy requires it).
func weakCatalog() []client.Object {
	small := opServer("ollama-a", aiv1alpha1.ServerTypeOllama, catEntryOf(selModel8, aiv1alpha1.SizeSmall))
	big := opServer("vllm-a", aiv1alpha1.ServerTypeVLLM, catEntryOf(candModel32, aiv1alpha1.SizeLarge, candReasoning))
	return []client.Object{small, big, pilotComputePolicy(aiv1alpha1.SchedulingRule{PreferFaster: 50})}
}

func TestPhaseDegradesToTheModelMeetingTheMostInsteadOfFailing(t *testing.T) {
	r, _ := catalogReconciler(t, weakCatalog()...)
	agent := pilotAgent(computeAgent, testToolCalling, candReasoning)

	pick, err := r.pickModel(context.Background(), agent, phaseMulling)
	if err != nil {
		t.Fatalf("a phase no model fully serves must not fail: %v", err)
	}
	if len(pick.Unmet) != 1 || pick.Unmet[0] != testToolCalling {
		t.Errorf("the pick lacks tool-calling: %v", pick.Unmet)
	}
	if !strings.Contains(pick.Reason, testToolCalling) {
		t.Errorf("the reason says what is missing: %q", pick.Reason)
	}
	for _, c := range pick.Candidates {
		if len(c.Unmet) != 1 {
			t.Errorf("every candidate carries what it lacks: %+v", c)
		}
	}
	if len(pick.Candidates) != 2 {
		t.Errorf("every available model is a candidate: %+v", pick.Candidates)
	}
}

func TestADegradedPickPrefersTheModelWithMoreOfWhatWasAsked(t *testing.T) {
	objs := weakCatalog()
	policy := objs[2].(*aiv1alpha1.CrewSchedulingPolicy)
	toolsAndReasoning := &metav1.LabelSelector{MatchLabels: map[string]string{selToolLabel: valueTrue, selReasonLabel: valueTrue}}
	policy.Spec.Rules[0].Require = toolsAndReasoning
	r, _ := catalogReconciler(t, objs...)

	pick, err := r.pickModel(context.Background(), pilotAgent(computeAgent, testToolCalling, candReasoning), phaseMulling)
	if err != nil {
		t.Fatal(err)
	}
	if pick.ModelID != candModel32 || len(pick.Unmet) != 1 || pick.Unmet[0] != testToolCalling {
		t.Errorf("the reasoning model lacks one capability, the other two: pick %s unmet %v", pick.ModelID, pick.Unmet)
	}
}

func TestAMetRequirementIsNotDegraded(t *testing.T) {
	objs := append(weakCatalog(), opServer("vllm-b", aiv1alpha1.ServerTypeVLLM, catEntryOf(candModel14, aiv1alpha1.SizeMedium, testToolCalling)))
	r, _ := catalogReconciler(t, objs...)
	pick, err := r.pickModel(context.Background(), pilotAgent(computeAgent, testToolCalling), phaseMulling)
	if err != nil || pick.ModelID != candModel14 || len(pick.Unmet) != 0 {
		t.Fatalf("pick %+v err %v", pick, err)
	}
	if len(pick.Candidates) != 1 {
		t.Errorf("only models meeting the rule are candidates while one does: %+v", pick.Candidates)
	}
}

func TestOnlyNoModelAtAllLeavesAnAgentUnschedulable(t *testing.T) {
	r, _ := catalogReconciler(t, pilotComputePolicy(aiv1alpha1.SchedulingRule{PreferFaster: 50}))
	if _, err := r.pickModel(context.Background(), pilotAgent(computeAgent, testToolCalling), phaseMulling); err == nil {
		t.Fatal("no model available at all is still unschedulable")
	}
}

func TestARequiredSizeDegradesLikeACapabilityAndIsNamed(t *testing.T) {
	policy := pilotComputePolicy(aiv1alpha1.SchedulingRule{PreferFaster: 50})
	large := &metav1.LabelSelector{MatchLabels: map[string]string{aiv1alpha1.LabelSize: aiv1alpha1.SizeLarge}}
	policy.Spec.Rules[0].Require, policy.Spec.Rules[1].Require = large, large
	small := opServer("ollama-s", aiv1alpha1.ServerTypeOllama, catEntryOf("tiny:1b", aiv1alpha1.SizeSmall))
	r, cli := catalogReconciler(t, policy, small, pilotAgent(computeAgent))

	got := reconcileAgentOnce(t, r, cli, types.NamespacedName{Name: computeAgent, Namespace: selNS})
	cond := agentCondition(got)
	if got.Status.Phase != agentPhaseRunning {
		t.Fatalf("a smaller model than asked for does not leave the agent unschedulable: %q %q", got.Status.Phase, got.Status.Message)
	}
	if cond == nil || !strings.Contains(cond.Message, "a model of at least large") {
		t.Errorf("the condition names the size asked for: %+v", cond)
	}
	if got.Status.Degraded == nil || got.Status.Degraded.Capabilities[0] != unmetLargeSize {
		t.Errorf("status.degraded = %+v", got.Status.Degraded)
	}
}

func TestAContextWindowRequirementStaysHard(t *testing.T) {
	objs := weakCatalog()
	policy := objs[2].(*aiv1alpha1.CrewSchedulingPolicy)
	policy.Spec.Rules[0].RequireExpressions = []corev1.NodeSelectorRequirement{
		{Key: aiv1alpha1.LabelContextTokens, Operator: corev1.NodeSelectorOpGt, Values: []string{"1000000"}}}
	r, _ := catalogReconciler(t, objs...)
	_, err := r.pickModel(context.Background(), pilotAgent(computeAgent, testToolCalling), phaseMulling)
	if err == nil || !strings.Contains(err.Error(), aiv1alpha1.LabelContextTokens) {
		t.Errorf("no model holds the agent's context, so the agent is unschedulable: %v", err)
	}
}

func agentCondition(a *aiv1alpha1.Agent) *metav1.Condition {
	return meta.FindStatusCondition(a.Status.Conditions, ConditionModelDegraded)
}

// reconcileAgentOnce reconciles the agent and returns it as stored.
func reconcileAgentOnce(t *testing.T, r *AgentReconciler, cli client.Client, key types.NamespacedName) *aiv1alpha1.Agent {
	t.Helper()
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	got := &aiv1alpha1.Agent{}
	if err := cli.Get(context.Background(), key, got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestADegradedAgentStaysRunningAndSaysSo(t *testing.T) {
	r, cli := catalogReconciler(t, append(weakCatalog(), pilotAgent(computeAgent, testToolCalling))...)
	got := reconcileAgentOnce(t, r, cli, types.NamespacedName{Name: computeAgent, Namespace: selNS})
	cond := agentCondition(got)
	if got.Status.Phase != agentPhaseRunning || !got.Status.Ready {
		t.Errorf("a degraded agent stays Running: phase %q ready %v", got.Status.Phase, got.Status.Ready)
	}
	if cond == nil || cond.Status != metav1.ConditionTrue || cond.Reason != reasonUnmetCapability ||
		!strings.Contains(cond.Message, testToolCalling) || !strings.Contains(cond.Message, selModel8) {
		t.Fatalf("condition = %+v", cond)
	}
	if got.Status.Degraded == nil || got.Status.Degraded.Capabilities[0] != testToolCalling {
		t.Errorf("status.degraded = %+v", got.Status.Degraded)
	}
}

func TestTheDegradedConditionClearsOnceAModelMeetsTheRequirement(t *testing.T) {
	r, cli := catalogReconciler(t, append(weakCatalog(), pilotAgent(computeAgent, testToolCalling))...)
	key := types.NamespacedName{Name: computeAgent, Namespace: selNS}
	if agentCondition(reconcileAgentOnce(t, r, cli, key)) == nil {
		t.Fatal("the agent starts degraded")
	}
	capable := opServer("vllm-b", aiv1alpha1.ServerTypeVLLM, catEntryOf(candModel14, aiv1alpha1.SizeMedium, testToolCalling))
	if err := cli.Create(context.Background(), capable); err != nil {
		t.Fatal(err)
	}
	got := reconcileAgentOnce(t, r, cli, key)
	if agentCondition(got) != nil || got.Status.Degraded != nil {
		t.Errorf("the condition clears: %+v %+v", agentCondition(got), got.Status.Degraded)
	}
}

func TestAPickDegradesAndPublishesItsOwnCandidatesWhenTheCapableModelsServerIsDown(t *testing.T) {
	capable := opServer("vllm-b", aiv1alpha1.ServerTypeVLLM, catEntryOf(candModel14, aiv1alpha1.SizeMedium, testToolCalling))
	capable.Status.Ready = false
	r, _ := catalogReconciler(t, append(weakCatalog(), capable)...)

	pick, err := r.pickModel(context.Background(), pilotAgent(computeAgent, testToolCalling), phaseMulling)
	if err != nil {
		t.Fatal(err)
	}
	if len(pick.Unmet) != 1 {
		t.Fatalf("no feasible model has tool-calling, so the pick degrades: %+v", pick)
	}
	var published = map[string]int{}
	for _, c := range pick.Candidates {
		published[c.Model] = len(c.Unmet)
	}
	if published[pick.ModelID] != 1 {
		t.Errorf("the published list says what the pick lacks: %+v", pick.Candidates)
	}
}

func TestDegradedOfJoinsWhatBothPhasesLack(t *testing.T) {
	if degradedOf(nil, nil) != nil || degradedOf(&modelPick{ModelID: "m"}, &modelPick{ModelID: "m"}) != nil {
		t.Error("picks that lack nothing are not degraded")
	}
	d := degradedOf(&modelPick{ModelID: "a", Unmet: []string{"tool-calling"}}, &modelPick{ModelID: "b", Unmet: []string{"reasoning", "tool-calling"}})
	if d == nil || strings.Join(d.missing, ",") != "reasoning,tool-calling" || strings.Join(d.models, ",") != "a,b" {
		t.Errorf("degraded = %+v", d)
	}
}

func TestRealmRecordsEachDegradedAgentSortedAndSkipsDeletedOnes(t *testing.T) {
	degraded := func(name string, caps ...string) aiv1alpha1.Agent {
		return aiv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: name},
			Status: aiv1alpha1.AgentStatus{Degraded: &aiv1alpha1.DegradedPlacement{Capabilities: caps, Models: []string{"m"}}}}
	}
	now := metav1.Now()
	gone := degraded("gone", testToolCalling)
	gone.DeletionTimestamp = &now
	got := realmDegraded([]aiv1alpha1.Agent{degraded("zed", testToolCalling), {ObjectMeta: metav1.ObjectMeta{Name: "fine"}},
		gone, degraded("alpha", candReasoning)})
	if len(got) != 2 || got[0].Agent != "alpha" || got[1].Agent != "zed" || got[1].Missing[0] != testToolCalling {
		t.Errorf("degraded placements = %+v", got)
	}
	if len(realmDegraded(nil)) != 0 {
		t.Error("no agents, no placements")
	}
}

func TestTheRealmSnapshotCarriesTheDegradedPlacementsOfTheCrew(t *testing.T) {
	suite := &aiv1alpha1.CrewFitnessSuite{ObjectMeta: metav1.ObjectMeta{Name: "s", Namespace: selNS},
		Spec: aiv1alpha1.CrewFitnessSuiteSpec{CrewRef: selCrew}}
	agent := aiv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: degradedAgent},
		Status: aiv1alpha1.AgentStatus{Degraded: &aiv1alpha1.DegradedPlacement{Capabilities: []string{testToolCalling}, Models: []string{selModel8}}}}
	snap := buildRealmSnapshot(realmInputs{suite: suite, agents: []aiv1alpha1.Agent{agent}, now: metav1.Now()})
	if len(snap.DegradedPlacements) != 1 || snap.DegradedPlacements[0].Agent != degradedAgent {
		t.Errorf("snapshot = %+v", snap.DegradedPlacements)
	}
}

const degradedAgent = "degraded-one"

const (
	unmetLargeSize = sizeRequirementPrefix + aiv1alpha1.SizeLarge
	computeAgent   = "compute"
)
