/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

func mcpServerWith(annotations map[string]string) *kubemootv1alpha1.MCPServer {
	return &kubemootv1alpha1.MCPServer{ObjectMeta: metav1.ObjectMeta{Name: "ws", Namespace: busTeam, Annotations: annotations}}
}

func TestAnMCPServerNamesItsProfileAndCrew(t *testing.T) {
	for name, tc := range map[string]struct {
		a       map[string]string
		profile string
		ok      bool
	}{
		"true means workspace-read": {map[string]string{AnnotationNATSConnection: valueTrue, AnnotationNATSCrew: busAlpha}, mesh.ComponentWorkspace, true},
		"a named profile":           {map[string]string{AnnotationNATSConnection: mesh.ComponentScheduling, AnnotationNATSCrew: busAlpha}, mesh.ComponentScheduling, true},
		busNoCrew:                   {map[string]string{AnnotationNATSConnection: valueTrue}, mesh.ComponentWorkspace, false},
		"an unknown profile":        {map[string]string{AnnotationNATSConnection: "everything", AnnotationNATSCrew: busAlpha}, "everything", false},
		"a profile no MCP server may take": {map[string]string{AnnotationNATSConnection: mesh.ComponentFitness, AnnotationNATSCrew: busAlpha},
			mesh.ComponentFitness, false},
		busNone: {nil, "", false},
	} {
		p, crew, ok := natsAccessOf(mcpServerWith(tc.a))
		if ok != tc.ok || (ok && (p != tc.profile || crew != busAlpha)) {
			t.Errorf("%s: %q %q %v", name, p, crew, ok)
		}
	}
}

func TestTheCredentialGoesOnlyIntoTheContainersNamed(t *testing.T) {
	spec := &corev1.PodSpec{Containers: []corev1.Container{{Name: "server"}}, InitContainers: []corev1.Container{{Name: mesh.ComponentMaterializer}}}
	m := mcpServerWith(map[string]string{AnnotationNATSContainers: mesh.ComponentMaterializer})
	if got := natsContainersOf(m, spec); len(got) != 1 || got[0] != mesh.ComponentMaterializer {
		t.Errorf("named: %v", got)
	}
	if got := natsContainersOf(mcpServerWith(nil), spec); len(got) != 1 || got[0] != "server" {
		t.Errorf("by default only the main container: %v", got)
	}
}

func TestAnMCPServerWithAProfileMountsItsOwnUsersCredential(t *testing.T) {
	r := &MCPServerReconciler{ConfigCache: NewConfigCache()}
	s := mcpServerWith(map[string]string{AnnotationNATSConnection: "scheduled", AnnotationNATSCrew: busAlpha})
	s.Spec.Image, s.Spec.Transport, s.Spec.Port = busImage, "http", 8080
	d := r.buildDeployment(s)
	found := false
	for _, v := range d.Spec.Template.Spec.Volumes {
		if v.Secret != nil && v.Secret.SecretName == "nats.m.ws" {
			found = true
		}
	}
	if !found {
		t.Errorf("volumes %+v", d.Spec.Template.Spec.Volumes)
	}
	plain := r.buildDeployment(mcpServerWith(nil))
	for _, v := range plain.Spec.Template.Spec.Volumes {
		if v.Secret != nil && v.Secret.SecretName == "nats.m.ws" {
			t.Error("a server with no annotation holds no NATS credential")
		}
	}
}

func TestTheMootReportsTheBusAccount(t *testing.T) {
	states := NewBusStates()
	r := &MootReconciler{Bus: states}
	moot := &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: kubemootv1alpha1.MootName, Namespace: busTeam}}
	setMootConditions(moot, false, false)
	r.reportBus(moot)
	if c := meta.FindStatusCondition(moot.Status.Conditions, kubemootv1alpha1.MootConditionBus); c.Reason != kubemootv1alpha1.MootReasonNotYetWired {
		t.Errorf("before the account is seen the condition stays %+v", c)
	}
	states.Set(busTeam, BusState{Ready: true, Reason: BusReasonIsolated, Account: "AABC", Cap: 4 << 30, Reserved: 1 << 30, Message: "ok"})
	r.reportBus(moot)
	c := meta.FindStatusCondition(moot.Status.Conditions, kubemootv1alpha1.MootConditionBus)
	if c.Status != metav1.ConditionTrue || c.Reason != BusReasonIsolated || moot.Status.Bus == nil || moot.Status.Bus.Account != "AABC" ||
		moot.Status.Bus.StorageCap.Value() != 4<<30 {
		t.Errorf("%+v %+v", c, moot.Status.Bus)
	}
	states.Set(busTeam, BusState{Reason: BusReasonFailed, Message: "insufficient storage"})
	r.reportBus(moot)
	if c = meta.FindStatusCondition(moot.Status.Conditions, kubemootv1alpha1.MootConditionBus); c.Status != metav1.ConditionFalse || moot.Status.Bus != nil {
		t.Errorf("a failing account is False and shows no account: %+v %+v", c, moot.Status.Bus)
	}
}

func TestAStateChangeWakesTheMootOnce(t *testing.T) {
	s := NewBusStates()
	s.Set(busTeam, BusState{Reason: BusReasonPending})
	s.Set(busTeam, BusState{Reason: BusReasonPending}) // no change
	s.Set(busTeam, BusState{Ready: true, Reason: BusReasonIsolated})
	if n := len(s.Changed); n != 2 {
		t.Errorf("events %d, want 2 (first sight and the change)", n)
	}
	ev := <-s.Changed
	if ev.Object.GetNamespace() != busTeam || ev.Object.GetName() != kubemootv1alpha1.MootName {
		t.Errorf("event for %s/%s", ev.Object.GetNamespace(), ev.Object.GetName())
	}
	s.Forget(busTeam)
	if _, ok := s.Get(busTeam); ok {
		t.Error("forgotten")
	}
	var nilStates *BusStates
	if _, ok := nilStates.Get(busTeam); ok {
		t.Error("a nil store holds nothing")
	}
}

func TestComponentUsersNameTheirOwnCrewAndOwnInbox(t *testing.T) {
	id := mesh.Identity{Namespace: busTeam, Crew: busAlpha, Agent: busScout}
	u := AgentComponentUser(id, mesh.ComponentSidecar, nil)
	if u.Name != "nats.a.alpha.scout.sidecar" || u.Account != busTeam || u.Spec.Name != "team/alpha/scout/sidecar" {
		t.Errorf("%+v", u)
	}
	g := CrewComponentUser(busTeam, busAlpha, mesh.ComponentFitness, nil)
	if g.Name != "nats.c.alpha.fitness" || len(g.Spec.Permissions.Publish) == 0 {
		t.Errorf("%+v", g)
	}
	c := ClusterComponentUser(busOpNS, mesh.ClusterPlacement)
	if c.Account != "KUBEMOOT" || c.Namespace != busOpNS || c.Name != "nats.k.placement" {
		t.Errorf("%+v", c)
	}
}
