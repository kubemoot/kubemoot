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

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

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

// A gateway's pods run as an account of their own, named for the gateway and made by the operator
// with no RBAC, so a crew that admits the gateway as an asker names that account and no other pod's.
func TestGatewayRunsAsItsOwnServiceAccountWithoutRBAC(t *testing.T) {
	gateway := &kubemootv1alpha1.MCPGateway{ObjectMeta: metav1.ObjectMeta{Name: "pilot-gateway", Namespace: "pilot-ns", UID: "u1"}}
	cli := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).Build()
	r := &MCPGatewayReconciler{Client: cli, Scheme: gatewayScheme(t), ConfigCache: NewConfigCache()}

	if got := r.buildDeployment(gateway).Spec.Template.Spec.ServiceAccountName; got != "pilot-gateway" {
		t.Errorf("ServiceAccountName = %q, want the gateway's name", got)
	}
	for i := 0; i < 2; i++ { // twice: the account is made once and kept
		if err := r.ensureGatewayAccount(context.Background(), gateway); err != nil {
			t.Fatal(err)
		}
	}
	sa := &corev1.ServiceAccount{}
	if err := cli.Get(context.Background(), types.NamespacedName{Namespace: "pilot-ns", Name: "pilot-gateway"}, sa); err != nil {
		t.Fatal(err)
	}
	if !metav1.IsControlledBy(sa, gateway) {
		t.Error("the account is not owned by the gateway, so it would outlive it")
	}
}
