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
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/gateway"
)

func tokenReconciler(t *testing.T, authz *ToolAuthz, withGateway bool) *AgentReconciler {
	t.Helper()
	var gws []*kubemootv1alpha1.MCPGateway
	if withGateway {
		gws = append(gws, readyGateway("gw", kubemootv1alpha1.ImplementationKubemoot, metav1.ConditionTrue))
	}
	return tokenReconcilerWith(t, authz, gws...)
}

// readyGateway is an MCPGateway of the namespace with the given ToolAuthzReady status ("" for none).
func readyGateway(name string, impl kubemootv1alpha1.MCPGatewayImplementation, ready metav1.ConditionStatus) *kubemootv1alpha1.MCPGateway {
	gw := &kubemootv1alpha1.MCPGateway{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: authzNS},
		Spec: kubemootv1alpha1.MCPGatewaySpec{Port: 8080, Implementation: impl}}
	if ready != "" {
		gw.Status.Conditions = []metav1.Condition{{Type: ConditionToolAuthzReady, Status: ready, Reason: reasonToolAuthzApplied}}
	}
	return gw
}

func tokenReconcilerWith(t *testing.T, authz *ToolAuthz, gws ...*kubemootv1alpha1.MCPGateway) *AgentReconciler {
	t.Helper()
	scheme := gatewayScheme(t)
	b := fake.NewClientBuilder().WithScheme(scheme)
	for _, gw := range gws {
		b = b.WithObjects(gw)
	}
	return &AgentReconciler{Client: b.Build(), Scheme: scheme, ConfigCache: NewConfigCache(), ToolAuthz: authz}
}

func TestAnAgentKeepsTheDirectGatewayUntilToolAuthzIsReady(t *testing.T) {
	on := &ToolAuthz{Renderer: &stubRenderer{}, Issuer: authzIssuer}
	for name, ready := range map[string]metav1.ConditionStatus{"no condition yet": "", "not ready": metav1.ConditionFalse} {
		t.Run(name, func(t *testing.T) {
			r := tokenReconcilerWith(t, on, readyGateway("gw", kubemootv1alpha1.ImplementationKubemoot, ready))
			route, ok := r.toolRouteOf(context.Background(), authzNS)
			if !ok || route.viaProxy || route.endpoint != "http://gw."+authzNS+":8080" {
				t.Errorf("route = %+v ok=%v, want the gateway itself", route, ok)
			}
			if r.toolTokenWanted(context.Background(), authzAgent("a1", nil, nil)) {
				t.Error("a token is given before the proxy is applied")
			}
			dest, _ := r.toolGatewayDest(context.Background(), authzNS)
			if dest.PodLabels[labelComponent] != componentMCPGateway {
				t.Errorf("egress dest = %+v, want the gateway's pods", dest)
			}
		})
	}
}

func TestAReadyKubemootGatewayIsChosenOverAnotherImplementationThatSortsFirst(t *testing.T) {
	on := &ToolAuthz{Renderer: &stubRenderer{}, Issuer: authzIssuer}
	r := tokenReconcilerWith(t, on,
		readyGateway("a-forge", kubemootv1alpha1.ImplementationContextForge, ""),
		readyGateway("z-kubemoot", kubemootv1alpha1.ImplementationKubemoot, metav1.ConditionTrue))
	route, ok := r.toolRouteOf(context.Background(), authzNS)
	if !ok || !route.viaProxy || route.endpoint != "http://z-kubemoot-proxy."+authzNS+":8080" {
		t.Errorf("route = %+v ok=%v, want the proxy of the Kubemoot gateway", route, ok)
	}
	if !r.toolTokenWanted(context.Background(), authzAgent("a1", nil, nil)) {
		t.Error("no token for the agent of a namespace whose Kubemoot gateway is behind the proxy")
	}
	dest, ok := r.toolGatewayDest(context.Background(), authzNS)
	if !ok || dest.PodLabels["kubemoot.ai/tool-proxy"] != "z-kubemoot" || dest.PodLabels[labelComponent] != "" {
		t.Errorf("egress dest = %+v, want only the proxy's pods", dest)
	}
}

func TestANamespaceWhoseOnlyGatewayIsAnotherImplementationStaysDirect(t *testing.T) {
	on := &ToolAuthz{Renderer: &stubRenderer{}, Issuer: authzIssuer}
	r := tokenReconcilerWith(t, on, readyGateway("a-forge", kubemootv1alpha1.ImplementationContextForge, metav1.ConditionTrue))
	route, ok := r.toolRouteOf(context.Background(), authzNS)
	if !ok || route.viaProxy || route.endpoint != "http://a-forge."+authzNS+":8080" {
		t.Errorf("route = %+v ok=%v, want the gateway itself", route, ok)
	}
}

func TestTheTokenIsProjectedForTheGatewaysAudienceOnly(t *testing.T) {
	volume, mount := toolGatewayTokenWiring()
	src := volume.Projected.Sources
	if len(src) != 1 || src[0].ServiceAccountToken == nil || src[0].ServiceAccountToken.Audience != gateway.Audience {
		t.Fatalf("sources = %+v", src)
	}
	if *src[0].ServiceAccountToken.ExpirationSeconds < 600 {
		t.Errorf("a token that lives under 10 minutes cannot be projected: %d", *src[0].ServiceAccountToken.ExpirationSeconds)
	}
	if mount.MountPath != toolGatewayTokenDir || !mount.ReadOnly || mount.Name != volume.Name {
		t.Errorf("mount = %+v", mount)
	}
	if toolGatewayTokenFile != toolGatewayTokenDir+"/"+src[0].ServiceAccountToken.Path {
		t.Errorf("the file %s is not where the token is projected", toolGatewayTokenFile)
	}
}

func TestAnAgentIsGivenTheTokenOnlyWhenAuthzIsOnAndTheNamespaceHasAGateway(t *testing.T) {
	on := &ToolAuthz{Renderer: &stubRenderer{}, Issuer: authzIssuer}
	agent := authzAgent("a1", nil, nil)
	cases := map[string]struct {
		authz   *ToolAuthz
		gateway bool
		want    bool
	}{
		"on with a gateway":          {on, true, true},
		"on without a gateway":       {on, false, false},
		"off with a gateway":         {nil, true, false},
		"no renderer with a gateway": {&ToolAuthz{}, true, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := tokenReconciler(t, tc.authz, tc.gateway)
			if got := r.toolTokenWanted(context.Background(), agent); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTheEnvNamesTheTokenFileOnlyWhenAuthzIsOn(t *testing.T) {
	agent := authzAgent("a1", nil, nil)
	has := func(r *AgentReconciler) bool {
		for _, e := range r.agentGatewayEnvVars(context.Background(), agent) {
			if e.Name == envToolGatewayTokenFile && e.Value == toolGatewayTokenFile {
				return true
			}
		}
		return false
	}
	if !has(tokenReconciler(t, &ToolAuthz{Renderer: &stubRenderer{}}, true)) {
		t.Error("the token file is not named with authorization on")
	}
	if has(tokenReconciler(t, nil, true)) {
		t.Error("the token file is named with authorization off")
	}
}

func agentGatewayEnvOf(t *testing.T, authz *ToolAuthz) map[string]string {
	t.Helper()
	r := tokenReconciler(t, authz, true)
	out := map[string]string{}
	for _, e := range r.agentGatewayEnvVars(context.Background(), authzAgent("a1", nil, nil)) {
		out[e.Name] = e.Value
	}
	return out
}

func TestWithAuthzOnAnAgentCallsTheProxyAndHoldsTheTokenFile(t *testing.T) {
	env := agentGatewayEnvOf(t, &ToolAuthz{Renderer: &stubRenderer{}, Issuer: authzIssuer})
	if env["KUBEMOOT_GATEWAY_ENDPOINT"] != "http://gw-proxy."+authzNS+":8080" {
		t.Errorf("endpoint = %q, want the proxy's Service", env["KUBEMOOT_GATEWAY_ENDPOINT"])
	}
	if env[envToolGatewayTokenFile] != toolGatewayTokenFile {
		t.Errorf("token file = %q", env[envToolGatewayTokenFile])
	}
}

func TestWithAuthzOffAnAgentCallsTheGatewayAsToday(t *testing.T) {
	env := agentGatewayEnvOf(t, nil)
	if env["KUBEMOOT_GATEWAY_ENDPOINT"] != "http://gw."+authzNS+":8080" {
		t.Errorf("endpoint = %q", env["KUBEMOOT_GATEWAY_ENDPOINT"])
	}
	if _, ok := env[envToolGatewayTokenFile]; ok {
		t.Error("a token file is named with no tool authorization")
	}
}

func TestTheContractNamesTheSameEndpointAsTheEnvironment(t *testing.T) {
	for name, authz := range map[string]*ToolAuthz{
		"on":  {Renderer: &stubRenderer{}, Issuer: authzIssuer},
		"off": nil,
	} {
		r := tokenReconciler(t, authz, true)
		want := agentGatewayEnvOf(t, authz)["KUBEMOOT_GATEWAY_ENDPOINT"]
		route, ok := r.toolRouteOf(context.Background(), authzNS)
		if !ok || route.endpoint != want {
			t.Errorf("%s: contract endpoint %q, environment %q", name, route.endpoint, want)
		}
	}
}
