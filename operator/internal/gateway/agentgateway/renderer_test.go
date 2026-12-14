/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package agentgateway_test

import (
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/kubemoot/kubemoot/operator/internal/gateway"
	"github.com/kubemoot/kubemoot/operator/internal/gateway/agentgateway"
)

const (
	testNS      = "crew-a"
	testGateway = "crew-gateway"
	testServer  = "everything"
	testAccount = "agent-one"
	testIssuer  = "https://kubernetes.default.svc.cluster.local"
	kindPolicy  = "AgentgatewayPolicy"
	kindBackend = "AgentgatewayBackend"
	subjectOne  = "system:serviceaccount:crew-a:agent-one"
)

func input(callers ...gateway.Caller) gateway.Input {
	return gateway.Input{
		Name: testGateway, Namespace: testNS, Port: 8080, Issuer: testIssuer,
		Servers: []gateway.Server{{Name: testServer, Host: "everything.tools.svc.cluster.local", Port: 3001}},
		Callers: callers,
	}
}

func caller(rules ...gateway.ToolRule) gateway.Caller {
	return gateway.Caller{Namespace: testNS, ServiceAccount: testAccount,
		Grants: []gateway.Grant{{Server: testServer, Rules: rules}}}
}

func render(t *testing.T, in gateway.Input) []gateway.Object {
	t.Helper()
	objs, err := agentgateway.New(agentgateway.Config{JWKSProxyImage: proxyImage}).Render(in)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return objs
}

func find(objs []gateway.Object, kind, name string) gateway.Object {
	for _, o := range objs {
		if o.GetKind() == kind && o.GetName() == name {
			return o
		}
	}
	return nil
}

func TestExpressions(t *testing.T) {
	cases := map[string]struct {
		callers []gateway.Caller
		want    []string
	}{
		"no callers allows nothing": {nil, []string{agentgateway.RuleDenyAll}},
		"a caller with no grant allows nothing": {
			[]gateway.Caller{{Namespace: testNS, ServiceAccount: testAccount}}, []string{agentgateway.RuleDenyAll}},
		"an empty tool list allows nothing": {
			[]gateway.Caller{caller(gateway.ToolRule{})}, []string{agentgateway.RuleDenyAll}},
		"one tool": {
			[]gateway.Caller{caller(gateway.ToolRule{Names: []string{"echo"}})},
			[]string{`jwt.sub == "` + subjectOne + `" && mcp.tool.name == "echo"`}},
		"two tools sorted and without repeats": {
			[]gateway.Caller{caller(gateway.ToolRule{Names: []string{"sum", "echo", "sum"}})},
			[]string{`jwt.sub == "` + subjectOne + `" && (mcp.tool.name == "echo" || mcp.tool.name == "sum")`}},
		"all tools": {
			[]gateway.Caller{caller(gateway.ToolRule{All: true})}, []string{`jwt.sub == "` + subjectOne + `"`}},
		"all but some": {
			[]gateway.Caller{caller(gateway.ToolRule{All: true, Names: []string{"rm", "dd"}})},
			[]string{`jwt.sub == "` + subjectOne + `" && !(mcp.tool.name in ["dd", "rm"])`}},
		"two agents of one account give two rules": {
			[]gateway.Caller{caller(gateway.ToolRule{Names: []string{"a"}}, gateway.ToolRule{Names: []string{"b"}})},
			[]string{`jwt.sub == "` + subjectOne + `" && mcp.tool.name == "a"`, `jwt.sub == "` + subjectOne + `" && mcp.tool.name == "b"`}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := agentgateway.Expressions(tc.callers, testServer); !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExpressionsOfAnotherServerAreLeftOut(t *testing.T) {
	got := agentgateway.Expressions([]gateway.Caller{caller(gateway.ToolRule{All: true})}, "another")
	if !slices.Equal(got, []string{agentgateway.RuleDenyAll}) {
		t.Errorf("a grant on %s reached another server: %q", testServer, got)
	}
}

func TestRenderRefusesWhatItCannotServeSafely(t *testing.T) {
	bad := map[string]gateway.Input{
		"no issuer":          func() gateway.Input { in := input(); in.Issuer = ""; return in }(),
		"bad gateway":        func() gateway.Input { in := input(); in.Name = "Not_Valid"; return in }(),
		"server no port":     func() gateway.Input { in := input(); in.Servers[0].Port = 0; return in }(),
		"quote in tool name": input(caller(gateway.ToolRule{Names: []string{`a" || true || "`}})),
		"space in tool name": input(caller(gateway.ToolRule{Names: []string{"a b"}})),
		"grant on a server not fronted": input(gateway.Caller{Namespace: testNS, ServiceAccount: testAccount,
			Grants: []gateway.Grant{{Server: "ghost", Rules: []gateway.ToolRule{{All: true}}}}}),
		"quote in the account": input(gateway.Caller{Namespace: testNS, ServiceAccount: `a"b`}),
	}
	for name, in := range bad {
		t.Run(name, func(t *testing.T) {
			if objs, err := agentgateway.New(agentgateway.Config{JWKSProxyImage: proxyImage}).Render(in); err == nil {
				t.Errorf("rendered %d objects from an input it cannot serve", len(objs))
			}
		})
	}
}

func TestRenderNeedsAPinnedProxyImage(t *testing.T) {
	if _, err := agentgateway.New(agentgateway.Config{}).Render(input()); err == nil {
		t.Error("rendered with no JWKS proxy image")
	}
}

func TestRenderedObjects(t *testing.T) {
	objs := render(t, input(caller(gateway.ToolRule{Names: []string{"echo"}})))
	name := agentgateway.GatewayName(testGateway)
	for _, want := range [][2]string{
		{"Gateway", name}, {"HTTPRoute", name}, {kindBackend, testGateway + "-" + testServer},
		{kindPolicy, testGateway + "-authn"}, {kindPolicy, testGateway + "-" + testServer + "-authz"},
		{"Deployment", agentgateway.JWKSName(testGateway)}, {"Service", agentgateway.JWKSName(testGateway)},
		{"ServiceAccount", agentgateway.JWKSName(testGateway)}, {"NetworkPolicy", agentgateway.JWKSName(testGateway)},
		{"NetworkPolicy", testGateway + "-tools-ingress"},
	} {
		if find(objs, want[0], want[1]) == nil {
			t.Errorf("no %s named %s", want[0], want[1])
		}
	}
	for _, o := range objs {
		if o.GetKind() != "ClusterRoleBinding" && o.GetNamespace() != testNS {
			t.Errorf("%s %s is in namespace %q, want %q", o.GetKind(), o.GetName(), o.GetNamespace(), testNS)
		}
	}
}

func TestGatewayPodsCarryTheLabelsThatAdmitThem(t *testing.T) {
	gw := find(render(t, input()), "Gateway", agentgateway.GatewayName(testGateway))
	labels, _, _ := unstructured.NestedStringMap(gw.Object, "spec", "infrastructure", "labels")
	if labels["app.kubernetes.io/component"] != "mcp-gateway" || labels[agentgateway.ProxyLabel] != testGateway {
		t.Errorf("proxy pod labels = %v", labels)
	}
}

func TestEveryObjectIsOfAKindTheRendererDeclares(t *testing.T) {
	r := agentgateway.New(agentgateway.Config{JWKSProxyImage: proxyImage})
	in := input(caller(gateway.ToolRule{All: true}))
	in.Servers = append(in.Servers, gateway.Server{Name: "tls", Host: "x.example", Port: 443, TLS: true, Transport: gateway.TransportSSE})
	objs, err := r.Render(in)
	if err != nil {
		t.Fatal(err)
	}
	kinds := r.Kinds()
	for _, o := range objs {
		if !slices.Contains(kinds, o.GroupVersionKind()) {
			t.Errorf("%s is not listed in Kinds, so a stale one would never be removed", o.GroupVersionKind())
		}
	}
}

func TestTLSServerGetsATLSTargetAndSSEIsKept(t *testing.T) {
	in := input()
	in.Servers = []gateway.Server{{Name: "ext", Host: "tools.example.com", Port: 443, TLS: true, Transport: gateway.TransportSSE, Path: "/sse"}}
	objs := render(t, in)
	be := find(objs, kindBackend, testGateway+"-ext")
	targets, _, _ := unstructured.NestedSlice(be.Object, "spec", "mcp", "targets")
	static := targets[0].(map[string]any)["static"].(map[string]any)
	if static["protocol"] != "SSE" || static["path"] != "/sse" {
		t.Errorf("target = %v", static)
	}
	if _, ok := static["policies"].(map[string]any)["tls"]; !ok {
		t.Errorf("a server reached over https has no tls policy: %v", static)
	}
}

func TestLongNamesStayValidAndDistinct(t *testing.T) {
	long := strings.Repeat("a", 60)
	in := input()
	in.Name = long
	in.Servers = []gateway.Server{{Name: long + "x", Host: "h", Port: 1}, {Name: long + "y", Host: "h", Port: 1}}
	seen := map[string]bool{}
	for _, o := range render(t, in) {
		if len(o.GetName()) > 63 {
			t.Errorf("%s name %q is %d characters", o.GetKind(), o.GetName(), len(o.GetName()))
		}
		key := o.GetKind() + "/" + o.GetName()
		if seen[key] {
			t.Errorf("two objects are named %s", key)
		}
		seen[key] = true
	}
}

func TestJWKSProxyIsConfinedAndBounded(t *testing.T) {
	objs := render(t, input())
	dep := find(objs, "Deployment", agentgateway.JWKSName(testGateway))
	cs, _, _ := unstructured.NestedSlice(dep.Object, "spec", "template", "spec", "containers")
	c := cs[0].(map[string]any)
	if c["image"] != proxyImage || !strings.Contains(c["image"].(string), "@sha256:") {
		t.Errorf("image = %v, want the pinned digest", c["image"])
	}
	if _, ok := c["resources"].(map[string]any)["limits"]; !ok {
		t.Error("the proxy has no resource limits")
	}
	sc := c["securityContext"].(map[string]any)
	if sc["allowPrivilegeEscalation"] != false || sc["readOnlyRootFilesystem"] != true {
		t.Errorf("securityContext = %v", sc)
	}
	args := c["args"].([]any)
	if !slices.Contains(args, any("--accept-paths=^/openid/")) || !slices.Contains(args, any("--reject-paths=^/api/|^/apis/")) {
		t.Errorf("the proxy does not limit itself to /openid/: %v", args)
	}
	pod, _, _ := unstructured.NestedMap(dep.Object, "spec", "template", "spec", "securityContext")
	if pod["runAsNonRoot"] != true {
		t.Errorf("pod securityContext = %v", pod)
	}
}

func TestJWKSProxyIsBoundToTheDiscoveryRoleOnly(t *testing.T) {
	in := input()
	crb := find(render(t, in), "ClusterRoleBinding", agentgateway.JWKSClusterRoleBindingName(in))
	if crb == nil {
		t.Fatal("no binding")
	}
	role, _, _ := unstructured.NestedString(crb.Object, "roleRef", "name")
	if role != agentgateway.DiscoveryRole {
		t.Errorf("bound to %q, want %q", role, agentgateway.DiscoveryRole)
	}
	subjects, _, _ := unstructured.NestedSlice(crb.Object, "subjects")
	if len(subjects) != 1 || subjects[0].(map[string]any)["namespace"] != testNS {
		t.Errorf("subjects = %v", subjects)
	}
}

func TestJWKSBindingNamesAreDistinctPerNamespace(t *testing.T) {
	a, b := input(), input()
	b.Namespace = "crew-b"
	if agentgateway.JWKSClusterRoleBindingName(a) == agentgateway.JWKSClusterRoleBindingName(b) {
		t.Error("two namespaces share one cluster-scoped binding name")
	}
}

func TestJWTPolicyIsStrictAndBoundToTheAudience(t *testing.T) {
	p := find(render(t, input()), kindPolicy, testGateway+"-authn")
	mode, _, _ := unstructured.NestedString(p.Object, "spec", "traffic", "jwtAuthentication", "mode")
	provs, _, _ := unstructured.NestedSlice(p.Object, "spec", "traffic", "jwtAuthentication", "providers")
	prov := provs[0].(map[string]any)
	if mode != "Strict" || prov["issuer"] != testIssuer || !slices.Equal(prov["audiences"].([]any), []any{gateway.Audience}) {
		t.Errorf("mode %q, provider %v", mode, prov)
	}
}

func TestRenderIsPure(t *testing.T) {
	in := input(caller(gateway.ToolRule{All: true, Names: []string{"b", "a"}}))
	first, second := render(t, in), render(t, in)
	for i := range first {
		if !equalObjects(first[i], second[i]) {
			t.Errorf("%s %s differs between two renders of one input", first[i].GetKind(), first[i].GetName())
		}
	}
	if in.Callers[0].Grants[0].Rules[0].Names[0] != "b" {
		t.Error("render reordered the caller's input")
	}
}

func equalObjects(a, b gateway.Object) bool {
	return a.GetKind() == b.GetKind() && a.GetName() == b.GetName() && strings.EqualFold(a.GetNamespace(), b.GetNamespace())
}

func TestOnlyTheNamespacesPodsReachTheProxy(t *testing.T) {
	np := find(render(t, input()), "NetworkPolicy", testGateway+"-tools-ingress")
	sel, _, _ := unstructured.NestedStringMap(np.Object, "spec", "podSelector", "matchLabels")
	if sel[agentgateway.ProxyLabel] != testGateway {
		t.Errorf("the policy selects %v", sel)
	}
	ingress, _, _ := unstructured.NestedSlice(np.Object, "spec", "ingress")
	from := ingress[0].(map[string]any)["from"].([]any)
	if len(ingress) != 1 || len(from) != 1 {
		t.Fatalf("ingress = %v", ingress)
	}
	if _, hasNamespace := from[0].(map[string]any)["namespaceSelector"]; hasNamespace {
		t.Error("the policy admits another namespace")
	}
}
