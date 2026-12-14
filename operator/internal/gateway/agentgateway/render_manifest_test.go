/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package agentgateway_test

import (
	"os"
	"path/filepath"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/yaml"

	"github.com/kubemoot/kubemoot/operator/internal/gateway"
	"github.com/kubemoot/kubemoot/operator/internal/gateway/agentgateway"
	"github.com/kubemoot/kubemoot/operator/internal/netpol"
)

const (
	envRenderOut = "KUBEMOOT_RENDER_OUT"
)

// TestWriteRenderedManifests writes the render the kind test applies: the Kubemoot gateway as the one
// backend, two callers and one server, as one YAML stream, with the caller list the gateway reads and
// the NetworkPolicy that admits only the proxy to its tool port. It does nothing unless the script asks.
func TestWriteRenderedManifests(t *testing.T) {
	out := os.Getenv(envRenderOut)
	if out == "" {
		t.Skip(envRenderOut + " is not set: the kind test asks for this render")
	}
	in := e2eInput()
	if os.Getenv("KUBEMOOT_RENDER_WITHOUT") != "" {
		in.Callers = in.Callers[:1]
	}
	objs := render(t, in)
	list, err := gateway.CallerListJSON(in)
	if err != nil {
		t.Fatal(err)
	}
	objs = append(objs, callerConfigMap(in, list), toolPortPolicy(t, in))
	var doc []byte
	for _, o := range objs {
		b, err := yaml.Marshal(o.Object)
		if err != nil {
			t.Fatal(err)
		}
		doc = append(doc, []byte("---\n")...)
		doc = append(doc, b...)
	}
	if err := os.WriteFile(filepath.Clean(out), doc, 0o600); err != nil {
		t.Fatal(err)
	}
}

// e2eInput is the crew of the kind test: the gateway "crew" in the namespace agw-test fronting one server.
func e2eInput() gateway.Input {
	return gateway.Input{
		Name: "crew", Namespace: "agw-test", Port: 8080, Issuer: os.Getenv("KUBEMOOT_RENDER_ISSUER"),
		Backend: gateway.Backend{Service: "crew", Host: "crew.agw-test.svc.cluster.local", Port: 8080,
			Path: "/mcp", Transport: gateway.TransportSSE},
		MetaTools: []string{"search_tools", "load_tools"},
		Servers: []gateway.Server{{Name: "everything", Host: "everything.tools.svc.cluster.local", Port: 3001,
			Transport: gateway.TransportStreamableHTTP, Tools: []string{"echo", "get-sum", "get-env"}}},
		Callers: []gateway.Caller{
			{Namespace: "crew-a", ServiceAccount: "agent-one", Grants: []gateway.Grant{{Server: "everything",
				Rules: []gateway.ToolRule{{Names: []string{"echo", "get-sum"}}}}}},
			{Namespace: "crew-b", ServiceAccount: "agent-two", Grants: []gateway.Grant{{Server: "everything",
				Rules: []gateway.ToolRule{{Names: []string{"get-env"}}}}}},
		},
	}
}

func callerConfigMap(in gateway.Input, list []byte) gateway.Object {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": in.Name + "-callers", "namespace": in.Namespace},
		"data":     map[string]any{"callers.json": string(list)},
	}}
}

// toolPortPolicy is the NetworkPolicy of the gateway's pods: the tool port to the proxy's pods only, the
// admin port to the pod that stands in for the operator.
func toolPortPolicy(t *testing.T, in gateway.Input) gateway.Object {
	t.Helper()
	cfg := netpol.Config{OperatorNamespace: "kubemoot-system"}
	proxy := agentgateway.New(agentgateway.Config{JWKSProxyImage: proxyImage}).ProxySelector(in)
	tcp := corev1.ProtocolTCP
	admin := intstr.FromInt32(8081)
	policy := networkingv1.NetworkPolicy{
		TypeMeta:   metav1.TypeMeta{APIVersion: "networking.k8s.io/v1", Kind: "NetworkPolicy"},
		ObjectMeta: metav1.ObjectMeta{Name: in.Name + "-admin", Namespace: in.Namespace},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": in.Name}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{
				netpol.GatewayToolPort(cfg, in.Port, netpol.PodPeer(proxy)),
				{
					From: []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"role": "operator-stand-in"}}}},
					Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: &admin}},
				},
			},
		},
	}
	raw, err := yaml.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := yaml.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	return &unstructured.Unstructured{Object: obj}
}
