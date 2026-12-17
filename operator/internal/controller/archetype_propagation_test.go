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
	"errors"
	"sort"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	nsPanelCrew = "ns-panel"
	nsOtherCrew = "ns-other"
	nsLoneCrew  = "ns-lone"
)

func namesOfRequests(reqs []reconcile.Request) []string {
	names := make([]string, 0, len(reqs))
	for _, r := range reqs {
		names = append(names, r.Name)
	}
	sort.Strings(names)
	return names
}

func propagationAgent(name, ns, crew string) *kubemootv1alpha1.Agent {
	return &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: map[string]string{labelCrew: crew}}}
}

func propagationCrew(ns, name, archetype string) *kubemootv1alpha1.Crew {
	c := crewNaming(archetype)
	c.Name, c.Namespace = name, ns
	return c
}

func propagationMoot(name, ns, archetype string) *kubemootv1alpha1.Moot {
	m := mootNaming(archetype)
	m.Name = name
	m.Status.Namespace = ns
	return m
}

// propagationCluster is three namespaces: a crew on panel (by default), a crew on choir, and a crew whose Moot
// names the MootArchetype "town".
func propagationCluster(t *testing.T) client.Client {
	t.Helper()
	t.Setenv("OPERATOR_NAMESPACE", testOpNS)
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		propagationMoot("m-panel", nsPanelCrew, ""), propagationMoot("m-other", nsOtherCrew, ""), propagationMoot("m-lone", nsLoneCrew, "town"),
		propagationCrew(nsPanelCrew, "c1", ""), propagationCrew(nsOtherCrew, "c2", archChoir), propagationCrew(nsLoneCrew, "c3", archPanel),
		propagationAgent("a-panel", nsPanelCrew, "c1"), propagationAgent("a-other", nsOtherCrew, "c2"), propagationAgent("a-lone", nsLoneCrew, "c3"),
	).Build()
}

func archetypeFileOf(layer, archetype, role, name string) *kubemootv1alpha1.PromptModule {
	pm := archetypeModule(name, layer, archetype, role, name+".md", "x")
	return pm
}

// A crew-archetype file, a role file included, re-renders the agents of the crews that run on its archetype and
// no others. An edit, an added file and a deleted file map the same way: the handler maps the object it is given.
func TestACrewArchetypeFileReachesTheAgentsOfTheCrewsThatRunOnIt(t *testing.T) {
	cli := propagationCluster(t)
	for _, c := range []struct{ name, role string }{{"edited", ""}, {"added", "conductor"}, {"deleted", "conductor"}} {
		got := namesOfRequests(mapPromptModuleToAgentRequests(context.Background(), cli, archetypeFileOf(layerCrewArchetype, archPanel, c.role, c.name)))
		if strings.Join(got, ",") != "a-lone,a-panel" {
			t.Errorf("%s file: agents = %v, want the two on panel (a-panel by default, a-lone by name)", c.name, got)
		}
	}
	if got := namesOfRequests(mapPromptModuleToAgentRequests(context.Background(), cli, archetypeFileOf(layerCrewArchetype, archChoir, "", "x"))); strings.Join(got, ",") != "a-other" {
		t.Errorf("a file of choir reaches %v, want a-other", got)
	}
	if got := mapPromptModuleToAgentRequests(context.Background(), cli, archetypeFileOf(layerCrewArchetype, "nobody-uses-it", "", "x")); len(got) != 0 {
		t.Errorf("a file of an archetype no crew runs on reaches %v", got)
	}
}

func TestAMootArchetypeFileReachesTheAgentsOfTheMootsThatRunOnIt(t *testing.T) {
	cli := propagationCluster(t)
	if got := namesOfRequests(mapPromptModuleToAgentRequests(context.Background(), cli, archetypeFileOf(layerMootArchetype, "town", "", "x"))); strings.Join(got, ",") != "a-lone" {
		t.Errorf("a file of town reaches %v, want a-lone", got)
	}
	if got := namesOfRequests(mapPromptModuleToAgentRequests(context.Background(), cli, archetypeFileOf(layerMootArchetype, fallbackMootArchetype, "", "x"))); strings.Join(got, ",") != "a-other,a-panel" {
		t.Errorf("a file of the default reaches %v, want the agents of the two Moots that name none", got)
	}
}

func TestAnArchetypeFileWithNoArchetypeLabelReachesEveryAgentLikeABaseFile(t *testing.T) {
	cli := propagationCluster(t)
	pm := archetypeFileOf(layerCrewArchetype, "", "", "x")
	delete(pm.Labels, labelArchetype)
	if got := namesOfRequests(mapPromptModuleToAgentRequests(context.Background(), cli, pm)); len(got) != 3 {
		t.Errorf("a file naming no archetype reaches %v, want all three agents", got)
	}
}

func TestArchetypeFilesOutsideTheOperatorNamespaceAreOrdinaryModules(t *testing.T) {
	cli := propagationCluster(t)
	pm := archetypeFileOf(layerCrewArchetype, archPanel, "", "x")
	pm.Namespace = nsPanelCrew
	if got := mapPromptModuleToAgentRequests(context.Background(), cli, pm); len(got) != 0 {
		t.Errorf("a stray archetype-labelled module in a crew namespace reaches %v", got)
	}
}

func TestCrewsAndMootsFollowTheArchetypeTheyRunOn(t *testing.T) {
	cli := propagationCluster(t)
	ctx := context.Background()
	crewsOn := func(name string) string {
		return strings.Join(namesOfRequests(crewsOnCrewArchetype(ctx, cli, &kubemootv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: name}})), ",")
	}
	if got := crewsOn(archPanel); got != "c1,c3" {
		t.Errorf("crews on panel = %q, want c1 (default) and c3 (named)", got)
	}
	if got := crewsOn(archChoir); got != "c2" {
		t.Errorf("crews on choir = %q", got)
	}
	mootsOn := func(name string) string {
		return strings.Join(namesOfRequests(mootsOnMootArchetype(ctx, cli, &kubemootv1alpha1.MootArchetype{ObjectMeta: metav1.ObjectMeta{Name: name}})), ",")
	}
	if got := mootsOn("town"); got != "m-lone" {
		t.Errorf("moots on town = %q", got)
	}
	if got := mootsOn(fallbackMootArchetype); got != "m-other,m-panel" {
		t.Errorf("moots on the default = %q", got)
	}
}

func TestPoliciesFollowTheirCrewTheMootAndTheArchetype(t *testing.T) {
	cli := propagationCluster(t)
	ctx := context.Background()
	mk := func(name, ns, crew string) client.Object {
		return &kubemootv1alpha1.CrewSchedulingPolicy{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}, Spec: kubemootv1alpha1.CrewSchedulingPolicySpec{CrewRef: crew}}
	}
	for _, o := range []client.Object{mk("p-named", nsPanelCrew, "c1"), mk("p-other", nsPanelCrew, "elsewhere"), mk("p-empty", nsPanelCrew, ""), mk("p-ns2", nsOtherCrew, "c2")} {
		if err := cli.Create(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	got := namesOfRequests(policiesOfCrew(ctx, cli, propagationCrew(nsPanelCrew, "c1", "")))
	if strings.Join(got, ",") != "p-empty,p-named" {
		t.Errorf("policies of crew c1 = %v, want the one naming it and the one naming none", got)
	}
	got = namesOfRequests(policiesOfMoot(ctx, cli, propagationMoot("m-panel", nsPanelCrew, "")))
	if strings.Join(got, ",") != "p-empty,p-named,p-other" {
		t.Errorf("policies of the Moot's namespace = %v", got)
	}
	got = namesOfRequests(policiesOnCrewArchetype(ctx, cli, &kubemootv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: archPanel}}))
	if len(got) != 4 {
		t.Errorf("a CrewArchetype change reaches %v, want every policy", got)
	}
}

// A failed read of the Moot is returned by the resolvers, never read as "no Moot".
func TestAFailedMootReadIsReturnedNotDropped(t *testing.T) {
	boom := errors.New("boom")
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if _, ok := list.(*kubemootv1alpha1.MootList); ok {
				return boom
			}
			return c.List(ctx, list, opts...)
		},
	}).Build()
	ctx := context.Background()
	if _, _, err := crewArchetypeFor(ctx, cli, "ns", nil); !errors.Is(err, boom) {
		t.Errorf("crewArchetypeFor error = %v", err)
	}
	if _, err := mootArchetypeFor(ctx, cli, "ns"); !errors.Is(err, boom) {
		t.Errorf("mootArchetypeFor error = %v", err)
	}
	r := &AgentReconciler{Client: cli}
	if _, err := r.mootOfNamespace(ctx, "ns"); !errors.Is(err, boom) {
		t.Errorf("mootOfNamespace error = %v", err)
	}
	if _, err := r.archetypeLayerModules(ctx, propagationAgent("a", "ns", "c")); !errors.Is(err, boom) {
		t.Errorf("archetypeLayerModules error = %v", err)
	}
}

func TestAFailedArchetypeReadIsReturnedButNotFoundIsNot(t *testing.T) {
	boom := errors.New("boom")
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if key.Name == "broken" {
				return boom
			}
			return c.Get(ctx, key, obj, opts...)
		},
	}).Build()
	ctx := context.Background()
	if found, err := getArchetype(ctx, cli, "absent", &kubemootv1alpha1.CrewArchetype{}); found || err != nil {
		t.Errorf("an absent archetype is (false, nil), got (%v, %v)", found, err)
	}
	if _, err := getArchetype(ctx, cli, "broken", &kubemootv1alpha1.CrewArchetype{}); !errors.Is(err, boom) {
		t.Errorf("a failed read is returned: %v", err)
	}
	if err := (&CrewReconciler{Client: cli}).reconcileArchetype(ctx, crewNaming("broken"), nil); !errors.Is(err, boom) {
		t.Errorf("the crew reconcile is told of the failed read: %v", err)
	}
	if err := (&MootReconciler{Client: cli}).reportArchetype(ctx, mootNaming("broken")); !errors.Is(err, boom) {
		t.Errorf("the Moot reconcile is told of the failed read: %v", err)
	}
}
