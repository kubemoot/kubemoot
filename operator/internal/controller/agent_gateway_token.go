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
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/gateway"
)

const (
	// toolGatewayTokenDir and toolGatewayTokenName are where an agent finds the token it presents to
	// the tool gateway: a projected ServiceAccount token for the gateway's audience, which cannot be
	// replayed against the API server or any other service.
	toolGatewayTokenDir  = "/var/run/secrets/kubemoot-mcp-gateway"
	toolGatewayTokenName = "token"
	toolGatewayTokenFile = toolGatewayTokenDir + "/" + toolGatewayTokenName
	// toolGatewayTokenVolume is the projected volume of the token.
	toolGatewayTokenVolume = "mcp-gateway-token"
	// toolGatewayTokenSeconds is the token's lifetime; the kubelet renews it and a client reads the file again.
	toolGatewayTokenSeconds = int64(3600)
	// envToolGatewayTokenFile names the token file for the agent runtime.
	envToolGatewayTokenFile = "KUBEMOOT_GATEWAY_TOKEN_FILE"
	// envToolGatewayViaProxy tells the agent runtime that the endpoint is the tool gateway product's
	// proxy, which it speaks MCP to; without it the runtime calls the gateway's REST routes.
	envToolGatewayViaProxy = "KUBEMOOT_GATEWAY_VIA_PROXY"
)

// toolGatewayTokenWiring is the volume and mount that give an agent the token it presents to the tool gateway.
func toolGatewayTokenWiring() (corev1.Volume, corev1.VolumeMount) {
	seconds := toolGatewayTokenSeconds
	return corev1.Volume{
			Name: toolGatewayTokenVolume,
			VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{
				Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{
					Audience: gateway.Audience, ExpirationSeconds: &seconds, Path: toolGatewayTokenName,
				}}},
			}},
		},
		corev1.VolumeMount{Name: toolGatewayTokenVolume, MountPath: toolGatewayTokenDir, ReadOnly: true}
}

// toolRoute is how an agent of a namespace reaches its tools: the address it calls, whether a
// Kubemoot gateway answers there (which the agent presents its token to), whether that is through the
// tool gateway product's proxy and, if so, the labels of the proxy's pods.
type toolRoute struct {
	endpoint    string
	kubemoot    bool
	viaProxy    bool
	proxyLabels map[string]string
}

// toolRouteOf is the route to the namespace's tools. Without tool authorization, or until the
// proxy's objects are applied (ToolAuthzReady is True), it is the first gateway of the namespace as
// it always was. Once they are, it is the proxy in front of the namespace's first Kubemoot gateway
// (the one the proxy was rendered for: another implementation's gateway has no proxy, whatever its
// name sorts to). ok is false when the namespace has no gateway.
func (r *AgentReconciler) toolRouteOf(ctx context.Context, namespace string) (toolRoute, bool) {
	list := &kubemootv1alpha1.MCPGatewayList{}
	if err := r.List(ctx, list, client.InNamespace(namespace)); err != nil {
		logf.FromContext(ctx).V(1).Info("list MCPGateways failed; agent will run without gateway wiring",
			"namespace", namespace, "err", err)
		return toolRoute{}, false
	}
	return r.routeAmong(list.Items, namespace)
}

func (r *AgentReconciler) routeAmong(items []kubemootv1alpha1.MCPGateway, namespace string) (toolRoute, bool) {
	return routeAmong(r.ToolAuthz, items, namespace)
}

// routeAmong is where the pods of a namespace with these gateways reach their tools.
func routeAmong(authz *ToolAuthz, items []kubemootv1alpha1.MCPGateway, namespace string) (toolRoute, bool) {
	if own := selectToolGateway(items); own != nil && toolAuthzActive(authz, own) {
		in := gateway.Input{Name: own.Name, Namespace: namespace, Port: gatewayToolPort(own)}
		host := authz.Renderer.ServiceName(in)
		return toolRoute{
			endpoint:    fmt.Sprintf("http://%s.%s:%d", host, namespace, in.Port),
			kubemoot:    true,
			viaProxy:    true,
			proxyLabels: authz.Renderer.ProxySelector(in),
		}, true
	}
	gw := selectCrewGateway(items)
	if gw == nil {
		return toolRoute{}, false
	}
	return toolRoute{endpoint: fmt.Sprintf("http://%s.%s:%d", gw.Name, namespace, gatewayToolPort(gw)),
		kubemoot: isKubemootGateway(gw)}, true
}

// selectToolGateway picks the namespace's tool gateway from its MCPGateways: the first Kubemoot
// gateway by name, skipping a terminating one. The tool gateway product fronts only these.
func selectToolGateway(items []kubemootv1alpha1.MCPGateway) *kubemootv1alpha1.MCPGateway {
	own := kubemootGatewaysOf(items)
	copies := make([]kubemootv1alpha1.MCPGateway, len(own))
	for i := range own {
		copies[i] = *own[i]
	}
	return selectCrewGateway(copies)
}

// toolTokenWanted reports whether an agent is given the tool gateway's token: its tools come from a
// Kubemoot gateway, directly or through the proxy, and every request there needs it.
func (r *AgentReconciler) toolTokenWanted(ctx context.Context, agent *kubemootv1alpha1.Agent) bool {
	route, ok := r.toolRouteOf(ctx, agent.Namespace)
	return ok && route.kubemoot
}
