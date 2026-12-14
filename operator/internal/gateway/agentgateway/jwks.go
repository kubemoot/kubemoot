/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package agentgateway

import (
	"strconv"

	"github.com/kubemoot/kubemoot/operator/internal/gateway"
)

// JWKSClusterRoleBindingName names the cluster-scoped binding of one gateway's JWKS proxy. It
// carries the namespace because a binding has none.
func JWKSClusterRoleBindingName(in gateway.Input) string {
	return bounded("kubemoot-jwks-" + in.Namespace + "-" + in.Name)
}

// jwksObjects are the proxy that lets the gateway read the cluster's signing keys. The keys are
// served by the API server to a caller with a credential only, and the gateway fetches them
// without one, so a ServiceAccount bound to the discovery role runs `kubectl proxy`, which adds the
// credential, and rejects every path but /openid/. Only the proxy's pods may reach it.
func (r *Renderer) jwksObjects(in gateway.Input) []gateway.Object {
	name := JWKSName(in.Name)
	labels := map[string]string{"app.kubernetes.io/name": name, "app.kubernetes.io/component": "tool-jwks"}
	sa := object(serviceAccountGVK, in.Namespace, name, labels, nil)
	sa.Object["automountServiceAccountToken"] = true
	binding := object(clusterRoleBindingGVK, "", JWKSClusterRoleBindingName(in), labels, nil)
	binding.Object["roleRef"] = map[string]any{"apiGroup": "rbac.authorization.k8s.io", kindKey: "ClusterRole", nameKey: DiscoveryRole}
	binding.Object["subjects"] = []any{map[string]any{kindKey: "ServiceAccount", nameKey: name, "namespace": in.Namespace}}
	port := int64(JWKSPort)
	deployment := object(deploymentGVK, in.Namespace, name, labels, map[string]any{
		"replicas": int64(1),
		"selector": map[string]any{"matchLabels": toAny(map[string]string{"app.kubernetes.io/name": name})},
		"template": map[string]any{
			"metadata": map[string]any{"labels": toAny(labels)},
			"spec": map[string]any{
				"serviceAccountName": name,
				"securityContext":    map[string]any{"runAsNonRoot": true, "runAsUser": int64(65532), "seccompProfile": map[string]any{"type": "RuntimeDefault"}},
				"containers": []any{map[string]any{
					nameKey: "proxy",
					"image": r.cfg.JWKSProxyImage,
					"args": []any{"proxy", "--address=0.0.0.0", "--port=" + strconv.Itoa(int(JWKSPort)),
						"--accept-hosts=.*", "--reject-paths=^/api/|^/apis/", "--accept-paths=^/openid/"},
					"ports": []any{map[string]any{"containerPort": port}},
					"resources": map[string]any{
						"requests": map[string]any{"cpu": "10m", "memory": "32Mi"},
						"limits":   map[string]any{"cpu": "100m", "memory": "64Mi"},
					},
					"securityContext": map[string]any{
						"allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true,
						"capabilities": map[string]any{"drop": []any{"ALL"}},
					},
					"env":            []any{map[string]any{nameKey: "HOME", "value": "/tmp"}},
					"volumeMounts":   []any{map[string]any{nameKey: "tmp", "mountPath": "/tmp"}},
					"readinessProbe": map[string]any{"tcpSocket": map[string]any{"port": port}},
				}},
				"volumes": []any{map[string]any{nameKey: "tmp", "emptyDir": map[string]any{}}},
			},
		},
	})
	service := object(serviceGVK, in.Namespace, name, labels, map[string]any{
		"selector": toAny(map[string]string{"app.kubernetes.io/name": name}),
		"ports":    []any{map[string]any{"port": port, "targetPort": port}},
	})
	policy := object(netpolGVK, in.Namespace, name, labels, map[string]any{
		"podSelector": map[string]any{"matchLabels": toAny(map[string]string{"app.kubernetes.io/name": name})},
		"policyTypes": []any{"Ingress"},
		"ingress": []any{map[string]any{
			"from":  []any{map[string]any{"podSelector": map[string]any{"matchLabels": toAny(map[string]string{ProxyLabel: in.Name})}}},
			"ports": []any{map[string]any{"protocol": "TCP", "port": port}},
		}},
	})
	return []gateway.Object{sa, binding, deployment, service, policy}
}
