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
	"strings"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/netpol"
)

const (
	otherCrew  = "other"
	echoCalled = serverOne + "/" + toolEcho
)

func subjectOf(account string) string { return "system:serviceaccount:" + authzNS + ":" + account }

func crewNamed(name string) *kubemootv1alpha1.Crew {
	return &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: authzNS}}
}

func inCrew(a *kubemootv1alpha1.Agent, crew string) *kubemootv1alpha1.Agent {
	a.Labels[labelCrew] = crew
	return a
}

func TestACallingServerNamesOnlyItsOwnCrewsFolder(t *testing.T) {
	for name, c := range map[string]struct {
		label, annotation string
		want              []string
	}{
		"by its crew label":                   {label: otherCrew, want: []string{crewFolder(authzNS, otherCrew)}},
		"by its NATS crew annotation":         {annotation: authzCrew, want: []string{crewFolder(authzNS, authzCrew)}},
		"the annotation before the label":     {label: authzCrew, annotation: otherCrew, want: []string{crewFolder(authzNS, otherCrew)}},
		"a crew with no agent":                {label: "empty"},
		"no crew where the namespace has two": {},
	} {
		server := callingServerObject(echoCalled)
		if c.label != "" {
			server.Labels = map[string]string{labelCrew: c.label}
		}
		if c.annotation != "" {
			server.Annotations = map[string]string{AnnotationNATSCrew: c.annotation}
		}
		account := serverCallerAccount(server)
		r, _ := authzReconciler(t, authzAccountObject(authzAccount), authzAccountObject(account),
			crewNamed(authzCrew), crewNamed(otherCrew), crewNamed("empty"),
			authzAgent("a1", nil, nil), inCrew(authzAgent("a2", nil, nil), otherCrew), server)

		syncOnce(t, r, *authzServerObject(serverOne, toolEcho))

		if got := listedCallers(t, r).Folders[subjectOf(account)]; !slices.Equal(got, c.want) {
			t.Errorf("%s: folders = %v, want %v", name, got, c.want)
		}
	}
}

func TestACallingServerWithNoCrewNamedTakesTheNamespacesOnlyCrew(t *testing.T) {
	server := callingServerObject(echoCalled)
	account := serverCallerAccount(server)
	r, _ := authzReconciler(t, authzAccountObject(account), crewNamed(authzCrew), authzAgent("a1", nil, nil), server)

	syncOnce(t, r, *authzServerObject(serverOne, toolEcho))

	want := []string{crewFolder(authzNS, authzCrew)}
	if got := listedCallers(t, r).Folders[subjectOf(account)]; !slices.Equal(got, want) {
		t.Errorf("folders = %v, want %v", got, want)
	}
}

func TestAServerThatNamesAnAgentsAccountAddsNothingToIt(t *testing.T) {
	server := callingServerObject(serverOne + "/" + toolSum)
	server.Spec.ServiceAccountName = authzAccount
	r, _ := authzReconciler(t, authzAccountObject(authzAccount), authzAgent("a1", []string{toolEcho}, nil), server)

	syncOnce(t, r, *authzServerObject(serverOne, toolEcho, toolSum))

	list := listedCallers(t, r)
	for _, tool := range list.Callers[callerSubject] {
		if tool.Tool == toolSum {
			t.Errorf("the agents' account took the server's tool: %v", list.Callers[callerSubject])
		}
	}
	if _, narrowed := list.MetaTools[callerSubject]; narrowed {
		t.Error("the agents' account lost gateway tools")
	}
}

func TestACallingServerListsOnlyTheGatewayToolsItNames(t *testing.T) {
	server := callingServerObject(echoCalled, metaToolLoad)
	account := serverCallerAccount(server)
	r, _ := authzReconciler(t, authzAccountObject(authzAccount), authzAccountObject(account),
		authzAgent("a1", nil, nil), server)

	syncOnce(t, r, *authzServerObject(serverOne, toolEcho))

	list := listedCallers(t, r)
	if got := list.MetaTools[subjectOf(account)]; !slices.Equal(got, []string{metaToolLoad}) {
		t.Errorf("gateway tools of the server = %v", got)
	}
	if _, narrowed := list.MetaTools[callerSubject]; narrowed {
		t.Error("an agent's gateway tools were narrowed")
	}
}

func TestACallingServerThatSharesAnAgentsAccountIsRefusedWithACondition(t *testing.T) {
	ctx := context.Background()
	server := callingServerObject(echoCalled)
	server.Spec.Image = "example.test/search:1"
	server.Spec.ServiceAccountName = authzAccount
	r, _ := authzReconciler(t, authzAgent("a1", nil, nil), server)
	mr := &MCPServerReconciler{Client: r.Client, Scheme: r.Scheme, ConfigCache: NewConfigCache()}
	agent := &kubemootv1alpha1.Agent{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: authzNS, Name: "a1"}, agent); err != nil {
		t.Fatal(err)
	}
	server.Spec.ServiceAccountName = agentAccount(agent)

	got, err := mr.withAcceptedCalls(ctx, server)
	if err != nil {
		t.Fatal(err)
	}

	assertRefused(t, got)
	d := mr.buildDeployment(got)
	if _, labelled := d.Spec.Template.Labels[labelGatewayCaller]; labelled || len(d.Spec.Template.Spec.Volumes) != 0 {
		t.Errorf("a refused server was given the gateway token: %+v", d.Spec.Template)
	}
	if len(server.Spec.CallsTools) == 0 {
		t.Error("the object the user owns was changed")
	}

	got.Spec.ServiceAccountName = "of-its-own"
	got.Spec.CallsTools = server.Spec.CallsTools
	accepted, err := mr.withAcceptedCalls(ctx, got)
	if err != nil {
		t.Fatal(err)
	}
	if meta.FindStatusCondition(accepted.Status.Conditions, ConditionGatewayCaller) != nil || !callsGateway(accepted) {
		t.Errorf("an account no agent uses: %+v", accepted.Status.Conditions)
	}
}

func assertRefused(t *testing.T, s *kubemootv1alpha1.MCPServer) {
	t.Helper()
	condition := meta.FindStatusCondition(s.Status.Conditions, ConditionGatewayCaller)
	if condition == nil || condition.Status != metav1.ConditionFalse ||
		!strings.Contains(condition.Message, "an account no agent uses") {
		t.Fatalf("condition = %+v", condition)
	}
}

func TestACallingServerWithEgressRulesStillReachesItsGateway(t *testing.T) {
	ctx := context.Background()
	server := callingServerObject(echoCalled)
	server.Spec.Image = "example.test/search:1"
	server.Spec.Egress = &kubemootv1alpha1.EgressRules{}
	gw := authzGatewayObject()
	r, _ := authzReconciler(t, gw, server)
	mr := &MCPServerReconciler{Client: r.Client, Scheme: r.Scheme, ConfigCache: NewConfigCache(),
		NetPol: &NetPolicySync{Client: r.Client, Scheme: r.Scheme, Config: netpol.Config{
			Enabled: true, Egress: netpol.EgressDeclared, OperatorNamespace: defaultOperatorNamespace}}}

	if err := mr.reconcileNetworkPolicies(ctx, server); err != nil {
		t.Fatal(err)
	}

	policy := &networkingv1.NetworkPolicy{}
	key := client.ObjectKey{Namespace: authzNS, Name: netpol.NamePrefix + "mcp-" + callingServer + "-egress"}
	if err := r.Get(ctx, key, policy); err != nil {
		t.Fatal(err)
	}
	if !admitsPods(policy, componentMCPGateway, 8080) {
		t.Errorf("no rule reaches the gateway: %+v", policy.Spec.Egress)
	}

	server.Spec.CallsTools = nil
	if err := mr.reconcileNetworkPolicies(ctx, server); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(ctx, key, policy); err != nil {
		t.Fatal(err)
	}
	if admitsPods(policy, componentMCPGateway, 8080) {
		t.Error("a server that calls no tool reaches the gateway")
	}
}

func admitsPods(policy *networkingv1.NetworkPolicy, component string, port int) bool {
	for _, rule := range policy.Spec.Egress {
		for _, peer := range rule.To {
			if peer.PodSelector == nil || peer.PodSelector.MatchLabels[labelComponent] != component {
				continue
			}
			if len(rule.Ports) == 1 && rule.Ports[0].Port.IntValue() == port {
				return true
			}
		}
	}
	return false
}
