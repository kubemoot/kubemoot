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

	corev1 "k8s.io/api/core/v1"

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

// toolTokenWanted reports whether an agent is given the tool gateway's token: tool authorization is
// on and the agent's namespace has a gateway.
func (r *AgentReconciler) toolTokenWanted(ctx context.Context, agent *kubemootv1alpha1.Agent) bool {
	if !r.ToolAuthz.Enabled() {
		return false
	}
	_, _, ok := r.findCrewGateway(ctx, agent.Namespace)
	return ok
}
