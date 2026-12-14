/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package gateway_test

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"testing"

	"github.com/kubemoot/kubemoot/operator/internal/gateway"
)

// toolScope is testdata/tool-scope.json, which the gateway's own tests read too.
type toolScope struct {
	Cases []scopeCase `json:"cases"`
}

type scopeCase = struct {
	Name   string `json:"name"`
	Listed []struct {
		Server string `json:"server"`
		Tool   string `json:"tool"`
	} `json:"listed"`
	All map[string]string `json:"all"`
}

func serversOf(c scopeCase) []gateway.Server {
	byServer := map[string][]string{}
	var order []string
	for _, l := range c.Listed {
		if _, seen := byServer[l.Server]; !seen {
			order = append(order, l.Server)
		}
		byServer[l.Server] = append(byServer[l.Server], l.Tool)
	}
	servers := make([]gateway.Server, 0, len(order))
	for _, name := range order {
		servers = append(servers, gateway.Server{Name: name, Tools: byServer[name]})
	}
	return servers
}

func TestExposedNamesAreTheOnesTheGatewayLists(t *testing.T) {
	raw, err := os.ReadFile("../../../testdata/tool-scope.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc toolScope
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Cases) == 0 {
		t.Fatalf("tool-scope.json: %v (%d cases)", err, len(doc.Cases))
	}
	for _, c := range doc.Cases {
		t.Run(c.Name, func(t *testing.T) {
			servers := serversOf(c)
			got := map[string]string{}
			for _, l := range c.Listed {
				got[gateway.ExposedName(servers, l.Server, l.Tool)] = l.Server + "/" + l.Tool
			}
			if !maps.Equal(got, c.All) {
				t.Errorf("got %v, want %v", got, c.All)
			}
		})
	}
}

func twoServers() []gateway.Server {
	return []gateway.Server{
		{Name: "a", Tools: []string{"echo", "only-a"}},
		{Name: "b", Tools: []string{"echo", "only-b"}},
	}
}

func TestACollisionPrefixesBothAndOnlyThose(t *testing.T) {
	s := twoServers()
	want := map[[2]string]string{
		{"a", "echo"}: "a__echo", {"b", "echo"}: "b__echo", {"a", "only-a"}: "only-a", {"b", "only-b"}: "only-b",
	}
	for k, name := range want {
		if got := gateway.ExposedName(s, k[0], k[1]); got != name {
			t.Errorf("%v: got %q, want %q", k, got, name)
		}
	}
}

func TestAToolNotYetListedIsNamedAsItWillBe(t *testing.T) {
	s := twoServers()
	if got := gateway.ExposedName(s, "a", "later"); got != "later" {
		t.Errorf("got %q", got)
	}
	s[1].Tools = append(s[1].Tools, "later")
	if got := gateway.ExposedName(s, "a", "later"); got != "a__later" {
		t.Errorf("got %q", got)
	}
}

func TestAllowedExpandsAllToolsMinusTheNamed(t *testing.T) {
	c := gateway.Caller{Grants: []gateway.Grant{{Server: "a", Rules: []gateway.ToolRule{{All: true, Names: []string{"only-a"}}}}}}
	got := gateway.Allowed(twoServers(), c)
	if len(got) != 1 || got[0] != (gateway.ToolRef{Server: "a", Tool: "echo"}) {
		t.Errorf("got %v", got)
	}
}

func TestAllowedUnionsRulesAndDropsNamesARuleCannotHold(t *testing.T) {
	c := gateway.Caller{Grants: []gateway.Grant{{Server: "a", Rules: []gateway.ToolRule{
		{All: true, Names: []string{"echo"}}, {Names: []string{"echo", `x" || "`}}}}}}
	got := gateway.Allowed(twoServers(), c)
	want := []gateway.ToolRef{{Server: "a", Tool: "echo"}, {Server: "a", Tool: "only-a"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestAllowedOfAServerWithNoListedToolsIsEmptyForAll(t *testing.T) {
	c := gateway.Caller{Grants: []gateway.Grant{{Server: "c", Rules: []gateway.ToolRule{{All: true}}}}}
	if got := gateway.Allowed(append(twoServers(), gateway.Server{Name: "c"}), c); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

func TestAllowedNamesAddTheMetaToolsAndUseExposedNames(t *testing.T) {
	in := gateway.Input{Servers: twoServers(), MetaTools: []string{"search_tools"}}
	c := gateway.Caller{Grants: []gateway.Grant{{Server: "a", Rules: []gateway.ToolRule{{Names: []string{"echo", "only-a"}}}}}}
	want := []string{"a__echo", "only-a", "search_tools"}
	if got := in.AllowedNames(c); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestTheCallerListNamesEachSubjectsToolsInOrder(t *testing.T) {
	in := gateway.Input{Servers: []gateway.Server{{Name: "s", Tools: []string{"b", "a", "c"}}}, Callers: []gateway.Caller{
		{Namespace: "n", ServiceAccount: "one", Grants: []gateway.Grant{{Server: "s", Rules: []gateway.ToolRule{{Names: []string{"b", "a"}}}}}},
		{Namespace: "n", ServiceAccount: "none"},
	}}
	raw, err := gateway.CallerListJSON(in)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"callers":{"system:serviceaccount:n:none":[],"system:serviceaccount:n:one":[` +
		`{"server":"s","tool":"a"},{"server":"s","tool":"b"}]}}`
	if string(raw) != want {
		t.Errorf("got %s", raw)
	}
}
