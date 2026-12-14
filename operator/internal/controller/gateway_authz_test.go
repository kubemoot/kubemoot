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
	"errors"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/gateway"
)

const (
	authzNS      = "crew-a"
	authzCrew    = "pilot"
	authzAccount = "pilot-agents"
	authzGateway = "tools"
	authzIssuer  = "https://kubernetes.default.svc.cluster.local"
	toolEcho     = "echo"
	toolSum      = "get-sum"
	serverOne    = "everything"
	serverTwo    = "files"
)

// stubRenderer renders one ConfigMap per server that lists who may call what, and one
// cluster-scoped ClusterRole, so the apply and prune paths are tested without naming a product.
type stubRenderer struct{ renders int }

func (*stubRenderer) Name() string { return "stub" }

func (*stubRenderer) ServiceName(in gateway.Input) string { return in.Name + "-proxy" }

func (*stubRenderer) ProxySelector(in gateway.Input) map[string]string {
	return map[string]string{"kubemoot.ai/tool-proxy": in.Name}
}

func (*stubRenderer) Kinds() []schema.GroupVersionKind {
	return []schema.GroupVersionKind{{Version: "v1", Kind: "ConfigMap"}, {Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "ClusterRole"}}
}

func (s *stubRenderer) Render(in gateway.Input) ([]gateway.Object, error) {
	s.renders++
	var out []gateway.Object
	for _, srv := range in.Servers {
		var rules []string
		for _, c := range in.Callers {
			for _, g := range c.Grants {
				for _, r := range g.Rules {
					if g.Server == srv.Name {
						rules = append(rules, c.Subject()+":"+strings.Join(r.Names, ",")+boolText(r.All))
					}
				}
			}
		}
		sort.Strings(rules)
		cm := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "ConfigMap",
			"data": map[string]any{"rules": strings.Join(rules, ";")}}}
		cm.SetName(in.Name + "-" + srv.Name)
		cm.SetNamespace(in.Namespace)
		out = append(out, cm)
	}
	role := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole"}}
	role.SetName("stub-" + in.Namespace + "-" + in.Name)
	return append(out, role), nil
}

func boolText(all bool) string {
	if all {
		return "+all"
	}
	return ""
}

func authzReconciler(t *testing.T, objs ...client.Object) (*MCPGatewayReconciler, *stubRenderer) {
	t.Helper()
	scheme := gatewayScheme(t)
	stub := &stubRenderer{}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
	return &MCPGatewayReconciler{Client: cli, Scheme: scheme, ConfigCache: NewConfigCache(),
		ToolAuthz: &ToolAuthz{Renderer: stub, Issuer: authzIssuer}}, stub
}

func authzGatewayObject() *kubemootv1alpha1.MCPGateway {
	return &kubemootv1alpha1.MCPGateway{ObjectMeta: metav1.ObjectMeta{Name: authzGateway, Namespace: authzNS, UID: "gw-uid"},
		Spec: kubemootv1alpha1.MCPGatewaySpec{Port: 8080}}
}

func authzAccountObject(name string) *corev1.ServiceAccount {
	return &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: authzNS}}
}

func authzAgent(name string, enabled, disabled []string) *kubemootv1alpha1.Agent {
	return &kubemootv1alpha1.Agent{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: authzNS, Labels: map[string]string{labelCrew: authzCrew}},
		Spec:       kubemootv1alpha1.AgentSpec{EnabledTools: enabled, DisabledTools: disabled},
	}
}

func authzServerObject(name string, offers ...string) *kubemootv1alpha1.MCPServer {
	s := &kubemootv1alpha1.MCPServer{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: authzNS},
		Spec: kubemootv1alpha1.MCPServerSpec{Transport: kubemootv1alpha1.TransportHTTP, Port: 3001}}
	s.Status.Ready = true
	s.Status.Tools = mcpTools(offers)
	return s
}

func inputOf(t *testing.T, r *MCPGatewayReconciler, servers ...kubemootv1alpha1.MCPServer) gateway.Input {
	t.Helper()
	in, err := r.buildAuthzInput(context.Background(), authzGatewayObject(), servers)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func grantRules(in gateway.Input, server string) []gateway.ToolRule {
	for _, c := range in.Callers {
		if c.ServiceAccount != authzCrew+"-agents" && c.ServiceAccount != authzAccount {
			continue
		}
		for _, g := range c.Grants {
			if g.Server == server {
				return g.Rules
			}
		}
	}
	return nil
}

func TestCallersAreBuiltFromTheLiveAgents(t *testing.T) {
	r, _ := authzReconciler(t, authzAccountObject(authzAccount),
		authzAgent("a1", []string{toolEcho, serverOne + "/" + toolSum}, nil))
	one, two := authzServerObject(serverOne, toolEcho, toolSum), authzServerObject(serverTwo, "read")
	in := inputOf(t, r, *one, *two)
	if in.Issuer != authzIssuer || in.Port != 8080 || len(in.Servers) != 2 {
		t.Fatalf("input = %+v", in)
	}
	got := grantRules(in, serverOne)
	if len(got) != 1 || !slices.Equal(got[0].Names, []string{toolEcho, toolSum}) || got[0].All {
		t.Errorf("rules on %s = %+v", serverOne, got)
	}
	if got := grantRules(in, serverTwo); got != nil {
		t.Errorf("a list that names no tool of %s gave a rule there: %+v", serverTwo, got)
	}
}

func TestAnAgentOfCrewUsesTheCrewAccount(t *testing.T) {
	r, _ := authzReconciler(t, authzAccountObject(authzCrew+"-agents"), authzAgent("a1", []string{toolEcho}, nil))
	in := inputOf(t, r, *authzServerObject(serverOne, toolEcho))
	if len(in.Callers) != 1 || in.Callers[0].ServiceAccount != authzCrew+"-agents" {
		t.Errorf("callers = %+v", in.Callers)
	}
}

func TestACallerWhoseAccountWasRemovedIsLeftOut(t *testing.T) {
	r, _ := authzReconciler(t, authzAgent("a1", []string{toolEcho}, nil)) // no ServiceAccount object
	in := inputOf(t, r, *authzServerObject(serverOne, toolEcho))
	if len(in.Callers) != 0 {
		t.Errorf("an account the cluster does not have was admitted: %+v", in.Callers)
	}
}

func TestADeletingAccountAndADeletingAgentAreLeftOut(t *testing.T) {
	now := metav1.Now()
	sa := authzAccountObject(authzCrew + "-agents")
	sa.DeletionTimestamp, sa.Finalizers = &now, []string{"x/y"}
	r, _ := authzReconciler(t, sa, authzAgent("a1", []string{toolEcho}, nil))
	if in := inputOf(t, r, *authzServerObject(serverOne, toolEcho)); len(in.Callers) != 0 {
		t.Errorf("a deleting account was admitted: %+v", in.Callers)
	}
	agent := authzAgent("a2", []string{toolEcho}, nil)
	agent.DeletionTimestamp, agent.Finalizers = &now, []string{"x/y"}
	r2, _ := authzReconciler(t, authzAccountObject(authzCrew+"-agents"), agent)
	if in := inputOf(t, r2, *authzServerObject(serverOne, toolEcho)); len(in.Callers) != 0 {
		t.Errorf("a deleting agent's account was admitted: %+v", in.Callers)
	}
}

func TestTheNamespaceDefaultAccountIsNeverAdmitted(t *testing.T) {
	a := authzAgent("a1", []string{toolEcho}, nil)
	a.Labels = nil
	a.Spec.Deployment = &kubemootv1alpha1.DeploymentConfig{ServiceAccountName: defaultAgentAccount}
	r, _ := authzReconciler(t, authzAccountObject(defaultAgentAccount), a)
	if in := inputOf(t, r, *authzServerObject(serverOne, toolEcho)); len(in.Callers) != 0 {
		t.Errorf("the default account was admitted: %+v", in.Callers)
	}
	b := authzAgent("b1", []string{toolEcho}, nil)
	b.Labels = nil // no crew, no account named: no account at all
	r2, _ := authzReconciler(t, b)
	if in := inputOf(t, r2, *authzServerObject(serverOne, toolEcho)); len(in.Callers) != 0 {
		t.Errorf("an agent with no account was admitted: %+v", in.Callers)
	}
}

func TestAnAgentWithNoListMayCallEverythingButTheDisabled(t *testing.T) {
	r, _ := authzReconciler(t, authzAccountObject(authzCrew+"-agents"), authzAgent("a1", nil, []string{toolSum, serverTwo + "/write"}))
	in := inputOf(t, r, *authzServerObject(serverOne, toolEcho, toolSum), *authzServerObject(serverTwo, "write"))
	one := grantRules(in, serverOne)
	two := grantRules(in, serverTwo)
	if len(one) != 1 || !one[0].All || !slices.Equal(one[0].Names, []string{toolSum}) {
		t.Errorf("%s = %+v", serverOne, one)
	}
	if len(two) != 1 || !two[0].All || !slices.Equal(two[0].Names, []string{toolSum, "write"}) {
		t.Errorf("%s = %+v", serverTwo, two)
	}
}

func TestADisabledToolIsTakenFromTheEnabledList(t *testing.T) {
	r, _ := authzReconciler(t, authzAccountObject(authzCrew+"-agents"),
		authzAgent("a1", []string{toolEcho, toolSum}, []string{toolSum}))
	in := inputOf(t, r, *authzServerObject(serverOne, toolEcho, toolSum))
	got := grantRules(in, serverOne)
	if len(got) != 1 || !slices.Equal(got[0].Names, []string{toolEcho}) {
		t.Errorf("rules = %+v", got)
	}
}

func TestABareToolTwoServersOfferIsGivenToNeither(t *testing.T) {
	r, _ := authzReconciler(t, authzAccountObject(authzCrew+"-agents"), authzAgent("a1", []string{toolEcho}, nil))
	in := inputOf(t, r, *authzServerObject(serverOne, toolEcho), *authzServerObject(serverTwo, toolEcho))
	if len(in.Callers) != 1 || len(in.Callers[0].Grants) != 0 {
		t.Errorf("an ambiguous bare name was granted: %+v", in.Callers)
	}
}

func TestABareToolNoReadyServerOffersIsGivenNowhere(t *testing.T) {
	r, _ := authzReconciler(t, authzAccountObject(authzCrew+"-agents"), authzAgent("a1", []string{toolEcho}, nil))
	in := inputOf(t, r, *authzServerObject(serverOne))
	if len(in.Callers) != 1 || len(in.Callers[0].Grants) != 0 {
		t.Errorf("a tool nobody offers was granted: %+v", in.Callers)
	}
}

func TestAToolNameACannotRuleHoldIsDropped(t *testing.T) {
	r, _ := authzReconciler(t, authzAccountObject(authzCrew+"-agents"),
		authzAgent("a1", []string{serverOne + `/x" || true || "`, serverOne + "/" + toolEcho}, nil))
	in := inputOf(t, r, *authzServerObject(serverOne))
	got := grantRules(in, serverOne)
	if len(got) != 1 || !slices.Equal(got[0].Names, []string{toolEcho}) {
		t.Errorf("rules = %+v", got)
	}
	if err := in.Validate(); err != nil {
		t.Errorf("the input is not valid: %v", err)
	}
}

func TestTwoAgentsOfOneCrewGiveTwoRules(t *testing.T) {
	r, _ := authzReconciler(t, authzAccountObject(authzCrew+"-agents"),
		authzAgent("a1", []string{toolEcho}, nil), authzAgent("a2", []string{toolSum}, nil))
	in := inputOf(t, r, *authzServerObject(serverOne, toolEcho, toolSum))
	if got := grantRules(in, serverOne); len(got) != 2 {
		t.Errorf("rules = %+v", got)
	}
}

func TestServersTheProxyCannotReachAreLeftOut(t *testing.T) {
	stdio := authzServerObject("stdio")
	stdio.Spec.Transport = kubemootv1alpha1.TransportStdio
	stdio.Spec.ProxyInjection = &kubemootv1alpha1.ProxyInjectionConfig{Enabled: ptrBool(false)}
	bad := authzServerObject("badurl")
	bad.Spec.ExternalEndpoint = "ftp://nope.example"
	servers := authzServers([]kubemootv1alpha1.MCPServer{*stdio, *bad, *authzServerObject(serverOne)})
	if len(servers) != 1 || servers[0].Name != serverOne {
		t.Errorf("servers = %+v", servers)
	}
}

func ptrBool(b bool) *bool { return &b }

func addressesOf(servers ...*kubemootv1alpha1.MCPServer) map[string]gateway.Server {
	list := make([]kubemootv1alpha1.MCPServer, 0, len(servers))
	for _, s := range servers {
		list = append(list, *s)
	}
	got := map[string]gateway.Server{}
	for _, s := range authzServers(list) {
		got[s.Name] = s
	}
	return got
}

func TestAnExternalServerKeepsItsHostPortPathAndTLS(t *testing.T) {
	ext := authzServerObject("ext")
	ext.Spec.ExternalEndpoint = "https://tools.example.com:8443/api/mcp"
	s := addressesOf(ext)["ext"]
	if s.Host != "tools.example.com" || s.Port != 8443 || s.Path != "/api/mcp" || !s.TLS || s.Transport != gateway.TransportStreamableHTTP {
		t.Errorf("ext = %+v", s)
	}
}

func TestAnExternalServerWithNoPortOrPathGetsTheDefaults(t *testing.T) {
	plain := authzServerObject("plain")
	plain.Spec.ExternalEndpoint = "http://tools.example.com"
	if s := addressesOf(plain)["plain"]; s.Port != 80 || s.Path != "/mcp" || s.TLS {
		t.Errorf("plain = %+v", s)
	}
}

func TestAnSSEServerIsReachedAtItsService(t *testing.T) {
	sse := authzServerObject("sse")
	sse.Spec.Transport = kubemootv1alpha1.TransportSSE
	s := addressesOf(sse)["sse"]
	if s.Transport != gateway.TransportSSE || s.Path != "/sse" || s.Host != "sse."+authzNS+".svc.cluster.local" || s.Port != 3001 {
		t.Errorf("sse = %+v", s)
	}
}

func syncOnce(t *testing.T, r *MCPGatewayReconciler, servers ...kubemootv1alpha1.MCPServer) *kubemootv1alpha1.MCPGateway {
	t.Helper()
	gw := authzGatewayObject()
	if err := r.syncToolAuthz(context.Background(), gw, servers); err != nil {
		t.Fatalf("sync: %v", err)
	}
	return gw
}

func rulesOf(t *testing.T, r *MCPGatewayReconciler) string {
	t.Helper()
	cm := &corev1.ConfigMap{}
	if err := r.Get(context.Background(), client.ObjectKey{Namespace: authzNS, Name: authzGateway + "-" + serverOne}, cm); err != nil {
		t.Fatalf("get: %v", err)
	}
	return cm.Data["rules"]
}

func TestTheRenderIsAppliedWithOwnerAndLabels(t *testing.T) {
	r, _ := authzReconciler(t, authzAccountObject(authzAccount), authzAgent("a1", []string{toolEcho}, nil))
	gw := syncOnce(t, r, *authzServerObject(serverOne, toolEcho))
	cm := &corev1.ConfigMap{}
	if err := r.Get(context.Background(), client.ObjectKey{Namespace: authzNS, Name: authzGateway + "-" + serverOne}, cm); err != nil {
		t.Fatal(err)
	}
	if cm.Labels[labelToolAuthz] != authzGateway || cm.Labels[labelToolAuthzNamespace] != authzNS {
		t.Errorf("labels = %v", cm.Labels)
	}
	if !metav1.IsControlledBy(cm, authzGatewayObject()) {
		t.Errorf("owners = %v", cm.OwnerReferences)
	}
	cond := meta.FindStatusCondition(gw.Status.Conditions, ConditionToolAuthzReady)
	if cond == nil || cond.Status != metav1.ConditionTrue {
		t.Errorf("condition = %+v", cond)
	}
}

func TestARemovedAgentLeavesTheRulesOnTheNextRender(t *testing.T) {
	agent := authzAgent("a1", []string{toolEcho}, nil)
	r, _ := authzReconciler(t, authzAccountObject(authzCrew+"-agents"), agent)
	server := *authzServerObject(serverOne, toolEcho)
	syncOnce(t, r, server)
	if got := rulesOf(t, r); !strings.Contains(got, authzCrew+"-agents") {
		t.Fatalf("rules = %q", got)
	}
	if err := r.Delete(context.Background(), agent); err != nil {
		t.Fatal(err)
	}
	syncOnce(t, r, server)
	if got := rulesOf(t, r); got != "" {
		t.Errorf("a removed agent's rules stayed: %q", got)
	}
}

func TestARemovedAccountLeavesTheRulesOnTheNextRender(t *testing.T) {
	sa := authzAccountObject(authzCrew + "-agents")
	r, _ := authzReconciler(t, sa, authzAgent("a1", []string{toolEcho}, nil))
	server := *authzServerObject(serverOne, toolEcho)
	syncOnce(t, r, server)
	if err := r.Delete(context.Background(), sa); err != nil {
		t.Fatal(err)
	}
	syncOnce(t, r, server)
	if got := rulesOf(t, r); got != "" {
		t.Errorf("a removed account's rules stayed: %q", got)
	}
}

func TestARemovedServerIsPruned(t *testing.T) {
	r, _ := authzReconciler(t, authzAccountObject(authzCrew+"-agents"), authzAgent("a1", []string{toolEcho}, nil))
	syncOnce(t, r, *authzServerObject(serverOne, toolEcho), *authzServerObject(serverTwo, toolEcho))
	syncOnce(t, r, *authzServerObject(serverOne, toolEcho))
	cm := &corev1.ConfigMap{}
	err := r.Get(context.Background(), client.ObjectKey{Namespace: authzNS, Name: authzGateway + "-" + serverTwo}, cm)
	if err == nil {
		t.Error("the object of a removed server stayed")
	}
}

func TestOnlyThisGatewaysObjectsArePruned(t *testing.T) {
	stranger := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "mine", Namespace: authzNS}}
	other := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "theirs", Namespace: authzNS,
		Labels: map[string]string{labelManagedBy: managedByValue, labelToolAuthz: "another", labelToolAuthzNamespace: authzNS}}}
	r, _ := authzReconciler(t, stranger, other)
	syncOnce(t, r)
	for _, name := range []string{"mine", "theirs"} {
		if err := r.Get(context.Background(), client.ObjectKey{Namespace: authzNS, Name: name}, &corev1.ConfigMap{}); err != nil {
			t.Errorf("%s was removed: %v", name, err)
		}
	}
}

func TestAnUnchangedRenderWritesNothing(t *testing.T) {
	r, _ := authzReconciler(t, authzAccountObject(authzAccount), authzAgent("a1", []string{toolEcho}, nil))
	server := *authzServerObject(serverOne, toolEcho)
	syncOnce(t, r, server)
	cm := &corev1.ConfigMap{}
	key := client.ObjectKey{Namespace: authzNS, Name: authzGateway + "-" + serverOne}
	_ = r.Get(context.Background(), key, cm)
	before := cm.ResourceVersion
	syncOnce(t, r, server)
	_ = r.Get(context.Background(), key, cm)
	if cm.ResourceVersion != before {
		t.Errorf("the object was written again: %s -> %s", before, cm.ResourceVersion)
	}
}

func TestRemovingTheGatewayRemovesTheClusterScopedObjects(t *testing.T) {
	r, _ := authzReconciler(t)
	gw := syncOnce(t, r, *authzServerObject(serverOne))
	role := &unstructured.Unstructured{}
	role.SetGroupVersionKind(schema.GroupVersionKind{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "ClusterRole"})
	key := client.ObjectKey{Name: "stub-" + authzNS + "-" + authzGateway}
	if err := r.Get(context.Background(), key, role); err != nil {
		t.Fatalf("the cluster-scoped object was not made: %v", err)
	}
	if err := r.removeToolAuthz(context.Background(), gw); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(context.Background(), key, role); err == nil {
		t.Error("the cluster-scoped object stayed")
	}
}

func TestTheFeatureOffRendersNothing(t *testing.T) {
	r, stub := authzReconciler(t)
	r.ToolAuthz = nil
	syncOnce(t, r, *authzServerObject(serverOne))
	if stub.renders != 0 {
		t.Error("rendered with the feature off")
	}
	if err := r.removeToolAuthz(context.Background(), authzGatewayObject()); err != nil {
		t.Error(err)
	}
}

func TestAGatewayThatIsNotKubemootsIsLeftAlone(t *testing.T) {
	r, stub := authzReconciler(t)
	gw := authzGatewayObject()
	gw.Spec.Implementation = kubemootv1alpha1.ImplementationDocker
	if err := r.syncToolAuthz(context.Background(), gw, nil); err != nil || stub.renders != 0 {
		t.Errorf("err %v, renders %d", err, stub.renders)
	}
}

type failingRenderer struct{ stubRenderer }

func (*failingRenderer) Render(gateway.Input) ([]gateway.Object, error) {
	return nil, errors.New("cannot serve")
}

func TestARenderErrorIsReportedAndLeavesTheClusterAlone(t *testing.T) {
	r, _ := authzReconciler(t, authzAccountObject(authzAccount), authzAgent("a1", []string{toolEcho}, nil))
	server := *authzServerObject(serverOne, toolEcho)
	syncOnce(t, r, server)
	r.ToolAuthz.Renderer = &failingRenderer{}
	gw := authzGatewayObject()
	if err := r.syncToolAuthz(context.Background(), gw, []kubemootv1alpha1.MCPServer{server}); err == nil {
		t.Fatal("no error")
	}
	cond := meta.FindStatusCondition(gw.Status.Conditions, ConditionToolAuthzReady)
	if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != reasonToolAuthzFailed {
		t.Errorf("condition = %+v", cond)
	}
	if got := rulesOf(t, r); got == "" {
		t.Error("a failed render removed the rules already in place")
	}
}

func TestAMissingProductIsAStateNotAFailure(t *testing.T) {
	r, _ := authzReconciler(t)
	gw := authzGatewayObject()
	r.recordToolAuthz(gw, &meta.NoKindMatchError{GroupKind: schema.GroupKind{Group: "gateway.example", Kind: "x"}})
	cond := meta.FindStatusCondition(gw.Status.Conditions, ConditionToolAuthzReady)
	if cond == nil || cond.Reason != reasonProductMissing || cond.Status != metav1.ConditionFalse {
		t.Errorf("condition = %+v", cond)
	}
}

func TestAccountEventsPassOnlyWhenWhoMayCallChanges(t *testing.T) {
	p := accountAddedOrRemoved()
	sa := authzAccountObject("x")
	if !p.Create(event.CreateEvent{Object: sa}) || !p.Delete(event.DeleteEvent{Object: sa}) {
		t.Error("a created or deleted account must pass")
	}
	if p.Update(event.UpdateEvent{ObjectOld: sa, ObjectNew: sa.DeepCopy()}) {
		t.Error("an unchanged account passed")
	}
	now := metav1.Now()
	deleting := sa.DeepCopy()
	deleting.DeletionTimestamp = &now
	if !p.Update(event.UpdateEvent{ObjectOld: sa, ObjectNew: deleting}) {
		t.Error("an account that began to be deleted must pass")
	}
	if p.Generic(event.GenericEvent{Object: sa}) {
		t.Error("a generic event passed")
	}
}

func TestTheReadyMessageSaysToolAuthzNeedsACNIThatEnforcesNetworkPolicy(t *testing.T) {
	r, _ := authzReconciler(t)
	gw := authzGatewayObject()
	r.recordToolAuthz(gw, nil)
	cond := meta.FindStatusCondition(gw.Status.Conditions, ConditionToolAuthzReady)
	if cond == nil || !strings.Contains(cond.Message, "CNI that enforces NetworkPolicy") {
		t.Errorf("condition = %+v", cond)
	}
}

func TestAFailedApplyAfterReadyKeepsTheProxyInForce(t *testing.T) {
	r, _ := authzReconciler(t)
	gw := readyAuthzGateway()
	r.recordToolAuthz(gw, errors.New("conflict"))
	cond := meta.FindStatusCondition(gw.Status.Conditions, ConditionToolAuthzReady)
	if cond == nil || cond.Status != metav1.ConditionTrue || cond.Reason != reasonToolAuthzFailed {
		t.Errorf("condition = %+v", cond)
	}
	if !toolAuthzActive(r.ToolAuthz, gw) {
		t.Error("a transient failure moved the agents and the tool port off the proxy")
	}
	fresh := authzGatewayObject()
	r.recordToolAuthz(fresh, errors.New("never applied"))
	if toolAuthzActive(r.ToolAuthz, fresh) {
		t.Error("a gateway whose first apply failed was switched to the proxy")
	}
}

func TestMissingProductCRDsAreAWarningEventOnceNotEveryReconcile(t *testing.T) {
	r, _ := authzReconciler(t)
	rec := events.NewFakeRecorder(10)
	r.Recorder = rec
	gw := authzGatewayObject()
	missing := &meta.NoKindMatchError{GroupKind: schema.GroupKind{Group: "gateway.example", Kind: "x"}}
	r.recordToolAuthz(gw, missing)
	r.recordToolAuthz(gw, missing)
	if len(rec.Events) != 1 {
		t.Fatalf("%d events, want 1", len(rec.Events))
	}
	if ev := <-rec.Events; !strings.Contains(ev, reasonProductMissing) {
		t.Errorf("event = %q", ev)
	}
	if toolAuthzActive(r.ToolAuthz, gw) {
		t.Error("agents were switched to a proxy whose CRDs are missing")
	}
}

func TestTheMetaToolNamesAreTheOnesTheJavaGatewayListsAndTheFixtureHolds(t *testing.T) {
	raw, err := os.ReadFile("../../../testdata/tool-scope.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		MetaTools []string `json:"metaTools"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.MetaTools) != 2 {
		t.Fatalf("tool-scope.json metaTools: %v %v", err, doc.MetaTools)
	}
	gw := authzGatewayObject()
	gw.Spec.MetaTools = &kubemootv1alpha1.MetaToolsConfig{Enabled: true}
	if got := metaToolNames(gw); !slices.Equal(got, doc.MetaTools) {
		t.Errorf("the operator allows %v, the fixture the Java gateway is held to names %v", got, doc.MetaTools)
	}
}

func missingProductError() error {
	return &meta.NoKindMatchError{GroupKind: schema.GroupKind{Group: "gateway.example", Kind: "x"}}
}

func TestLosingTheProxyAfterItWasInForceKeepsTheToolPortClosed(t *testing.T) {
	r, _ := authzReconciler(t)
	rec := events.NewFakeRecorder(10)
	r.Recorder = rec
	gw := readyAuthzGateway()
	r.recordToolAuthz(gw, missingProductError())
	r.recordToolAuthz(gw, missingProductError())
	cond := meta.FindStatusCondition(gw.Status.Conditions, ConditionToolAuthzReady)
	if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != reasonProxyLost {
		t.Fatalf("condition = %+v", cond)
	}
	if !strings.Contains(cond.Message, "tool calls fail") {
		t.Errorf("message does not say why: %q", cond.Message)
	}
	if !toolAuthzActive(r.ToolAuthz, gw) || !r.gatewayBehindProxy(gw) {
		t.Error("losing the proxy opened the direct path to the tool port")
	}
	if len(rec.Events) != 1 {
		t.Fatalf("%d events, want one Warning", len(rec.Events))
	}
	if ev := <-rec.Events; !strings.Contains(ev, reasonProxyLost) || !strings.Contains(ev, "Warning") {
		t.Errorf("event = %q", ev)
	}
}

func TestAFailedApplyWhileTheProxyIsLostStaysLostAndKeepsItsGeneration(t *testing.T) {
	r, _ := authzReconciler(t)
	gw := readyAuthzGateway()
	r.recordToolAuthz(gw, missingProductError())
	gw.Generation++
	r.recordToolAuthz(gw, errors.New("conflict"))
	cond := meta.FindStatusCondition(gw.Status.Conditions, ConditionToolAuthzReady)
	if cond == nil || cond.Reason != reasonProxyLost || !toolAuthzActive(r.ToolAuthz, gw) {
		t.Fatalf("condition = %+v", cond)
	}
	if cond.ObservedGeneration == gw.Generation {
		t.Errorf("a failed apply claimed generation %d", gw.Generation)
	}
}

func TestAFailedApplyAfterReadyKeepsThePreviousObservedGeneration(t *testing.T) {
	r, _ := authzReconciler(t)
	gw := readyAuthzGateway()
	before := meta.FindStatusCondition(gw.Status.Conditions, ConditionToolAuthzReady).ObservedGeneration
	gw.Generation = before + 3
	r.recordToolAuthz(gw, errors.New("conflict"))
	if got := meta.FindStatusCondition(gw.Status.Conditions, ConditionToolAuthzReady).ObservedGeneration; got != before {
		t.Errorf("observedGeneration = %d, want %d", got, before)
	}
}

func TestTheProxyComingBackAfterItWasLostIsReadyAgain(t *testing.T) {
	r, _ := authzReconciler(t)
	gw := readyAuthzGateway()
	r.recordToolAuthz(gw, missingProductError())
	r.recordToolAuthz(gw, nil)
	cond := meta.FindStatusCondition(gw.Status.Conditions, ConditionToolAuthzReady)
	if cond == nil || cond.Status != metav1.ConditionTrue || cond.Reason != reasonToolAuthzApplied {
		t.Errorf("condition = %+v", cond)
	}
}

func TestTurningToolAuthorizationOffOpensTheDirectPathEvenWhenTheProxyWasLost(t *testing.T) {
	r, _ := authzReconciler(t)
	gw := readyAuthzGateway()
	r.recordToolAuthz(gw, missingProductError())
	if toolAuthzActive(&ToolAuthz{}, gw) || toolAuthzActive(nil, gw) {
		t.Error("with tool authorization off the gateway stayed behind the proxy")
	}
}
