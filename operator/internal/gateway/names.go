/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package gateway

import (
	"slices"
	"sort"
)

// NameSeparator joins a server and a tool in the name a client sees when two servers offer one tool
// name. The Kubemoot gateway (mcp-gateway service/ToolNames.java) writes the same name; the shared
// fixture testdata/tool-scope.json holds both to it.
const NameSeparator = "__"

// ToolRef is one tool of one server.
type ToolRef struct {
	Server string
	Tool   string
}

// ExposedName is the name a client of the Backend sees for a tool of a server: the tool's own name,
// or server__tool when another server offers a tool of that name too. The tool is counted as offered
// by its server, listed or not, so a tool named in a rule before its server lists it is named as it
// will be listed.
func ExposedName(servers []Server, server, tool string) string {
	for i := range servers {
		if servers[i].Name != server && slices.Contains(servers[i].Tools, tool) {
			return server + NameSeparator + tool
		}
	}
	return tool
}

// Allowed lists, sorted and without repeats, the tools a caller may use, each as the server and tool
// it is. A rule that admits all tools admits those the server offers but the named ones; a rule that
// names tools admits them. A tool name a rule cannot hold is never allowed.
func Allowed(servers []Server, c Caller) []ToolRef {
	offered := map[string][]string{}
	for i := range servers {
		offered[servers[i].Name] = servers[i].Tools
	}
	set := map[ToolRef]bool{}
	for _, g := range c.Grants {
		for _, r := range g.Rules {
			for _, t := range ruleTools(r, offered[g.Server]) {
				if ValidToolName(t) {
					set[ToolRef{g.Server, t}] = true
				}
			}
		}
	}
	out := make([]ToolRef, 0, len(set))
	for ref := range set {
		out = append(out, ref)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Server != out[j].Server {
			return out[i].Server < out[j].Server
		}
		return out[i].Tool < out[j].Tool
	})
	return out
}

func ruleTools(r ToolRule, offered []string) []string {
	if !r.All {
		return r.Names
	}
	out := make([]string, 0, len(offered))
	for _, t := range offered {
		if !slices.Contains(r.Names, t) {
			out = append(out, t)
		}
	}
	return out
}

// metaToolsOf are the Backend's own tools the caller may call.
func (in Input) metaToolsOf(c Caller) []string {
	if c.MetaTools == nil {
		return in.MetaTools
	}
	return slices.DeleteFunc(slices.Clone(in.MetaTools), func(m string) bool {
		return !slices.Contains(c.MetaTools, m)
	})
}

// AllowedNames are the names a caller's calls carry at the Backend: the exposed name of each allowed
// tool, then the meta-tools of the Input, sorted without repeats.
func (in Input) AllowedNames(c Caller) []string {
	set := map[string]bool{}
	for _, ref := range Allowed(in.Servers, c) {
		set[ExposedName(in.Servers, ref.Server, ref.Tool)] = true
	}
	for _, m := range in.metaToolsOf(c) {
		set[m] = true
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
