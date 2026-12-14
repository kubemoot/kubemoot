/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package agentgateway is the one place that names agentgateway's API group and kinds. It renders a
// gateway.Input as a Gateway API Gateway and HTTPRoute, one AgentgatewayBackend per MCP server, one
// AgentgatewayPolicy that checks the callers' ServiceAccount tokens, and one that allows each
// caller only its tools, plus the small proxy that lets the gateway read the cluster's signing keys.
// Everything is built as unstructured objects, so the operator takes no dependency on
// agentgateway's Go module and a change of its API is a change to this package alone.
package agentgateway

import (
	"cmp"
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
	// mcpPath is where a server and the gateway serve streamable HTTP.
	mcpPath = "/mcp"
	// RoutePrefix is the path prefix of a server on the gateway: /mcp/<server>.
	RoutePrefix = mcpPath + "/"

	// JWKSPort is the port the JWKS proxy serves on and JWKSPath the document the gateway reads.
	JWKSPort = int32(8001)
	jwksPath = "openid/v1/jwks"

	// DiscoveryRole is the ClusterRole the JWKS proxy is bound to; it reads only the discovery documents.
	DiscoveryRole = "system:service-account-issuer-discovery"

	// ComponentLabelValue is the pod label value that makes the proxy pods match the network
	// policies that already admit the Java gateway's pods to the MCP servers and the agents to the gateway.
	componentKey = "app.kubernetes.io/component"
	componentVal = "mcp-gateway"
	// ProxyLabel marks the pods of the agentgateway proxy that serves one MCPGateway.
	ProxyLabel = "kubemoot.ai/tool-proxy"
	// RuleDenyAll is the rule of a backend nobody may call: no caller, no tool.
	RuleDenyAll = "false"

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
)

// Config is what the renderer is given at start.
type Config struct {
	// JWKSProxyImage is the image of the JWKS proxy, pinned by digest.
	JWKSProxyImage string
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
	servers := slices.Clone(in.Servers)
	slices.SortFunc(servers, func(a, b gateway.Server) int { return cmp.Compare(a.Name, b.Name) })
	out := []gateway.Object{newGateway(in), newRoute(in, servers), newJWTPolicy(in), newProxyIngress(in)}
	for i := range servers {
		out = append(out, newBackend(in, servers[i]))
		if servers[i].TLS {
			out = append(out, newTLSPolicy(in, servers[i]))
		}
		out = append(out, newAuthzPolicy(in, servers[i]))
	}
	out = append(out, r.jwksObjects(in)...)
	return out, nil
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
			nameKey: "http", "port": int64(in.Port), keyProtocol: "HTTP",
			"allowedRoutes": map[string]any{"namespaces": map[string]any{"from": "Same"}},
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
		"policyTypes":  []any{"Ingress"},
		"ingress":      []any{map[string]any{"from": []any{map[string]any{keyPodSelector: map[string]any{}}}}},
	})
}

func toAny(m map[string]string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func newRoute(in gateway.Input, servers []gateway.Server) gateway.Object {
	rules := make([]any, 0, len(servers))
	for _, s := range servers {
		rules = append(rules, map[string]any{
			"matches": []any{map[string]any{"path": map[string]any{"type": "PathPrefix", "value": RoutePrefix + s.Name}}},
			"filters": []any{map[string]any{"type": "URLRewrite", "urlRewrite": map[string]any{
				"path": map[string]any{"type": "ReplacePrefixMatch", "replacePrefixMatch": mcpPath}}}},
			"backendRefs": []any{map[string]any{keyGroup: Group, kindKey: kindBackend, nameKey: backendName(in, s)}},
		})
	}
	return object(routeGVK, in.Namespace, GatewayName(in.Name), nil, map[string]any{
		"parentRefs": []any{map[string]any{nameKey: GatewayName(in.Name)}},
		"rules":      rules,
	})
}

func backendName(in gateway.Input, s gateway.Server) string { return bounded(in.Name + "-" + s.Name) }

func newBackend(in gateway.Input, s gateway.Server) gateway.Object {
	static := map[string]any{"host": s.Host, "port": int64(s.Port), keyProtocol: protocolOf(s), "path": pathOf(s)}
	if s.TLS {
		static["policies"] = map[string]any{"tls": map[string]any{}}
	}
	return object(backendGVK, in.Namespace, backendName(in, s), nil, map[string]any{
		"mcp": map[string]any{"targets": []any{map[string]any{nameKey: s.Name, "static": static}}},
	})
}

func protocolOf(s gateway.Server) string {
	if s.Transport == gateway.TransportSSE {
		return gateway.TransportSSE
	}
	return gateway.TransportStreamableHTTP
}

func pathOf(s gateway.Server) string {
	if s.Path == "" {
		return mcpPath
	}
	return s.Path
}

func targetBackend(in gateway.Input, s gateway.Server) []any {
	return []any{map[string]any{keyGroup: Group, kindKey: kindBackend, nameKey: backendName(in, s)}}
}

func newTLSPolicy(in gateway.Input, s gateway.Server) gateway.Object {
	return object(policyGVK, in.Namespace, bounded(backendName(in, s)+"-tls"), nil, map[string]any{
		keyTargetRefs: targetBackend(in, s),
		"backend":     map[string]any{"tls": map[string]any{}},
	})
}

// newJWTPolicy checks every call's token on the Gateway: Strict refuses a call with no token, a
// token of another audience or issuer, a bad signature and an expired token.
func newJWTPolicy(in gateway.Input) gateway.Object {
	return object(policyGVK, in.Namespace, bounded(in.Name+"-authn"), nil, map[string]any{
		keyTargetRefs: []any{map[string]any{keyGroup: groupGatewayAPI, kindKey: "Gateway", nameKey: GatewayName(in.Name)}},
		"traffic": map[string]any{"jwtAuthentication": map[string]any{
			"mode": "Strict",
			"providers": []any{map[string]any{
				"issuer":    in.Issuer,
				"audiences": []any{gateway.Audience},
				"jwks": map[string]any{"remote": map[string]any{
					"backendRef": map[string]any{nameKey: JWKSName(in.Name), "port": int64(JWKSPort)},
					"jwksPath":   jwksPath,
				}},
			}},
		}},
	})
}

// JWKSName is the name of the JWKS proxy's Deployment, Service and ServiceAccount.
func JWKSName(gatewayName string) string { return bounded(gatewayName + "-jwks") }

// newAuthzPolicy allows each caller its tools on one backend. A call outside the rules is refused
// and a tool listing shows only the tools the caller may call. A backend with no rule allows nothing.
func newAuthzPolicy(in gateway.Input, s gateway.Server) gateway.Object {
	return object(policyGVK, in.Namespace, bounded(backendName(in, s)+"-authz"), nil, map[string]any{
		keyTargetRefs: targetBackend(in, s),
		"backend": map[string]any{"mcp": map[string]any{"authorization": map[string]any{
			"action": "Allow",
			"policy": map[string]any{"matchExpressions": toAnySlice(Expressions(in.Callers, s.Name))},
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

// Expressions are the CEL rules of one server, sorted so the same callers always give the same
// text. No rule at all is the one rule that matches nothing.
func Expressions(callers []gateway.Caller, server string) []string {
	set := map[string]bool{}
	for _, c := range callers {
		for _, g := range c.Grants {
			if g.Server != server {
				continue
			}
			for _, r := range g.Rules {
				if expr, ok := ruleExpression(c.Subject(), r); ok {
					set[expr] = true
				}
			}
		}
	}
	out := make([]string, 0, len(set))
	for e := range set {
		out = append(out, e)
	}
	sort.Strings(out)
	if len(out) == 0 {
		return []string{RuleDenyAll}
	}
	return out
}

func ruleExpression(subject string, r gateway.ToolRule) (string, bool) {
	names := slices.Clone(r.Names)
	slices.Sort(names)
	names = slices.Compact(names)
	who := "jwt.sub == " + quote(subject)
	switch {
	case r.All && len(names) == 0:
		return who, true
	case r.All:
		return who + " && !(mcp.tool.name in [" + strings.Join(quoteAll(names), ", ") + "])", true
	case len(names) == 0:
		return "", false
	}
	terms := make([]string, len(names))
	for i, n := range names {
		terms[i] = "mcp.tool.name == " + quote(n)
	}
	if len(terms) == 1 {
		return who + " && " + terms[0], true
	}
	return who + " && (" + strings.Join(terms, " || ") + ")", true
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
