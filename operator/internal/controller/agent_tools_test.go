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
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	toolsSearch = "search_oreilly_content"
	toolsShared = "oreilly-mcp"
	toolsPerson = "oreilly-person-mcp"
	toolsNS     = "crew-oguide"
	toolsSecond = "second_tool"
	toolsBare   = "find_tool"
)

func toolServer(name string, ready bool, tools ...string) *kubemootv1alpha1.MCPServer {
	s := &kubemootv1alpha1.MCPServer{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: toolsNS}}
	s.Status.Ready = ready
	s.Status.Tools = mcpTools(tools)
	return s
}

func TestToolInventoryListsReadyServersOnly(t *testing.T) {
	inv := toolInventory([]kubemootv1alpha1.MCPServer{
		*toolServer(toolsPerson, true, toolsSearch), *toolServer(toolsShared, true, toolsSearch, toolsSecond),
		*toolServer("down", false, toolsSearch),
	})
	if got := inv[toolsSearch]; !slices.Equal(got, []string{toolsShared, toolsPerson}) {
		t.Errorf("servers offering %s = %v, want the two ready ones, sorted", toolsSearch, got)
	}
	if got := inv[toolsSecond]; !slices.Equal(got, []string{toolsShared}) {
		t.Errorf("servers offering other = %v", got)
	}
}

func TestAmbiguousToolEntries(t *testing.T) {
	inv := map[string][]string{toolsSearch: {toolsShared, toolsPerson}, toolsSecond: {toolsShared}}
	cases := map[string]struct {
		enabled []string
		want    int
	}{
		"a bare name two servers offer is ambiguous":     {[]string{toolsSearch}, 1},
		"a bare name one server offers is not":           {[]string{toolsSecond}, 0},
		"a name that names its server is never":          {[]string{toolsPerson + "/" + toolsSearch}, 0},
		"a tool no server offers is not ambiguous":       {[]string{"ghost"}, 0},
		"only the bare entries count":                    {[]string{toolsSearch, toolsPerson + "/" + toolsSearch, toolsSecond}, 1},
		"an agent with no declared tools has no entries": {nil, 0},
	}
	for name, c := range cases {
		if got := ambiguousToolEntries(c.enabled, inv); len(got) != c.want {
			t.Errorf("%s: %v, want %d entries", name, got, c.want)
		}
	}
}

func toolsFixture(t *testing.T, objs ...client.Object) *AgentReconciler {
	t.Helper()
	cli := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).
		WithStatusSubresource(&kubemootv1alpha1.Agent{}).WithObjects(objs...).Build()
	return &AgentReconciler{Client: cli, ConfigCache: NewConfigCache()}
}

func toolsAgent(enabled ...string) *kubemootv1alpha1.Agent {
	return &kubemootv1alpha1.Agent{
		ObjectMeta: metav1.ObjectMeta{Name: "library-search", Namespace: toolsNS},
		Spec:       kubemootv1alpha1.AgentSpec{EnabledTools: enabled},
	}
}

func TestAnAmbiguousToolIsReportedOnTheAgentAndNamingTheServerClearsIt(t *testing.T) {
	ctx := context.Background()
	r := toolsFixture(t, toolServer(toolsShared, true, toolsSearch), toolServer(toolsPerson, true, toolsSearch))
	agent := toolsAgent(toolsSearch)
	if err := r.Create(ctx, agent); err != nil {
		t.Fatal(err)
	}

	if err := r.syncToolsResolved(ctx, agent); err != nil {
		t.Fatal(err)
	}
	cond := meta.FindStatusCondition(agent.Status.Conditions, ConditionToolsResolved)
	if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != reasonAmbiguousTool {
		t.Fatalf("condition = %+v, want ToolsResolved False AmbiguousTool", cond)
	}
	for _, want := range []string{toolsSearch, toolsShared, toolsPerson, "<server>/" + toolsSearch} {
		if !strings.Contains(cond.Message, want) {
			t.Errorf("message %q does not name %q", cond.Message, want)
		}
	}

	agent.Spec.EnabledTools = []string{toolsPerson + "/" + toolsSearch}
	if err := r.syncToolsResolved(ctx, agent); err != nil {
		t.Fatal(err)
	}
	if meta.FindStatusCondition(agent.Status.Conditions, ConditionToolsResolved) != nil {
		t.Error("naming the server leaves the condition in place")
	}
}

func TestAnAgentWhoseToolsDoNotCollideHasNoToolsCondition(t *testing.T) {
	ctx := context.Background()
	r := toolsFixture(t, toolServer(toolsShared, true, toolsSearch), toolServer(toolsPerson, true, "ask_oreilly_experts"))
	agent := toolsAgent(toolsSearch, "ask_oreilly_experts")
	if err := r.Create(ctx, agent); err != nil {
		t.Fatal(err)
	}
	if err := r.syncToolsResolved(ctx, agent); err != nil {
		t.Fatal(err)
	}
	if len(agent.Status.Conditions) != 0 {
		t.Errorf("conditions = %+v, want none", agent.Status.Conditions)
	}
}

func TestServerToolsChangedPassesOnlyAChangeToTheToolsOrReadiness(t *testing.T) {
	p := serverToolsChanged()
	base := toolServer(toolsShared, true, toolsSearch)
	cases := map[string]struct {
		next *kubemootv1alpha1.MCPServer
		want bool
	}{
		"the same tools":   {toolServer(toolsShared, true, toolsSearch), false},
		"a new tool":       {toolServer(toolsShared, true, toolsSearch, "more"), true},
		"readiness change": {toolServer(toolsShared, false, toolsSearch), true},
	}
	for name, c := range cases {
		if got := p.Update(event.UpdateEvent{ObjectOld: base, ObjectNew: c.next}); got != c.want {
			t.Errorf("%s: passes = %v, want %v", name, got, c.want)
		}
	}
}

type toolListRoundTripper struct{ body string }

func (rt toolListRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.HasSuffix(req.URL.Path, "/admin/tools") {
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody, Header: http.Header{}}, nil
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{},
		Body: io.NopCloser(strings.NewReader(rt.body))}, nil
}

func TestTheGatewayRecordsEachServersToolsOnItsMCPServer(t *testing.T) {
	ctx := context.Background()
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: adminTestSecret, Namespace: adminTestNS},
		Data:       map[string][]byte{gatewayAdminTokenKey: []byte("tok")},
	}
	shared := toolServer(toolsShared, true)
	shared.Namespace = adminTestNS
	person := toolServer(toolsPerson, true)
	person.Namespace = adminTestNS
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithStatusSubresource(&kubemootv1alpha1.MCPServer{}).
		WithObjects(secret, shared, person).Build()
	body := `{"count":3,"tools":[{"name":"` + toolsSearch + `","serverName":"` + toolsShared + `"},` +
		`{"name":"` + toolsSearch + `","serverName":"` + toolsPerson + `"},` +
		`{"name":"ask","serverName":"` + toolsPerson + `"}]}`
	r := &MCPGatewayReconciler{Client: cl, Scheme: gatewayScheme(t), ConfigCache: NewConfigCache(),
		HTTPClient: &http.Client{Transport: toolListRoundTripper{body}}}
	listed := []kubemootv1alpha1.MCPServer{*shared, *person}
	registered := map[string]string{toolsShared: "", toolsPerson: ""}

	r.syncToolInventory(ctx, adminTestGW(), listed, registered)

	for name, want := range map[string][]string{toolsShared: {toolsSearch}, toolsPerson: {"ask", toolsSearch}} {
		got := &kubemootv1alpha1.MCPServer{}
		if err := cl.Get(ctx, types.NamespacedName{Namespace: adminTestNS, Name: name}, got); err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0, len(got.Status.Tools))
		for _, tool := range got.Status.Tools {
			names = append(names, tool.Name)
		}
		if !slices.Equal(names, want) {
			t.Errorf("%s status.tools = %v, want %v", name, names, want)
		}
	}
}

func TestAGatewayThatCannotBeReadLeavesTheRecordedToolsAlone(t *testing.T) {
	ctx := context.Background()
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: adminTestSecret, Namespace: adminTestNS},
		Data:       map[string][]byte{gatewayAdminTokenKey: []byte("tok")},
	}
	server := toolServer(toolsShared, true, toolsSearch)
	server.Namespace = adminTestNS
	cl := fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithStatusSubresource(&kubemootv1alpha1.MCPServer{}).
		WithObjects(secret, server).Build()
	r := &MCPGatewayReconciler{Client: cl, Scheme: gatewayScheme(t), ConfigCache: NewConfigCache(),
		HTTPClient: &http.Client{Transport: toolListRoundTripper{}}}

	r.syncToolInventory(ctx, adminTestGW(), []kubemootv1alpha1.MCPServer{*server}, map[string]string{toolsShared: ""})
	got := &kubemootv1alpha1.MCPServer{}
	if err := cl.Get(ctx, types.NamespacedName{Namespace: adminTestNS, Name: toolsShared}, got); err != nil {
		t.Fatal(err)
	}
	if len(got.Status.Tools) != 1 {
		t.Errorf("status.tools = %+v, want the one recorded before", got.Status.Tools)
	}
}

// TestTheSharedToolScopeFixtureHolds reads the fixture the Java runtime, the Go sidecar and the
// gateway read too: the ambiguous entries must be the ones the runtime reports.
func TestTheSharedToolScopeFixtureHolds(t *testing.T) {
	raw, err := os.ReadFile("../../../testdata/tool-scope.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []struct {
			Name   string `json:"name"`
			Listed []struct {
				Server string `json:"server"`
				Tool   string `json:"tool"`
			} `json:"listed"`
			Enabled   []string            `json:"enabled"`
			Ambiguous map[string][]string `json:"ambiguous"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Cases) == 0 {
		t.Fatalf("tool-scope.json: %v (%d cases)", err, len(doc.Cases))
	}
	for _, c := range doc.Cases {
		byServer := map[string][]string{}
		var order []string
		for _, l := range c.Listed {
			if _, ok := byServer[l.Server]; !ok {
				order = append(order, l.Server)
			}
			byServer[l.Server] = append(byServer[l.Server], l.Tool)
		}
		servers := make([]kubemootv1alpha1.MCPServer, 0, len(order))
		for _, name := range order {
			servers = append(servers, *toolServer(name, true, byServer[name]...))
		}
		got := ambiguousToolEntries(c.Enabled, toolInventory(servers))
		if !maps.EqualFunc(got, c.Ambiguous, slices.Equal[[]string]) {
			t.Errorf("%s: ambiguous %v, want %v", c.Name, got, c.Ambiguous)
		}
	}
}
