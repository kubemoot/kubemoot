package toolsdoor

import (
	"slices"
	"sort"
	"strings"
)

// A tool is keyed by its server and name. The agent's enabled and disabled lists write a tool as
// "tool" (that name on every server) or "server/tool" (that server's); the harness is given the
// plain name, and "server__tool" only for a name two of the agent's visible tools share.
const (
	declaredSeparator = "/"
	modelSeparator    = "__"
)

// splitDeclared separates an enabled or disabled entry into its server and tool; the server is empty
// for a bare tool name.
func splitDeclared(entry string) (server, tool string) {
	if i := strings.Index(entry, declaredSeparator); i > 0 && i < len(entry)-1 {
		return entry[:i], entry[i+1:]
	}
	return "", entry
}

// ExposedTool is a tool the harness is given: the name it sees and the gateway tool a call goes to.
type ExposedTool struct {
	ModelName string
	Tool      GatewayTool
}

// Scope is the tools an agent is given from what the gateway lists. Ambiguous holds each bare enabled
// entry that two or more servers offer, with those servers; none of them is exposed, and no call is
// made for it, until the entry names a server.
type Scope struct {
	Exposed   []ExposedTool
	Ambiguous map[string][]string
}

// Scope resolves the agent's tool lists against the gateway's list.
func (c Config) Scope(listed []GatewayTool) Scope {
	ambiguous := c.ambiguousEntries(listed)
	var visible []GatewayTool
	for _, t := range listed {
		if c.allows(t, ambiguous) {
			visible = append(visible, t)
		}
	}
	return Scope{Exposed: modelNames(visible), Ambiguous: ambiguous}
}

// ambiguousEntries are the bare enabled entries that more than one server offers.
func (c Config) ambiguousEntries(listed []GatewayTool) map[string][]string {
	out := map[string][]string{}
	for _, entry := range c.Enabled {
		if server, _ := splitDeclared(entry); server != "" {
			continue
		}
		var servers []string
		for _, t := range listed {
			if t.Name == entry && !slices.Contains(servers, t.ServerName) {
				servers = append(servers, t.ServerName)
			}
		}
		if len(servers) > 1 {
			sort.Strings(servers)
			out[entry] = servers
		}
	}
	return out
}

// allows reports whether the agent may use the tool: enabled (every tool when no list is given) and
// not disabled. A bare entry that is ambiguous enables nothing.
func (c Config) allows(t GatewayTool, ambiguous map[string][]string) bool {
	return c.enables(t, ambiguous) && !matchesAny(c.Disabled, t, nil)
}

func (c Config) enables(t GatewayTool, ambiguous map[string][]string) bool {
	return len(c.Enabled) == 0 || matchesAny(c.Enabled, t, ambiguous)
}

// matchesAny reports whether an entry names the tool: "server/tool" by its server and name, a bare
// name by its name unless that entry is ambiguous.
func matchesAny(entries []string, t GatewayTool, ambiguous map[string][]string) bool {
	for _, entry := range entries {
		server, name := splitDeclared(entry)
		if server != "" {
			if server == t.ServerName && name == t.Name {
				return true
			}
			continue
		}
		if _, isAmbiguous := ambiguous[entry]; !isAmbiguous && entry == t.Name {
			return true
		}
	}
	return false
}

// modelNames gives each visible tool the name the harness sees: its own, except where two servers
// offer one name and the tool has a server to name it by.
func modelNames(visible []GatewayTool) []ExposedTool {
	servers := map[string]map[string]bool{}
	for _, t := range visible {
		if servers[t.Name] == nil {
			servers[t.Name] = map[string]bool{}
		}
		servers[t.Name][t.ServerName] = true
	}
	taken := map[string]bool{}
	var out []ExposedTool
	for _, t := range visible {
		name := t.Name
		if len(servers[t.Name]) > 1 && t.ServerName != "" {
			name = t.ServerName + modelSeparator + t.Name
		}
		if !taken[name] {
			taken[name] = true
			out = append(out, ExposedTool{ModelName: name, Tool: t})
		}
	}
	return out
}

// Declares reports whether the listed tools satisfy a declared entry: a bare name that one server
// offers, or "server/tool" for a tool that server lists.
func (s Scope) Declares(entry string) bool {
	server, name := splitDeclared(entry)
	for _, e := range s.Exposed {
		if e.Tool.Name == name && (server == "" || e.Tool.ServerName == server) {
			return true
		}
	}
	return false
}
