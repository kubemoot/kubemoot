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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func discoveryGateway(d *kubemootv1alpha1.DiscoveryConfig) *kubemootv1alpha1.MCPGateway {
	return &kubemootv1alpha1.MCPGateway{
		ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "gw-ns"},
		Spec:       kubemootv1alpha1.MCPGatewaySpec{MetaTools: &kubemootv1alpha1.MetaToolsConfig{Enabled: true, Discovery: d}},
	}
}

func envMap(env []corev1.EnvVar) map[string]string {
	out := map[string]string{}
	for _, e := range env {
		out[e.Name] = e.Value
	}
	return out
}

func TestGatewayDiscoveryEnvPointsAtTheCrewsDoor(t *testing.T) {
	gw := discoveryGateway(&kubemootv1alpha1.DiscoveryConfig{Enabled: true, CrewRef: &kubemootv1alpha1.AskedCrewRef{Name: "scout"}})
	got := envMap(gatewayDiscoveryEnv(gw))
	want := map[string]string{
		envMetaToolsEnabled: "true", envDiscoveryEnabled: "true", envDiscoveryCrew: "scout",
		envDiscoveryDoorURL: "http://moot-door.gw-ns.svc.cluster.local", envDiscoveryTimeoutS: discoveryTimeoutValue,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	gw.Spec.MetaTools.Discovery.CrewRef.Namespace = "crews"
	if got := envMap(gatewayDiscoveryEnv(gw))[envDiscoveryDoorURL]; got != "http://moot-door.crews.svc.cluster.local" {
		t.Errorf("door = %q, want the door of the crew's own namespace", got)
	}
}

func TestGatewayDiscoveryEnvIsEmptyUnlessEnabledWithACrew(t *testing.T) {
	crew := &kubemootv1alpha1.AskedCrewRef{Name: "scout"}
	for name, gw := range map[string]*kubemootv1alpha1.MCPGateway{
		"no meta tools": {},
		"no discovery":  discoveryGateway(nil),
		"disabled":      discoveryGateway(&kubemootv1alpha1.DiscoveryConfig{CrewRef: crew}),
		"no crew":       discoveryGateway(&kubemootv1alpha1.DiscoveryConfig{Enabled: true}),
	} {
		if env := gatewayDiscoveryEnv(gw); len(env) != 0 {
			t.Errorf("%s: rendered %v", name, env)
		}
	}
}
