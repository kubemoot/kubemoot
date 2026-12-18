/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	corev1 "k8s.io/api/core/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The settings of the gateway's on-demand discovery, read by the gateway's Spring properties
// mcp.gateway.metatools.discovery.*. Discovery runs inside the meta-tools, so turning it on turns them on.
const (
	envMetaToolsEnabled   = "MCP_GATEWAY_METATOOLS_ENABLED"
	envDiscoveryEnabled   = "MCP_GATEWAY_METATOOLS_DISCOVERY_ENABLED"
	envDiscoveryDoorURL   = "MCP_GATEWAY_METATOOLS_DISCOVERY_DOORURL"
	envDiscoveryCrew      = "MCP_GATEWAY_METATOOLS_DISCOVERY_CREW"
	envDiscoveryTimeoutS  = "MCP_GATEWAY_METATOOLS_DISCOVERY_TIMEOUTSECONDS"
	discoveryTimeoutValue = "300"
)

// gatewayDiscoveryEnv is the config that points the gateway's discovery at a crew: the address of the
// door of the crew's Moot and the crew's name. The gateway asks it as its own ServiceAccount, the way any
// asker does. Nothing is rendered unless discovery is enabled with a crew named.
func gatewayDiscoveryEnv(gateway *kubemootv1alpha1.MCPGateway) []corev1.EnvVar {
	meta := gateway.Spec.MetaTools
	if meta == nil || meta.Discovery == nil || !meta.Discovery.Enabled || meta.Discovery.CrewRef == nil {
		return nil
	}
	crew, err := askedCrew(meta.Discovery.CrewRef, gateway.Namespace)
	if err != nil {
		return nil
	}
	return []corev1.EnvVar{
		{Name: envMetaToolsEnabled, Value: valueTrue},
		{Name: envDiscoveryEnabled, Value: valueTrue},
		{Name: envDiscoveryDoorURL, Value: door{namespace: crew.Namespace, name: mootDoorGatewayName}.address()},
		{Name: envDiscoveryCrew, Value: crew.Name},
		{Name: envDiscoveryTimeoutS, Value: discoveryTimeoutValue},
	}
}
