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
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/busacct"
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
		p, crew, ok := natsAccessOf(mcpServerWith(tc.a), nil)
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
	s.Spec.Image, s.Spec.Transport, s.Spec.Port = busImage, portNameHTTP, 8080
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
	moot := mootIn(busTeam)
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
	if ev.Object.GetName() != busTeam {
		t.Errorf("event for %s", ev.Object.GetName())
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

// busWorkspaceServer is the MCPServer a crew chart declares for the workspace: the workspace-access image
// and egress.bus, with no NATS annotation and no crew env.
func busWorkspaceServer() *kubemootv1alpha1.MCPServer {
	s := mcpServerWith(nil)
	s.Spec.KubemootImage = kubemootv1alpha1.KubemootImageWorkspaceAccess
	s.Spec.Egress = &kubemootv1alpha1.EgressRules{Bus: true}
	return s
}

func TestAWorkspaceServerWithBusEgressTakesItsProfileAndTheNamespacesCrew(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(*kubemootv1alpha1.MCPServer)
		crews  []string
		crew   string
		ok     bool
	}{
		"the only crew of the namespace": {nil, []string{busPilotCrew}, busPilotCrew, true},
		"the crew label wins":            {func(s *kubemootv1alpha1.MCPServer) { s.Labels = map[string]string{labelCrew: busAlpha} }, []string{"a", "b"}, busAlpha, true},
		"several crews and no label":     {nil, []string{"a", "b"}, "", false},
		"no crew yet":                    {nil, nil, "", false},
		"no bus egress asks for nothing": {func(s *kubemootv1alpha1.MCPServer) { s.Spec.Egress.Bus = false }, []string{"a"}, "", false},
		"another image asks for nothing": {func(s *kubemootv1alpha1.MCPServer) { s.Spec.KubemootImage = "" }, []string{"a"}, "", false},
		"a declared crew is kept":        {func(s *kubemootv1alpha1.MCPServer) { s.Annotations = map[string]string{AnnotationNATSCrew: "x"} }, []string{"a"}, "x", true},
	} {
		s := busWorkspaceServer()
		if tc.mutate != nil {
			tc.mutate(s)
		}
		p, crew, ok := natsAccessOf(s, tc.crews)
		if ok != tc.ok || (ok && (p != mesh.ComponentWorkspace || crew != tc.crew)) {
			t.Errorf("%s: %q %q %v", name, p, crew, ok)
		}
	}
}

// The workspace server crash-looped with "crew unknown: set KUBEMOOT_CREW or NATS_INBOX_PREFIX" because
// the crew chart declares egress.bus only: the pod got neither variable. The Deployment must carry the
// reply prefix, which names the crew.
func TestTheWorkspaceServerPodGetsTheCrewThroughItsReplyPrefix(t *testing.T) {
	crew := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: busPilotCrew, Namespace: busTeam}}
	r := &MCPServerReconciler{ConfigCache: NewConfigCache(),
		Client: fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(crew).Build()}
	s := busWorkspaceServer()
	s.Spec.Image, s.Spec.Transport, s.Spec.Port = busImage, "http", 8080
	resolved, err := r.withNATSAccess(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	for _, e := range r.buildDeployment(resolved).Spec.Template.Spec.Containers[0].Env {
		if e.Name == "NATS_INBOX_PREFIX" {
			got = e.Value
		}
	}
	if got != "_INBOX.pilot-crew._workspace-read" {
		t.Errorf("NATS_INBOX_PREFIX = %q", got)
	}
	if len(s.Annotations) != 0 {
		t.Error("the server the user owns must not be changed")
	}
}

func TestTheServiceCrewListSkipsACrewBeingDeleted(t *testing.T) {
	now := metav1.Now()
	crews := []kubemootv1alpha1.Crew{
		{ObjectMeta: metav1.ObjectMeta{Name: "a"}},
		{ObjectMeta: metav1.ObjectMeta{Name: "b", DeletionTimestamp: &now}},
	}
	if got := liveCrewNames(crews); len(got) != 1 || got[0] != "a" {
		t.Fatalf("live crews = %v", got)
	}
	s := busWorkspaceServer()
	if _, crew, ok := natsAccessOf(s, liveCrewNames(crews)); !ok || crew != "a" {
		t.Errorf("the surviving crew is the server's crew: %q %v", crew, ok)
	}
}

func TestAProfileWithNoCrewTakesTheNamespacesOnlyCrew(t *testing.T) {
	s := busWorkspaceServer()
	s.Annotations = map[string]string{AnnotationNATSConnection: mesh.ComponentWorkspace}
	if _, crew, ok := natsAccessOf(s, []string{"only"}); !ok || crew != "only" {
		t.Errorf("%q %v", crew, ok)
	}
}

// Work the bus has yet to do is the account Pending; a cause waiting does not cure is AccountFailed.
func TestBusFailureReadsStateAsPendingAndRealFailureAsFailed(t *testing.T) {
	missing := fmt.Errorf("team: %w", busacct.ErrNoAccount)
	noStream := fmt.Errorf("consumer a: %w", jetstream.ErrStreamNotFound)
	noJetStream := explainNoJetStream(nats.ErrNoResponders)
	broken := errors.New("the trust Secret is unusable")
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"the account's key is not made yet": {missing, BusReasonPending},
		"a stream is not created yet":       {noStream, BusReasonPending},
		"several waits":                     {errors.Join(missing, noStream), BusReasonPending},
		"a wait beside a real failure":      {errors.Join(noStream, broken), BusReasonFailed},
		"an account whose cap does not fit": {noJetStream, BusReasonFailed},
		"a failure nothing will cure":       {broken, BusReasonFailed},
	} {
		t.Run(name, func(t *testing.T) {
			reason, message := busFailure(tc.err)
			if reason != tc.want {
				t.Errorf("reason = %q, want %q (%s)", reason, tc.want, message)
			}
			if !strings.Contains(message, tc.err.Error()) {
				t.Errorf("message %q drops the cause %q", message, tc.err)
			}
		})
	}
}

// A full channel never drops an announcement: the moot controller learns every change.
func TestAStateChangeIsNeverDroppedWhenTheChannelIsFull(t *testing.T) {
	s := NewBusStates()
	total := cap(s.Changed) + 5
	for i := 0; i < total; i++ {
		s.Set(fmt.Sprintf("ns-%d", i), BusState{Reason: BusReasonPending})
	}
	seen := map[string]bool{}
	timeout := time.After(5 * time.Second)
	for len(seen) < total {
		select {
		case ev := <-s.Changed:
			seen[ev.Object.GetName()] = true
		case <-timeout:
			t.Fatalf("only %d of %d announcements arrived", len(seen), total)
		}
	}
}

// A join wrapped by fmt.Errorf is read through: a real failure inside it is not Pending.
func TestAWrappedJoinWithARealFailureIsNotPending(t *testing.T) {
	wait := fmt.Errorf("consumer a: %w", jetstream.ErrStreamNotFound)
	real := errors.New("the trust Secret is unusable")
	if reason, _ := busFailure(fmt.Errorf("assets: %w", errors.Join(wait, real))); reason != BusReasonFailed {
		t.Errorf("a real failure inside a wrapped join read as %s", reason)
	}
	if reason, _ := busFailure(fmt.Errorf("assets: %w", errors.Join(wait, wait))); reason != BusReasonPending {
		t.Errorf("waits inside a wrapped join read as %s", reason)
	}
}
