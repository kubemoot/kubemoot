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

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const liveNS = "live-team"

func liveAgent(name string, template bool) *kubemootv1alpha1.Agent {
	a := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: liveNS,
		Labels: map[string]string{labelCrew: "pilot"}}}
	a.Spec.Template = template
	a.Spec.Deployment = &kubemootv1alpha1.DeploymentConfig{ServiceAccountName: name + "-account"}
	return a
}

func liveClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	return fake.NewClientBuilder().WithScheme(scopeTestScheme(t)).WithObjects(objs...).Build()
}

func TestLiveAgentsLeavesOutTemplatesAndKeepsTheRest(t *testing.T) {
	c := liveClient(t, liveAgent("runs", false), liveAgent("dormant", true))
	got, err := liveAgents(context.Background(), c, client.InNamespace(liveNS))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "runs" {
		t.Fatalf("liveAgents = %v, want only the agent that runs", got)
	}
	if none := kubemootv1alpha1.LiveAgents(nil); len(none) != 0 {
		t.Errorf("nothing in, nothing out: %v", none)
	}
}

func TestCrewAccountsLeaveOutATemplatesAccount(t *testing.T) {
	c := liveClient(t, liveAgent("runs", false), liveAgent("dormant", true))
	r := &CrewFitnessReconciler{Client: c}
	subjects, err := r.crewAccounts(context.Background(), liveNS)
	if err != nil {
		t.Fatal(err)
	}
	if len(subjects) != 1 || subjects[0].Name != "runs-account" {
		t.Fatalf("subjects = %v, want only the running agent's account", subjects)
	}
}

func TestStoreCallersIgnoreATemplatesExplicitAccount(t *testing.T) {
	moot := mootIn(liveNS)
	crew := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: "pilot", Namespace: liveNS}}
	c := liveClient(t, crew, liveAgent("runs", false), liveAgent("dormant", true))
	callers, _, err := (&MootReconciler{Client: c}).storeCallers(context.Background(), moot)
	if err != nil {
		t.Fatal(err)
	}
	for _, caller := range callers {
		if caller.ServiceAccount == "dormant-account" {
			t.Fatalf("the Moot store admits a template's account: %+v", caller)
		}
	}
}

func TestDiscoverAgentsDoesNotPickATemplateAsTheCoordinator(t *testing.T) {
	tmpl := liveAgent("dormant-coordinator", true)
	tmpl.Spec.DiscussRole = roleCoordinator
	runs := liveAgent("runs", false)
	c := liveClient(t, tmpl, runs)
	crew := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: "pilot", Namespace: liveNS}}
	agents, coordinator, err := (&CrewReconciler{Client: c}).discoverAgents(context.Background(), crew)
	if err != nil {
		t.Fatal(err)
	}
	if coordinator != "" || len(agents.Items) != 1 || agents.Items[0].Name != "runs" {
		t.Fatalf("coordinator %q agents %d: a template is neither", coordinator, len(agents.Items))
	}
}

func TestATemplateOnboardingAgentGivesNoOnboardingHint(t *testing.T) {
	onboarding := liveAgent("onboard", true)
	onboarding.Annotations = map[string]string{annoOnboardingMode: valueTrue}
	c := liveClient(t, onboarding)
	r := &AgentReconciler{Client: c, Scheme: scopeTestScheme(t)}
	if got := hintFor(t, r, liveNS); len(got) != 0 {
		t.Fatalf("a dormant template switched the coordinator's onboarding on: %v", got)
	}
}
