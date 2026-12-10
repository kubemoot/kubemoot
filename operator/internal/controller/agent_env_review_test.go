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
	"encoding/json"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	reviewTestPolicy    = "pilot-policy"
	reviewTestOtherCrew = "other-crew"
	reviewTestPanel     = "panel"
	reviewTestAll       = "all"
	reviewTestAnalyst   = "analyst"
	reviewTestCalculate = "calculate"
)

func reviewTestReconciler(t *testing.T, objs ...runtime.Object) *AgentReconciler {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("add scheme: %v", err)
	}
	return &AgentReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(objs...).Build()}
}

func reviewTestArchetype(name string, review *kubemootv1alpha1.ArchetypeReview) *kubemootv1alpha1.MootArchetype {
	return &kubemootv1alpha1.MootArchetype{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       kubemootv1alpha1.MootArchetypeSpec{Review: review},
	}
}

func reviewTestPolicyFor(archetype string) *kubemootv1alpha1.CrewSchedulingPolicy {
	return &kubemootv1alpha1.CrewSchedulingPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: reviewTestPolicy + "-" + testCrewName, Namespace: testCrewNamespace},
		Spec:       kubemootv1alpha1.CrewSchedulingPolicySpec{CrewRef: testCrewName, ArchetypeRef: archetype},
	}
}

func reviewTestCoordinator() *kubemootv1alpha1.Agent {
	return &kubemootv1alpha1.Agent{
		ObjectMeta: metav1.ObjectMeta{Name: testRoleCoordinator, Namespace: testCrewNamespace},
		Spec:       kubemootv1alpha1.AgentSpec{DiscussRole: testRoleCoordinator},
	}
}

func TestReviewEnvVars_NoBlockSetsNothing(t *testing.T) {
	if got := reviewEnvVars(nil); len(got) != 0 {
		t.Fatalf("no review block: want no variables, got %v", got)
	}
	if got := reviewEnvVars(&kubemootv1alpha1.ArchetypeReview{}); len(got) != 0 {
		t.Fatalf("empty review block: want no variables, got %v", got)
	}
}

func TestReviewEnvVars_BothFieldsBecomeVariables(t *testing.T) {
	got := reviewEnvVars(&kubemootv1alpha1.ArchetypeReview{
		Convene: kubemootv1alpha1.ReviewConveneDomain, Fallback: kubemootv1alpha1.ReviewFallbackPrimary})
	if len(got) != 2 || got[0].Name != envReviewConvene || got[0].Value != "domain" ||
		got[1].Name != envReviewFallback || got[1].Value != "primary" {
		t.Fatalf("unexpected variables: %v", got)
	}
}

func TestReviewEnvVars_GeneralistsBecomesAVariableOnlyWhenSet(t *testing.T) {
	got := reviewEnvVars(&kubemootv1alpha1.ArchetypeReview{Generalists: kubemootv1alpha1.ReviewGeneralistsSelected})
	if len(got) != 1 || got[0].Name != envReviewGeneralists || got[0].Value != "selected" {
		t.Fatalf("unexpected variables: %v", got)
	}
	for _, v := range reviewEnvVars(&kubemootv1alpha1.ArchetypeReview{Convene: kubemootv1alpha1.ReviewConveneDomain}) {
		if v.Name == envReviewGeneralists {
			t.Fatalf("generalists unset must set no variable, got %v", v)
		}
	}
}

func TestReviewEnvVars_OrderBecomesAVariableOnlyWhenSet(t *testing.T) {
	got := reviewEnvVars(&kubemootv1alpha1.ArchetypeReview{Order: kubemootv1alpha1.ReviewOrderGeneralistsFirst})
	if len(got) != 1 || got[0].Name != envReviewOrder || got[0].Value != "generalistsFirst" {
		t.Fatalf("unexpected variables: %v", got)
	}
	for _, v := range reviewEnvVars(&kubemootv1alpha1.ArchetypeReview{Convene: kubemootv1alpha1.ReviewConveneDomain}) {
		if v.Name == envReviewOrder {
			t.Fatalf("order unset must set no variable, got %v", v)
		}
	}
}

func TestReviewEnvVars_WhenBecomesAVariableOnlyWhenSet(t *testing.T) {
	for _, when := range []kubemootv1alpha1.ReviewWhen{
		kubemootv1alpha1.ReviewWhenAlways, kubemootv1alpha1.ReviewWhenDisagreement, kubemootv1alpha1.ReviewWhenNever,
	} {
		got := reviewEnvVars(&kubemootv1alpha1.ArchetypeReview{When: when})
		if len(got) != 1 || got[0].Name != envReviewWhen || got[0].Value != string(when) {
			t.Fatalf("when %q: unexpected variables: %v", when, got)
		}
	}
	for _, v := range reviewEnvVars(&kubemootv1alpha1.ArchetypeReview{Convene: kubemootv1alpha1.ReviewConveneDomain}) {
		if v.Name == envReviewWhen {
			t.Fatalf("when unset must set no variable, got %v", v)
		}
	}
}

func TestCrewArchetypeName_FirstPolicyThatNamesOneWinsOtherwiseTheDefault(t *testing.T) {
	named := reviewTestPolicyFor(reviewTestPanel)
	unset := reviewTestPolicyFor("")
	if got := crewArchetypeName([]*kubemootv1alpha1.CrewSchedulingPolicy{unset, named}); got != reviewTestPanel {
		t.Errorf("policies in name order, the first that names one wins: want %q, got %q", reviewTestPanel, got)
	}
	if got := crewArchetypeName([]*kubemootv1alpha1.CrewSchedulingPolicy{unset}); got != defaultArchetypeName {
		t.Errorf("policy with no archetypeRef: want %q, got %q", defaultArchetypeName, got)
	}
	if got := crewArchetypeName(nil); got != defaultArchetypeName {
		t.Errorf("no policies: want %q, got %q", defaultArchetypeName, got)
	}
}

func reviewTestCoordinatorOf(crew string) *kubemootv1alpha1.Agent {
	a := reviewTestCoordinator()
	a.Labels = map[string]string{labelCrew: crew}
	return a
}

func TestCoordinatorReviewEnvVars_FollowsTheCrewsArchetype(t *testing.T) {
	r := reviewTestReconciler(t,
		reviewTestArchetype(defaultArchetypeName, &kubemootv1alpha1.ArchetypeReview{Convene: kubemootv1alpha1.ReviewConveneDomain}),
		reviewTestArchetype(reviewTestPanel, &kubemootv1alpha1.ArchetypeReview{Convene: kubemootv1alpha1.ReviewConveneAll}),
		reviewTestPolicyFor(reviewTestPanel),
	)
	got := r.coordinatorReviewEnvVars(context.Background(), reviewTestCoordinatorOf(testCrewName))
	if len(got) != 1 || got[0].Name != envReviewConvene || got[0].Value != reviewTestAll {
		t.Fatalf("crew on the panel archetype: want convene=all, got %v", got)
	}
	got = r.coordinatorReviewEnvVars(context.Background(), reviewTestCoordinatorOf(reviewTestOtherCrew))
	if len(got) != 1 || got[0].Value != "domain" {
		t.Fatalf("crew without a policy uses the default archetype: want convene=domain, got %v", got)
	}
}

func TestCoordinatorReviewEnvVars_MissingArchetypeSetsNothing(t *testing.T) {
	r := reviewTestReconciler(t)
	if got := r.coordinatorReviewEnvVars(context.Background(), reviewTestCoordinatorOf(testCrewName)); len(got) != 0 {
		t.Fatalf("no archetype installed: want no variables, got %v", got)
	}
}

func TestResumeDomains_ReachTheResumeTheHashAndTheEmbeddedText(t *testing.T) {
	plain := []AgentResume{{Name: testAlpha, Role: reviewTestAnalyst}}
	withDomains := []AgentResume{{Name: testAlpha, Role: reviewTestAnalyst, Domains: []string{"proxmox", "vm"}}}
	if HashResumes(plain) == HashResumes(withDomains) {
		t.Error("declaring domains must change the resume hash so the resume is embedded again")
	}
	if !strings.Contains(BuildResumeText(withDomains[0]), "Domains: proxmox, vm") {
		t.Errorf("resume text lacks the domains: %q", BuildResumeText(withDomains[0]))
	}
	if strings.Contains(BuildResumeText(plain[0]), "Domains") {
		t.Error("an agent without domains adds no Domains line")
	}
}

func TestAgentRequests_EveryAgentIsEnqueued(t *testing.T) {
	tooler := kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: "k8s-nodes", Namespace: testCrewNamespace}}
	coordinator := *reviewTestCoordinator()
	reqs := agentRequests([]kubemootv1alpha1.Agent{tooler, coordinator})
	if len(reqs) != 2 || reqs[0].Name != "k8s-nodes" || reqs[1].Name != testRoleCoordinator {
		t.Fatalf("want a request for the tooler and the coordinator, got %v", reqs)
	}
	if got := agentRequests(nil); len(got) != 0 {
		t.Fatalf("no agents: want no requests, got %v", got)
	}
}

func TestHashResumes_NoDomainsAddNothingToTheHash(t *testing.T) {
	resumes := []AgentResume{
		{Name: testAlpha, Description: testAlphaDescription, Role: testRoleTooler, Keywords: []string{testKeywordK8s}},
		{Name: testBeta, Description: testBetaDescription, Role: reviewTestAnalyst},
	}
	const golden = "1e7b2a391bf124a7f07b12eb0de41585c1d0bcea340a2894c2edcd32e3dc6b8c" // the hash of these resumes with no domains declared; domains add to it only when declared
	if got := HashResumes(resumes); got != golden {
		t.Fatalf("declaring no domains must add nothing to the resume hash: want %s, got %s", golden, got)
	}
}

func TestResumeWork_ReachesTheResumeAndTheHashOnlyWhenDeclared(t *testing.T) {
	plain := []AgentResume{{Name: testAlpha, Role: reviewTestAnalyst}}
	calculating := []AgentResume{{Name: testAlpha, Role: reviewTestAnalyst, Work: reviewTestCalculate}}
	if HashResumes(plain) == HashResumes(calculating) {
		t.Error("declaring work must change the resume hash so the resume reaches the coordinator")
	}
	body, err := json.Marshal(calculating[0])
	if err != nil || !strings.Contains(string(body), `"work":"`+reviewTestCalculate+`"`) {
		t.Errorf("the resume JSON lacks the work: %s (%v)", body, err)
	}
	body, _ = json.Marshal(plain[0])
	if strings.Contains(string(body), "work") {
		t.Errorf("an agent that declares no work adds no work field: %s", body)
	}
}
