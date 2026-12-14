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
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	callersNS    = "crew-a"
	callersCrew  = "pilot"
	callersAcct  = "pilot-agents"
	callersAdmin = "tok-callers"
	toolSearch   = "search"
	toolDelete   = "srv/delete"
)

func callersAgent(name string, mutate func(*kubemootv1alpha1.Agent)) *kubemootv1alpha1.Agent {
	a := &kubemootv1alpha1.Agent{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: callersNS, Labels: map[string]string{labelCrew: callersCrew}},
	}
	if mutate != nil {
		mutate(a)
	}
	return a
}

// pushes records every body PUT to the gateway's caller route, newest last.
type pushes struct {
	mu     sync.Mutex
	bodies []string
	auth   []string
	urls   []string
	status int
}

func (p *pushes) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, _ := io.ReadAll(req.Body)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.bodies = append(p.bodies, string(raw))
	p.auth = append(p.auth, req.Header.Get("Authorization"))
	p.urls = append(p.urls, req.Method+" "+req.URL.String())
	code := p.status
	if code == 0 {
		code = http.StatusNoContent
	}
	return &http.Response{StatusCode: code, Status: http.StatusText(code), Body: io.NopCloser(strings.NewReader("")),
		Header: http.Header{}}, nil
}

func (p *pushes) last(t *testing.T) gatewayCallerRegistry {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.bodies) == 0 {
		t.Fatal("nothing was pushed")
	}
	var reg gatewayCallerRegistry
	if err := json.Unmarshal([]byte(p.bodies[len(p.bodies)-1]), &reg); err != nil {
		t.Fatal(err)
	}
	return reg
}

func callersReconciler(t *testing.T, rt http.RoundTripper, objs ...client.Object) *MCPGatewayReconciler {
	t.Helper()
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: adminTestSecret, Namespace: callersNS},
		Data:       map[string][]byte{gatewayAdminTokenKey: []byte(callersAdmin)},
	}
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(append(objs, secret)...).Build()
	return &MCPGatewayReconciler{Client: cl, Scheme: gatewayScheme(t), ConfigCache: NewConfigCache(),
		HTTPClient: &http.Client{Transport: rt}}
}

func TestRegistryHoldsEachCrewAccountWithItsAgentsToolLists(t *testing.T) {
	reader := callersAgent("reader", func(a *kubemootv1alpha1.Agent) { a.Spec.EnabledTools = []string{toolSearch} })
	writer := callersAgent("writer", func(a *kubemootv1alpha1.Agent) { a.Spec.DisabledTools = []string{toolDelete} })
	own := callersAgent("own", func(a *kubemootv1alpha1.Agent) {
		a.Spec.Deployment = &kubemootv1alpha1.DeploymentConfig{ServiceAccountName: "special"}
	})
	r := callersReconciler(t, nil, reader, writer, own)

	reg, err := buildCallerRegistry(context.Background(), r.Client, r.ConfigCache, callersNS)
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Callers) != 2 || reg.Callers[0].ServiceAccount != callersAcct || reg.Callers[1].ServiceAccount != "special" {
		t.Fatalf("callers = %+v", reg.Callers)
	}
	crew := reg.Callers[0]
	if crew.Namespace != callersNS || crew.Crew != callersCrew || len(crew.Agents) != 2 {
		t.Fatalf("the crew's caller = %+v", crew)
	}
	if !slices.ContainsFunc(crew.Agents, func(a gatewayCallerAgent) bool { return slices.Equal(a.EnabledTools, []string{toolSearch}) }) ||
		!slices.ContainsFunc(crew.Agents, func(a gatewayCallerAgent) bool { return slices.Equal(a.DisabledTools, []string{toolDelete}) }) {
		t.Errorf("the agents' lists are not carried as declared: %+v", crew.Agents)
	}
}

func TestRegistrySkipsAnAgentOfTheDefaultAccountAndADeletingAgent(t *testing.T) {
	bare := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: "bare", Namespace: callersNS}}
	named := callersAgent("named", func(a *kubemootv1alpha1.Agent) {
		a.Spec.Deployment = &kubemootv1alpha1.DeploymentConfig{ServiceAccountName: defaultAgentAccount}
	})
	going := callersAgent("going", func(a *kubemootv1alpha1.Agent) {
		now := metav1.Now()
		a.DeletionTimestamp = &now
		a.Finalizers = []string{"test/hold"}
	})
	other := callersAgent("elsewhere", nil)
	other.Namespace = "crew-b"
	r := callersReconciler(t, nil, bare, named, going, other)

	reg, err := buildCallerRegistry(context.Background(), r.Client, r.ConfigCache, callersNS)
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Callers) != 0 {
		t.Errorf("an agent of the shared default account, a deleting agent or another namespace's agent was admitted: %+v", reg.Callers)
	}
}

func TestRegistryAppliesTheWorkspaceAccessTheAgentsOwnEnvAppliesToo(t *testing.T) {
	agent := callersAgent("reader", func(a *kubemootv1alpha1.Agent) {
		a.Spec.Workspace = &kubemootv1alpha1.AgentWorkspace{Access: kubemootv1alpha1.WorkspaceAccessNone}
	})
	r := callersReconciler(t, nil, agent)
	reg, err := buildCallerRegistry(context.Background(), r.Client, r.ConfigCache, callersNS)
	if err != nil {
		t.Fatal(err)
	}
	if got := reg.Callers[0].Agents[0].DisabledTools; len(got) == 0 {
		t.Errorf("access none disables the workspace tools for the agent, and the registry carries none: %+v", reg.Callers[0])
	}
}

func TestCallersAreSentToTheAdminPortWithTheAdminToken(t *testing.T) {
	rec := &pushes{}
	r := callersReconciler(t, rec, callersAgent("reader", nil))
	if err := r.syncCallerRegistry(context.Background(), adminTestGatewayIn()); err != nil {
		t.Fatal(err)
	}
	if rec.urls[0] != "PUT http://gw.crew-a.svc:8081/admin/callers" || rec.auth[0] != "Bearer "+callersAdmin {
		t.Errorf("push = %s with %q", rec.urls[0], rec.auth[0])
	}
}

func adminTestGatewayIn() *kubemootv1alpha1.MCPGateway {
	gw := adminTestGW()
	gw.Namespace = callersNS
	return gw
}

// An enabledTools edit is on the gateway after the reconcile the Agent watch starts, with no restart:
// the second push carries the new list. Nothing waits on a clock; the push is the state.
func TestAnEnabledToolsEditReachesTheGatewayOnTheNextReconcile(t *testing.T) {
	ctx := context.Background()
	agent := callersAgent("reader", func(a *kubemootv1alpha1.Agent) { a.Spec.EnabledTools = []string{toolSearch} })
	rec := &pushes{}
	r := callersReconciler(t, rec, agent)
	gw := adminTestGatewayIn()
	if err := r.syncCallerRegistry(ctx, gw); err != nil {
		t.Fatal(err)
	}
	if got := rec.last(t).Callers[0].Agents[0].EnabledTools; !slices.Equal(got, []string{toolSearch}) {
		t.Fatalf("first push = %v", got)
	}

	live := &kubemootv1alpha1.Agent{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: callersNS, Name: "reader"}, live); err != nil {
		t.Fatal(err)
	}
	live.Spec.EnabledTools = []string{toolSearch, "srv/read"}
	if err := r.Update(ctx, live); err != nil {
		t.Fatal(err)
	}
	if err := r.syncCallerRegistry(ctx, gw); err != nil {
		t.Fatal(err)
	}
	if got := rec.last(t).Callers[0].Agents[0].EnabledTools; !slices.Equal(got, []string{toolSearch, "srv/read"}) {
		t.Errorf("the edit did not reach the gateway: %v", got)
	}
}

func TestAnAgentRemovedFromTheNamespaceLeavesTheRegistry(t *testing.T) {
	ctx := context.Background()
	rec := &pushes{}
	r := callersReconciler(t, rec, callersAgent("reader", nil))
	gw := adminTestGatewayIn()
	if err := r.Delete(ctx, callersAgent("reader", nil)); err != nil {
		t.Fatal(err)
	}
	if err := r.syncCallerRegistry(ctx, gw); err != nil {
		t.Fatal(err)
	}
	if got := rec.last(t).Callers; len(got) != 0 {
		t.Errorf("a gone agent is still admitted: %+v", got)
	}
}

func TestAGatewayThatRefusesTheCallersIsAnError(t *testing.T) {
	rec := &pushes{status: http.StatusForbidden}
	r := callersReconciler(t, rec, callersAgent("reader", nil))
	if err := r.syncCallerRegistry(context.Background(), adminTestGatewayIn()); err == nil {
		t.Error("a refused push is reported, so the reconcile is retried")
	}
}

func TestOnlyAKubemootGatewayTakesCallers(t *testing.T) {
	rec := &pushes{}
	r := callersReconciler(t, rec, callersAgent("reader", nil))
	gw := adminTestGatewayIn()
	gw.Spec.Implementation = kubemootv1alpha1.ImplementationContextForge
	if err := r.syncCallerRegistry(context.Background(), gw); err != nil || len(rec.bodies) != 0 {
		t.Errorf("a gateway of another implementation was pushed to: %v %v", err, rec.bodies)
	}
}

func TestTheGatewayMayCreateTokenReviewsAndNothingElse(t *testing.T) {
	ctx := context.Background()
	r := callersReconciler(t, nil)
	gw := adminTestGatewayIn()
	for range 2 {
		if err := r.ensureGatewayTokenReview(ctx, gw); err != nil {
			t.Fatal(err)
		}
	}
	name := gatewayTokenReviewName(gw)
	assertTokenReviewRole(t, r, name)
	assertTokenReviewBinding(t, r, name, gw)
	for range 2 {
		if err := r.deleteGatewayTokenReview(ctx, gw); err != nil {
			t.Fatalf("deleting must not fail, even twice: %v", err)
		}
	}
	if err := r.Get(ctx, types.NamespacedName{Name: name}, &rbacv1.ClusterRole{}); err == nil {
		t.Error("the role outlived the gateway")
	}
}

func assertTokenReviewRole(t *testing.T, r *MCPGatewayReconciler, name string) {
	t.Helper()
	role := &rbacv1.ClusterRole{}
	if err := r.Get(context.Background(), types.NamespacedName{Name: name}, role); err != nil {
		t.Fatal(err)
	}
	rule := role.Rules[0]
	if len(role.Rules) != 1 || !slices.Equal(rule.APIGroups, []string{"authentication.k8s.io"}) ||
		!slices.Equal(rule.Resources, []string{"tokenreviews"}) || !slices.Equal(rule.Verbs, []string{"create"}) {
		t.Errorf("rules = %+v", role.Rules)
	}
}

func assertTokenReviewBinding(t *testing.T, r *MCPGatewayReconciler, name string, gw *kubemootv1alpha1.MCPGateway) {
	t.Helper()
	binding := &rbacv1.ClusterRoleBinding{}
	if err := r.Get(context.Background(), types.NamespacedName{Name: name}, binding); err != nil {
		t.Fatal(err)
	}
	if binding.RoleRef.Name != name || len(binding.Subjects) != 1 ||
		binding.Subjects[0].Name != credentialBrokerAccountName(gw.Name) || binding.Subjects[0].Namespace != callersNS {
		t.Errorf("binding = %+v", binding)
	}
}

func TestTheGatewayRunsAsItsOwnAccountWithoutAServerThatLeases(t *testing.T) {
	ctx := context.Background()
	r := callersReconciler(t, nil)
	gw := adminTestGatewayIn()
	d := &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "gateway"}}}}}}
	if err := r.applyCredentialBroker(ctx, gw, d); err != nil {
		t.Fatal(err)
	}
	if got := d.Spec.Template.Spec.ServiceAccountName; got != credentialBrokerAccountName(gw.Name) {
		t.Errorf("service account = %q", got)
	}
	if len(d.Spec.Template.Spec.Volumes) != 0 {
		t.Errorf("a gateway with nothing to lease carries no broker token: %+v", d.Spec.Template.Spec.Volumes)
	}
	if err := r.Get(ctx, types.NamespacedName{Namespace: callersNS, Name: credentialBrokerAccountName(gw.Name)}, &corev1.ServiceAccount{}); err != nil {
		t.Errorf("the account was not made: %v", err)
	}
}

func TestAnAgentOfANamespaceWithAGatewayCarriesTheGatewayToken(t *testing.T) {
	scheme := agentReconcileScheme(t)
	gw := &kubemootv1alpha1.MCPGateway{ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: callersNS}}
	r := &AgentReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(gw).Build(), Scheme: scheme,
		ConfigCache: NewConfigCache()}
	agent := callersAgent("reader", nil)
	env := r.agentGatewayEnvVars(context.Background(), agent)
	if !slices.ContainsFunc(env, func(e corev1.EnvVar) bool {
		return e.Name == envToolGatewayTokenFile && e.Value == toolGatewayTokenFile
	}) {
		t.Errorf("the runtime is not told where its token is: %+v", env)
	}
	volume, mount := toolGatewayTokenWiring()
	source := volume.Projected.Sources[0].ServiceAccountToken
	if source.Audience != gatewayAudience || mount.MountPath+"/"+source.Path != toolGatewayTokenFile || !mount.ReadOnly {
		t.Errorf("wiring = %+v %+v", source, mount)
	}
}

func TestAnAgentOfANamespaceWithNoGatewayIsGivenNoToken(t *testing.T) {
	scheme := agentReconcileScheme(t)
	r := &AgentReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).Build(), Scheme: scheme, ConfigCache: NewConfigCache()}
	if env := r.agentGatewayEnvVars(context.Background(), callersAgent("reader", nil)); len(env) != 0 {
		t.Errorf("env = %+v", env)
	}
}

func TestConcurrentPushesRenderTheSameBody(t *testing.T) {
	rec := &pushes{}
	r := callersReconciler(t, rec, callersAgent("a", nil), callersAgent("b", func(a *kubemootv1alpha1.Agent) {
		a.Spec.EnabledTools = []string{toolSearch}
	}))
	gw := adminTestGatewayIn()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := r.syncCallerRegistry(context.Background(), gw); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	for _, body := range rec.bodies {
		if body != rec.bodies[0] {
			t.Fatalf("the same state rendered two bodies:\n%s\n%s", rec.bodies[0], body)
		}
	}
}
