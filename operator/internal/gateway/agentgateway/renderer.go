/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package agentgateway is the one place that names agentgateway's API group and kinds. It renders a
// gateway.Input as a Gateway API Gateway and HTTPRoute, one AgentgatewayBackend (the Kubemoot
// gateway, the one MCP server every call is routed to), one AgentgatewayPolicy that checks the
// callers' ServiceAccount tokens and tells the backend who called, and one that allows each caller
// only its tools, plus the small proxy that lets the gateway read the cluster's signing keys.
// Everything is built as unstructured objects, so the operator takes no dependency on
// agentgateway's Go module and a change of its API is a change to this package alone.
package agentgateway

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/kubemoot/kubemoot/operator/internal/gateway"
)

// The operator creates, updates and deletes the product's objects, and no other code names them.
// +kubebuilder:rbac:groups=agentgateway.dev,resources=agentgatewaybackends;agentgatewaypolicies,verbs=get;list;watch;create;update;patch;delete

const (
	// Group and Version are agentgateway's API; its resources are v1alpha1 and the chart pins v1.8.x.
	Group   = "agentgateway.dev"
	Version = "v1alpha1"
	// GatewayClassName is the class agentgateway's controller serves.
	GatewayClassName = "agentgateway"
	// mcpPath is where the proxy serves MCP and where the backend is reached unless it says otherwise.
	mcpPath = "/mcp"
	// RoutePath is the path prefix the proxy routes to the backend.
	RoutePath = mcpPath
	// PersonToolsPath is the REST route that lists one person's tools. It is no MCP request, so the
	// proxy passes it to the backend's Service after the same token check.
	PersonToolsPath = "/tools/for-caller"

	// JWKSPort is the port the JWKS proxy serves on and JWKSPath the document the gateway reads.
	JWKSPort = int32(8001)
	jwksPath = "openid/v1/jwks"

	// DiscoveryRole is the ClusterRole the JWKS proxy is bound to; it reads only the discovery documents.
	DiscoveryRole = "system:service-account-issuer-discovery"

	// componentKey and componentVal are the component label of the proxy's pods. The proxy has its
	// own component, not the Java gateway's: the policies that admit the Java gateway's pods to the
	// MCP servers and to the credential lease port must not admit the proxy.
	componentKey = "app.kubernetes.io/component"
	componentVal = "tool-proxy"
	// namespaceNameLabel names a namespace, and controllerLabel and controllerLabelValue mark the pods of
	// agentgateway's controller (the labels its chart gives them).
	namespaceNameLabel   = "kubernetes.io/metadata.name"
	controllerLabel      = "app.kubernetes.io/name"
	controllerLabelValue = "agentgateway"
	// ProxyLabel marks the pods of the agentgateway proxy that serves one MCPGateway.
	ProxyLabel = "kubemoot.ai/tool-proxy"
	// RuleDenyAll is the rule of a backend nobody may call: no caller, no tool.
	RuleDenyAll = "false"

	// keyPort, keyPolicyTypes, keyFrom, keyIngress and policyIngress are the field names and value
	// of the NetworkPolicies and ports the renderer writes.
	keyPort        = "port"
	keyPolicyTypes = "policyTypes"
	keyFrom        = "from"
	keyIngress     = "ingress"
	policyIngress  = "Ingress"

	groupGatewayAPI = "gateway.networking.k8s.io"
	kindBackend     = "AgentgatewayBackend"
	keyProtocol     = "protocol"
	keyMatchLabels  = "matchLabels"
	keyGroup        = "group"
	keyTargetRefs   = "targetRefs"
	keyPodSelector  = "podSelector"
	keyPorts        = "ports"
	labelName       = "app.kubernetes.io/name"
	kindKey         = "kind"
	specKey         = "spec"
	nameKey         = "name"
	valueKey        = "value"
)

// Config is what the renderer is given at start.
type Config struct {
	// JWKSProxyImage is the image of the JWKS proxy, pinned by digest.
	JWKSProxyImage string
	// ControllerNamespace is where agentgateway's controller runs. The controller, not the proxy, fetches the
	// signing keys from the JWKS proxy, so the JWKS proxy's NetworkPolicy admits its pods. Empty admits the
	// proxy pods only, which a cluster that enforces NetworkPolicy leaves without keys.
	ControllerNamespace string
}

// Renderer is the agentgateway implementation of gateway.Renderer.
type Renderer struct {
	cfg Config
}

// New returns a renderer. An empty proxy image is an error at render time, never a default.
func New(cfg Config) *Renderer { return &Renderer{cfg: cfg} }

// Name implements gateway.Renderer.
func (*Renderer) Name() string { return "agentgateway" }

// Kinds implements gateway.Renderer.
func (*Renderer) Kinds() []schema.GroupVersionKind {
	return []schema.GroupVersionKind{
		gatewayGVK, routeGVK, backendGVK, policyGVK,
		serviceAccountGVK, deploymentGVK, serviceGVK, netpolGVK, clusterRoleBindingGVK,
	}
}

var (
	gatewayGVK            = schema.GroupVersionKind{Group: groupGatewayAPI, Version: "v1", Kind: "Gateway"}
	routeGVK              = schema.GroupVersionKind{Group: groupGatewayAPI, Version: "v1", Kind: "HTTPRoute"}
	backendGVK            = schema.GroupVersionKind{Group: Group, Version: Version, Kind: kindBackend}
	policyGVK             = schema.GroupVersionKind{Group: Group, Version: Version, Kind: "AgentgatewayPolicy"}
	serviceAccountGVK     = schema.GroupVersionKind{Version: "v1", Kind: "ServiceAccount"}
	serviceGVK            = schema.GroupVersionKind{Version: "v1", Kind: "Service"}
	deploymentGVK         = schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}
	netpolGVK             = schema.GroupVersionKind{Group: "networking.k8s.io", Version: "v1", Kind: "NetworkPolicy"}
	clusterRoleBindingGVK = schema.GroupVersionKind{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "ClusterRoleBinding"}
)

// GatewayName is the name of the Gateway rendered for an MCPGateway, which is also the name of
// the Service in front of the proxy: the host agents call.
func GatewayName(gatewayName string) string { return bounded(gatewayName + "-tools") }

// Render implements gateway.Renderer.
func (r *Renderer) Render(in gateway.Input) ([]gateway.Object, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	if r.cfg.JWKSProxyImage == "" {
		return nil, fmt.Errorf("no JWKS proxy image is configured")
	}
	jwks := r.jwksObjects(in)
	out := make([]gateway.Object, 0, 7+len(jwks))
	out = append(out, newGateway(in), newRoute(in), newJWTPolicy(in), newProxyIngress(in), newBackend(in), newAuthzPolicy(in))
	if in.Backend.Service != "" {
		out = append(out, newServiceTokenPolicy(in))
	}
	return append(out, jwks...), nil
}

// ServiceName implements gateway.Renderer.
func (*Renderer) ServiceName(in gateway.Input) string { return GatewayName(in.Name) }

// ProxySelector implements gateway.Renderer.
func (*Renderer) ProxySelector(in gateway.Input) map[string]string {
	return map[string]string{ProxyLabel: in.Name}
}

// bounded keeps a generated name a valid DNS label: past 63 characters it truncates and adds a hash.
func bounded(name string) string {
	const maxLen = 63
	if len(name) <= maxLen {
		return name
	}
	return name[:54] + "-" + fmt.Sprintf("%08x", fnv32(name))
}

func fnv32(s string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}

func object(gvk schema.GroupVersionKind, namespace, name string, labels map[string]string, spec map[string]any) gateway.Object {
	u := &unstructured.Unstructured{Object: map[string]any{}}
	u.SetGroupVersionKind(gvk)
	u.SetName(name)
	u.SetNamespace(namespace)
	if len(labels) > 0 {
		u.SetLabels(labels)
	}
	if spec != nil {
		u.Object[specKey] = spec
	}
	return u
}

func proxyLabels(in gateway.Input) map[string]string {
	return map[string]string{componentKey: componentVal, ProxyLabel: in.Name}
}

func newGateway(in gateway.Input) gateway.Object {
	return object(gatewayGVK, in.Namespace, GatewayName(in.Name), nil, map[string]any{
		"gatewayClassName": GatewayClassName,
		"infrastructure":   map[string]any{"labels": toAny(proxyLabels(in))},
		"listeners": []any{map[string]any{
			nameKey: "http", keyPort: int64(in.Port), keyProtocol: "HTTP",
			"allowedRoutes": map[string]any{"namespaces": map[string]any{keyFrom: "Same"}},
		}},
	})
}

// newProxyIngress admits the pods of the gateway's own namespace, the crew's agents, to the proxy.
// The crew namespace's baseline policy refuses every other caller, and its allow for the namespace's
// pods leaves out tool gateways, so without this policy no agent reaches the proxy where network
// policies are enforced, in demo and in production alike. No port is named: the proxy's pod
// port is the product's to choose, and only pods of the namespace are admitted.
func newProxyIngress(in gateway.Input) gateway.Object {
	return object(netpolGVK, in.Namespace, bounded(in.Name+"-tools-ingress"), nil, map[string]any{
		keyPodSelector: map[string]any{keyMatchLabels: toAny(map[string]string{ProxyLabel: in.Name})},
		keyPolicyTypes: []any{policyIngress},
		keyIngress:     []any{map[string]any{keyFrom: []any{map[string]any{keyPodSelector: map[string]any{}}}}},
	})
}

func toAny(m map[string]string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func newRoute(in gateway.Input) gateway.Object {
	rules := []any{map[string]any{
		"matches":     []any{map[string]any{"path": map[string]any{"type": "PathPrefix", valueKey: RoutePath}}},
		"backendRefs": []any{map[string]any{keyGroup: Group, kindKey: kindBackend, nameKey: backendName(in)}},
	}}
	if in.Backend.Service != "" {
		rules = append(rules, map[string]any{
			"matches":     []any{map[string]any{"path": map[string]any{"type": "Exact", valueKey: PersonToolsPath}}},
			"backendRefs": []any{map[string]any{nameKey: in.Backend.Service, keyPort: int64(in.Backend.Port)}},
		})
	}
	return object(routeGVK, in.Namespace, GatewayName(in.Name), nil, map[string]any{
		"parentRefs": []any{map[string]any{nameKey: GatewayName(in.Name)}},
		"rules":      rules,
	})
}

func backendName(in gateway.Input) string { return bounded(in.Name + "-mcp") }

// newBackend is the one MCP backend: the Kubemoot gateway, which combines the servers. It is
// reached over the transport the gateway serves: Streamable HTTP, or SSE for a Backend that
// only speaks that.
func newBackend(in gateway.Input) gateway.Object {
	static := map[string]any{"host": in.Backend.Host, keyPort: int64(in.Backend.Port),
		keyProtocol: protocolOf(in.Backend), "path": pathOf(in.Backend)}
	return object(backendGVK, in.Namespace, backendName(in), nil, map[string]any{
		"mcp": map[string]any{"targets": []any{map[string]any{nameKey: "mcp-gateway", "static": static}}},
	})
}

func protocolOf(b gateway.Backend) string {
	if b.Transport == gateway.TransportSSE {
		return gateway.TransportSSE
	}
	return gateway.TransportStreamableHTTP
}

func pathOf(b gateway.Backend) string {
	if b.Path == "" {
		return mcpPath
	}
	return b.Path
}

func targetBackend(in gateway.Input) []any {
	return []any{map[string]any{keyGroup: Group, kindKey: kindBackend, nameKey: backendName(in)}}
}

// newJWTPolicy checks every call's token on the Gateway: Strict refuses a call with no token, a
// token of another audience or issuer, a bad signature and an expired token. It then sets the
// caller header from the verified subject, replacing what the client sent, so the backend learns
// who is calling from the one party it trusts.
func newJWTPolicy(in gateway.Input) gateway.Object {
	return object(policyGVK, in.Namespace, bounded(in.Name+"-authn"), nil, map[string]any{
		keyTargetRefs: []any{map[string]any{keyGroup: groupGatewayAPI, kindKey: "Gateway", nameKey: GatewayName(in.Name)}},
		"traffic": map[string]any{"transformation": map[string]any{"request": map[string]any{
			"set": []any{map[string]any{nameKey: gateway.CallerHeader, valueKey: "jwt.sub"}},
		}}, "jwtAuthentication": map[string]any{
			"mode": "Strict",
			"providers": []any{map[string]any{
				"issuer":    in.Issuer,
				"audiences": []any{gateway.Audience},
				"jwks": map[string]any{"remote": map[string]any{
					"backendRef": map[string]any{nameKey: JWKSName(in.Name), keyPort: int64(JWKSPort)},
					"jwksPath":   jwksPath,
				}},
			}},
		}},
	})
}

// JWKSName is the name of the JWKS proxy's Deployment, Service and ServiceAccount.
func JWKSName(gatewayName string) string { return bounded(gatewayName + "-jwks") }

// passthroughAuth puts the caller's token, which the JWT check removes, back on the request to the
// backend: the Kubemoot gateway verifies it itself on every request.
func passthroughAuth() map[string]any {
	return map[string]any{"passthrough": map[string]any{}}
}

// newServiceTokenPolicy passes the caller's token on to the backend's Service, where the REST route
// that lists one person's tools goes.
func newServiceTokenPolicy(in gateway.Input) gateway.Object {
	return object(policyGVK, in.Namespace, bounded(in.Name+"-token"), nil, map[string]any{
		keyTargetRefs: []any{map[string]any{keyGroup: "", kindKey: "Service", nameKey: in.Backend.Service}},
		"backend":     map[string]any{"auth": passthroughAuth()},
	})
}

// newAuthzPolicy allows each caller its tools on the backend. A call outside the rules is refused
// and a tool listing shows only the tools the caller may call. A backend with no rule allows nothing.
func newAuthzPolicy(in gateway.Input) gateway.Object {
	return object(policyGVK, in.Namespace, bounded(backendName(in)+"-authz"), nil, map[string]any{
		keyTargetRefs: targetBackend(in),
		"backend": map[string]any{"auth": passthroughAuth(), "mcp": map[string]any{"authorization": map[string]any{
			"action": "Allow",
			"policy": map[string]any{"matchExpressions": toAnySlice(Expressions(in))},
		}}},
	})
}

func toAnySlice(in []string) []any {
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}

// Expressions are the CEL rules of the backend, one for each caller that may use a tool, sorted so
// the same input always gives the same text. The names are those the backend lists: a tool's own name,
// or server__tool where two servers share it. No rule at all is the one rule that matches nothing.
func Expressions(in gateway.Input) []string {
	out := make([]string, 0, len(in.Callers))
	for _, c := range in.Callers {
		if expr, ok := callerExpression(c.Subject(), in.AllowedNames(c)); ok {
			out = append(out, expr)
		}
	}
	sort.Strings(out)
	out = slices.Compact(out)
	if len(out) == 0 {
		return []string{RuleDenyAll}
	}
	return out
}

func callerExpression(subject string, names []string) (string, bool) {
	who := "jwt.sub == " + quote(subject)
	switch len(names) {
	case 0:
		return "", false
	case 1:
		return who + " && mcp.tool.name == " + quote(names[0]), true
	}
	return who + " && mcp.tool.name in [" + strings.Join(quoteAll(names), ", ") + "]", true
}

// quote writes a CEL string literal. Subjects and tool names are validated to hold no character
// that needs escaping, so the quoted text is the value.
func quote(s string) string { return `"` + s + `"` }

func quoteAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = quote(s)
	}
	return out
}
