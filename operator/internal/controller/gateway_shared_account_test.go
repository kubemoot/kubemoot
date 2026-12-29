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
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/gateway"
)

const secondServer = "library-mcp"

func secondCallingServer(account, crew string) *kubemootv1alpha1.MCPServer {
	s := callingServerObject(serverOne + "/" + toolSum)
	s.Name = secondServer
	s.Spec.ServiceAccountName = account
	s.Labels = map[string]string{labelCrew: crew}
	return s
}

func TestTwoCallingServersThatNameOneAccountAreBothRefused(t *testing.T) {
	for name, c := range map[string]struct{ named, crew string }{
		"one name for both":                {"shared", authzCrew},
		"across two crews":                 {"shared", otherCrew},
		"the account another is made with": {callingServer + callerAccountSuffix, otherCrew},
	} {
		first := callingServerObject(echoCalled)
		first.Labels = map[string]string{labelCrew: authzCrew}
		if c.named != callingServer+callerAccountSuffix {
			first.Spec.ServiceAccountName = c.named
		}
		second := secondCallingServer(c.named, c.crew)
		r, _ := authzReconciler(t, authzAccountObject(c.named), authzAgent("a1", nil, nil),
			inCrew(authzAgent("a2", nil, nil), otherCrew), first, second)

		syncOnce(t, r, *authzServerObject(serverOne, toolEcho, toolSum))

		list := listedCallers(t, r)
		if _, listed := list.Callers[subjectOf(c.named)]; listed || len(list.Folders[subjectOf(c.named)]) != 0 {
			t.Errorf("%s: the account is listed with %v", name, list.Callers[subjectOf(c.named)])
		}
		mr := &MCPServerReconciler{Client: r.Client, Scheme: r.Scheme, ConfigCache: NewConfigCache()}
		for _, server := range []*kubemootv1alpha1.MCPServer{first, second} {
			got, err := mr.withAcceptedCalls(context.Background(), server.DeepCopy())
			if err != nil {
				t.Fatal(err)
			}
			assertRefused(t, got)
			if callsGateway(got) {
				t.Errorf("%s: %s still calls the gateway, so its pod is given the token", name, server.Name)
			}
		}
	}
}

func TestAnAccountAnotherServerTakesUpLeavesTheCallersList(t *testing.T) {
	first := callingServerObject(echoCalled)
	account := serverCallerAccount(first)
	r, _ := authzReconciler(t, authzAccountObject(account), first)
	fronted := *authzServerObject(serverOne, toolEcho, toolSum)
	syncOnce(t, r, fronted)
	if _, listed := listedCallers(t, r).Callers[subjectOf(account)]; !listed {
		t.Fatal("the server alone on its account is not listed")
	}
	if err := r.Create(context.Background(), secondCallingServer(account, authzCrew)); err != nil {
		t.Fatal(err)
	}

	syncOnce(t, r, fronted)

	if _, listed := listedCallers(t, r).Callers[subjectOf(account)]; listed {
		t.Error("the old pod's account is still listed")
	}
}

func TestAnAccountAnAgentTakesUpKeepsOnlyTheAgentsTools(t *testing.T) {
	server := callingServerObject(serverOne + "/" + toolSum)
	server.Spec.ServiceAccountName = authzAccount
	r, _ := authzReconciler(t, authzAccountObject(authzAccount), server)
	fronted := *authzServerObject(serverOne, toolEcho, toolSum)
	syncOnce(t, r, fronted)
	if err := r.Create(context.Background(), authzAgent("a1", []string{toolEcho}, nil)); err != nil {
		t.Fatal(err)
	}

	syncOnce(t, r, fronted)

	got := listedCallers(t, r).Callers[callerSubject]
	if !slices.Equal(got, []gateway.CallerTool{{Server: serverOne, Tool: toolEcho}}) {
		t.Errorf("tools of the account = %v", got)
	}
}

func TestAReconcilePersistsTheRefusalOnTheServer(t *testing.T) {
	ctx := context.Background()
	first := callingServerObject(echoCalled)
	first.Spec.Image = "example.test/search:1"
	first.Spec.ServiceAccountName = "shared"
	second := secondCallingServer("shared", authzCrew)
	scheme := gatewayScheme(t)
	cli := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&kubemootv1alpha1.MCPServer{}).
		WithObjects(first, second).Build()
	mr := &MCPServerReconciler{Client: cli, Scheme: scheme, ConfigCache: NewConfigCache()}
	key := client.ObjectKeyFromObject(first)

	for range 2 {
		if _, err := mr.Reconcile(ctx, reconcile.Request{NamespacedName: key}); err != nil {
			t.Fatal(err)
		}
	}

	stored := &kubemootv1alpha1.MCPServer{}
	if err := cli.Get(ctx, key, stored); err != nil {
		t.Fatal(err)
	}
	condition := meta.FindStatusCondition(stored.Status.Conditions, ConditionGatewayCaller)
	if condition == nil || condition.Reason != reasonAccountSharedByServers {
		t.Errorf("conditions = %+v", stored.Status.Conditions)
	}
	if len(stored.Spec.CallsTools) == 0 {
		t.Error("the spec the user wrote was changed")
	}
}

func TestACallingServersCrewAnnotationReachesTheReconcile(t *testing.T) {
	before := callingServerObject(echoCalled)
	after := before.DeepCopy()
	after.Annotations = map[string]string{AnnotationNATSCrew: otherCrew}
	plain := authzServerObject(serverOne)
	annotated := plain.DeepCopy()
	annotated.Annotations = after.Annotations
	p := callingServerChanged()

	if !p.Update(event.UpdateEvent{ObjectOld: before, ObjectNew: after}) {
		t.Error("a change of the crew annotation is dropped")
	}
	if p.Update(event.UpdateEvent{ObjectOld: before, ObjectNew: before.DeepCopy()}) {
		t.Error("an update that changes nothing passes")
	}
	if p.Update(event.UpdateEvent{ObjectOld: plain, ObjectNew: annotated}) {
		t.Error("a server that calls no tool passes")
	}
	if !p.Create(event.CreateEvent{Object: before}) || !p.Delete(event.DeleteEvent{Object: before}) {
		t.Error("a calling server that comes or goes is dropped")
	}
}
