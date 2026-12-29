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
		Backend: gateway.Backend{Host: "crew-gateway.crew-a.svc.cluster.local", Port: 8080, Transport: gateway.TransportSSE},
		Servers: []gateway.Server{{Name: testServer, Host: "everything.tools.svc.cluster.local", Port: 3001,
			Tools: []string{"a", "b", "dd", "echo", "rm", "sum"}}},
		Callers: callers,
	}
}

func caller(rules ...gateway.ToolRule) gateway.Caller {
	return gateway.Caller{Namespace: testNS, ServiceAccount: testAccount,
		Grants: []gateway.Grant{{Server: testServer, Rules: rules}}}
}

func render(t *testing.T, in gateway.Input) []gateway.Object {
	t.Helper()
	objs, err := agentgateway.New(agentgateway.Config{JWKSProxyImage: proxyImage, ControllerNamespace: controllerNS}).Render(in)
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
	who := `jwt.sub == "` + subjectOne + `"`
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
			[]string{who + ` && mcp.tool.name == "echo"`}},
		"two tools sorted and without repeats": {
			[]gateway.Caller{caller(gateway.ToolRule{Names: []string{"sum", "echo", "sum"}})},
			[]string{who + ` && mcp.tool.name in ["echo", "sum"]`}},
		"all tools": {
			[]gateway.Caller{caller(gateway.ToolRule{All: true})},
			[]string{who + ` && mcp.tool.name in ["a", "b", "dd", "echo", "rm", "sum"]`}},
		"all but some": {
			[]gateway.Caller{caller(gateway.ToolRule{All: true, Names: []string{"rm", "dd"}})},
			[]string{who + ` && mcp.tool.name in ["a", "b", "echo", "sum"]`}},
		"two agents of one account give one rule": {
			[]gateway.Caller{caller(gateway.ToolRule{Names: []string{"a"}}, gateway.ToolRule{Names: []string{"b"}})},
			[]string{who + ` && mcp.tool.name in ["a", "b"]`}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := agentgateway.Expressions(input(tc.callers...)); !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExpressionsOfAnotherServerAreLeftOut(t *testing.T) {
	c := gateway.Caller{Namespace: testNS, ServiceAccount: testAccount,
		Grants: []gateway.Grant{{Server: "another", Rules: []gateway.ToolRule{{All: true}}}}}
	got := agentgateway.Expressions(input(c))
	if !slices.Equal(got, []string{agentgateway.RuleDenyAll}) {
		t.Errorf("a grant on a server that lists no tool reached the backend: %q", got)
	}
}

func TestExpressionsUseTheNamesTheBackendLists(t *testing.T) {
	in := input(gateway.Caller{Namespace: testNS, ServiceAccount: testAccount, Grants: []gateway.Grant{
		{Server: testServer, Rules: []gateway.ToolRule{{Names: []string{"echo", "sum"}}}}}})
	in.Servers = append(in.Servers, gateway.Server{Name: "other", Host: "h", Port: 1, Tools: []string{"echo"}})
	want := []string{`jwt.sub == "` + subjectOne + `" && mcp.tool.name in ["everything__echo", "sum"]`}
	if got := agentgateway.Expressions(in); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestMetaToolsAreOpenToEveryCallerOfTheInput(t *testing.T) {
	in := input(caller(gateway.ToolRule{Names: []string{"echo"}}), gateway.Caller{Namespace: testNS, ServiceAccount: "idle"})
	in.MetaTools = []string{"load_tools", "search_tools"}
	got := agentgateway.Expressions(in)
	want := []string{
		`jwt.sub == "system:serviceaccount:crew-a:agent-one" && mcp.tool.name in ["echo", "load_tools", "search_tools"]`,
		`jwt.sub == "system:serviceaccount:crew-a:idle" && mcp.tool.name in ["load_tools", "search_tools"]`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRenderRefusesWhatItCannotServeSafely(t *testing.T) {
	bad := map[string]gateway.Input{
		"no issuer":              func() gateway.Input { in := input(); in.Issuer = ""; return in }(),
		"bad gateway":            func() gateway.Input { in := input(); in.Name = "Not_Valid"; return in }(),
		"server no port":         func() gateway.Input { in := input(); in.Servers[0].Port = 0; return in }(),
		"no backend host":        func() gateway.Input { in := input(); in.Backend.Host = ""; return in }(),
		"no backend port":        func() gateway.Input { in := input(); in.Backend.Port = 0; return in }(),
		"meta-tool with a quote": func() gateway.Input { in := input(); in.MetaTools = []string{`a"b`}; return in }(),
		"quote in tool name":     input(caller(gateway.ToolRule{Names: []string{`a" || true || "`}})),
		"space in tool name":     input(caller(gateway.ToolRule{Names: []string{"a b"}})),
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
		{"Gateway", name}, {"HTTPRoute", name}, {kindBackend, testGateway + "-mcp"},
		{kindPolicy, testGateway + "-authn"}, {kindPolicy, testGateway + "-mcp-authz"},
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
	if labels["app.kubernetes.io/component"] != "tool-proxy" || labels[agentgateway.ProxyLabel] != testGateway {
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

func TestBackendIsOneSSETargetAtItsPath(t *testing.T) {
	in := input()
	in.Backend.Path = "/mcp"
	in.Servers = append(in.Servers, gateway.Server{Name: "ext", Host: "tools.example.com", Port: 443, TLS: true, Transport: gateway.TransportSSE})
	objs := render(t, in)
	count := 0
	for _, o := range objs {
		if o.GetKind() == kindBackend {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("%d backends, want the one the gateway is reached by", count)
	}
	be := find(objs, kindBackend, testGateway+"-mcp")
	targets, _, _ := unstructured.NestedSlice(be.Object, "spec", "mcp", "targets")
	static := targets[0].(map[string]any)["static"].(map[string]any)
	if static["protocol"] != "SSE" || static["path"] != "/mcp" || static["host"] != in.Backend.Host {
		t.Errorf("target = %v", static)
	}
	if _, ok := static["policies"]; ok {
		t.Errorf("the in-cluster backend has a policy it does not need: %v", static)
	}
}

func TestBackendDefaultsToStreamableHTTPAtTheDefaultPath(t *testing.T) {
	for name, transport := range map[string]string{"unset": "", "explicit": gateway.TransportStreamableHTTP} {
		in := input()
		in.Backend.Transport = transport
		in.Backend.Path = ""
		be := find(render(t, in), kindBackend, testGateway+"-mcp")
		targets, _, _ := unstructured.NestedSlice(be.Object, "spec", "mcp", "targets")
		static := targets[0].(map[string]any)["static"].(map[string]any)
		if static["protocol"] != gateway.TransportStreamableHTTP || static["path"] != "/mcp" {
			t.Errorf("%s transport: target = %v, want StreamableHTTP at /mcp", name, static)
		}
	}
}

func TestOneMCPRouteReachesTheBackend(t *testing.T) {
	route := find(render(t, input()), "HTTPRoute", agentgateway.GatewayName(testGateway))
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
	if len(rules) != 1 {
		t.Fatalf("%d route rules, want the one MCP route", len(rules))
	}
	refs := rules[0].(map[string]any)["backendRefs"].([]any)
	if len(refs) != 1 || refs[0].(map[string]any)["name"] != testGateway+"-mcp" {
		t.Errorf("backendRefs = %v", refs)
	}
}

func TestTheCallerHeaderIsSetFromTheVerifiedSubject(t *testing.T) {
	p := find(render(t, input()), kindPolicy, testGateway+"-authn")
	set, _, _ := unstructured.NestedSlice(p.Object, "spec", "traffic", "transformation", "request", "set")
	if len(set) != 1 || set[0].(map[string]any)["name"] != gateway.CallerHeader || set[0].(map[string]any)["value"] != "jwt.sub" {
		t.Errorf("the policy sets %v", set)
	}
}

// A crew's call between crews carries its projected token in X-Kubemoot-Crew-Token, which the gateway behind the
// proxy reads. The proxy forwards a request header that no policy removes, so the policy touches the caller
// header and nothing else: it neither sets nor removes the crew's token.
func TestTheProxyPolicyLeavesTheCrewsTokenHeaderAlone(t *testing.T) {
	for _, obj := range render(t, input()) {
		if obj.GetKind() != kindPolicy {
			continue
		}
		text := strings.ToLower(strings.Join(allStrings(obj.Object), " "))
		if strings.Contains(text, "x-kubemoot-crew-token") {
			t.Errorf("%s names the crew token header", obj.GetName())
		}
		if remove, _, _ := unstructured.NestedSlice(obj.Object, "spec", "traffic", "transformation", "request", "remove"); len(remove) != 0 {
			t.Errorf("%s removes request headers: %v", obj.GetName(), remove)
		}
	}
}

// allStrings is every string anywhere in an object.
func allStrings(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case map[string]any:
		var out []string
		for k, e := range x {
			out = append(out, k)
			out = append(out, allStrings(e)...)
		}
		return out
	case []any:
		var out []string
		for _, e := range x {
			out = append(out, allStrings(e)...)
		}
		return out
	}
	return nil
}

func TestOnlyTheProxyPodsAreNamedAsTheBackendsClient(t *testing.T) {
	in := input()
	got := agentgateway.New(agentgateway.Config{JWKSProxyImage: proxyImage}).ProxySelector(in)
	if len(got) != 1 || got[agentgateway.ProxyLabel] != testGateway {
		t.Errorf("selector = %v", got)
	}
	gw := find(render(t, in), "Gateway", agentgateway.GatewayName(testGateway))
	labels, _, _ := unstructured.NestedStringMap(gw.Object, "spec", "infrastructure", "labels")
	for k, v := range got {
		if labels[k] != v {
			t.Errorf("the proxy pods do not carry %s=%s: %v", k, v, labels)
		}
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

func TestAPersonsToolListIsRoutedToTheBackendsServiceBehindTheSameChecks(t *testing.T) {
	in := input()
	in.Backend.Service = testGateway
	objs := render(t, in)
	route := find(objs, "HTTPRoute", agentgateway.GatewayName(testGateway))
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
	if len(rules) != 2 {
		t.Fatalf("%d route rules, want the MCP route and the person tools route", len(rules))
	}
	match := rules[1].(map[string]any)["matches"].([]any)[0].(map[string]any)["path"].(map[string]any)
	if match["type"] != "Exact" || match["value"] != agentgateway.PersonToolsPath {
		t.Errorf("match = %v", match)
	}
	ref := rules[1].(map[string]any)["backendRefs"].([]any)[0].(map[string]any)
	if ref["name"] != testGateway || ref["port"] != int64(8080) || ref["kind"] != nil {
		t.Errorf("backendRef = %v, want the backend's Service", ref)
	}
	// The token check and the caller header sit on the Gateway, so they cover both routes.
	policy := find(objs, kindPolicy, testGateway+"-authn")
	targets, _, _ := unstructured.NestedSlice(policy.Object, "spec", "targetRefs")
	if targets[0].(map[string]any)["kind"] != "Gateway" {
		t.Errorf("the token policy targets %v, not the Gateway", targets)
	}
}

func TestTheServiceNameIsTheGatewaysAndTheRouteExistsOnlyWithAService(t *testing.T) {
	r := agentgateway.New(agentgateway.Config{JWKSProxyImage: proxyImage})
	if got := r.ServiceName(input()); got != agentgateway.GatewayName(testGateway) {
		t.Errorf("service name = %q", got)
	}
	route := find(render(t, input()), "HTTPRoute", agentgateway.GatewayName(testGateway))
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
	if len(rules) != 1 {
		t.Errorf("a backend with no Service got %d route rules", len(rules))
	}
}

const controllerNS = "agentgateway-system"

func jwksPolicyPeers(t *testing.T, objs []gateway.Object) []any {
	t.Helper()
	policy := find(objs, "NetworkPolicy", testGateway+"-jwks")
	if policy == nil {
		t.Fatal("no NetworkPolicy for the JWKS proxy")
	}
	ingress, _, _ := unstructured.NestedSlice(policy.Object, "spec", "ingress")
	peers, _, _ := unstructured.NestedSlice(ingress[0].(map[string]any), "from")
	return peers
}

func TestTheJWKSProxyAdmitsTheProxyAndTheControllerThatFetchesTheKeys(t *testing.T) {
	peers := jwksPolicyPeers(t, render(t, input()))
	if len(peers) != 2 {
		t.Fatalf("%d peers, want the proxy's pods and the controller's", len(peers))
	}
	controller := peers[1].(map[string]any)
	ns := controller["namespaceSelector"].(map[string]any)["matchLabels"].(map[string]any)
	if ns["kubernetes.io/metadata.name"] != controllerNS {
		t.Errorf("controller namespace = %v", ns)
	}
	pods := controller["podSelector"].(map[string]any)["matchLabels"].(map[string]any)
	if pods["app.kubernetes.io/name"] != "agentgateway" {
		t.Errorf("controller pods = %v", pods)
	}
}

func TestWithNoControllerNamespaceOnlyTheProxyIsAdmittedToTheKeys(t *testing.T) {
	objs, err := agentgateway.New(agentgateway.Config{JWKSProxyImage: proxyImage}).Render(input())
	if err != nil {
		t.Fatal(err)
	}
	if peers := jwksPolicyPeers(t, objs); len(peers) != 1 {
		t.Errorf("%d peers, want the proxy's pods only", len(peers))
	}
}

func TestTheCallersTokenIsPassedOnToTheGatewayOnBothRoutes(t *testing.T) {
	passed := map[string]bool{}
	in := input()
	in.Backend.Service = in.Name
	for _, obj := range render(t, in) {
		u := &unstructured.Unstructured{Object: obj.Object}
		if _, found, _ := unstructured.NestedMap(u.Object, "spec", "backend", "auth", "passthrough"); !found {
			continue
		}
		targets, _, _ := unstructured.NestedSlice(u.Object, "spec", "targetRefs")
		passed[targets[0].(map[string]any)["kind"].(string)] = true
	}
	if !passed[kindBackend] || !passed["Service"] {
		t.Errorf("targets = %v, want the MCP backend and the gateway's Service", passed)
	}
}
