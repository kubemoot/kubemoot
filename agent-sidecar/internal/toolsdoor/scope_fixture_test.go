package toolsdoor

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"testing"
)

type scopeCase struct {
	Name   string `json:"name"`
	Listed []struct {
		Server string `json:"server"`
		Tool   string `json:"tool"`
	} `json:"listed"`
	Enabled   []string            `json:"enabled"`
	Disabled  []string            `json:"disabled"`
	Exposed   map[string]string   `json:"exposed"`
	Ambiguous map[string][]string `json:"ambiguous"`
}

// TestTheSharedToolScopeFixtureHolds reads the fixture the Java runtime, the operator and the
// gateway read too.
func TestTheSharedToolScopeFixtureHolds(t *testing.T) {
	raw, err := os.ReadFile("../../../testdata/tool-scope.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []scopeCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Cases) == 0 {
		t.Fatalf("tool-scope.json: %v (%d cases)", err, len(doc.Cases))
	}
	for _, c := range doc.Cases {
		listed := make([]GatewayTool, 0, len(c.Listed))
		for _, l := range c.Listed {
			listed = append(listed, GatewayTool{Name: l.Tool, ServerName: l.Server})
		}
		scope := Config{Enabled: c.Enabled, Disabled: c.Disabled}.Scope(listed)
		exposed := map[string]string{}
		for _, e := range scope.Exposed {
			exposed[e.ModelName] = e.Tool.ServerName + "/" + e.Tool.Name
		}
		if !maps.Equal(exposed, c.Exposed) {
			t.Errorf("%s: exposed %v, want %v", c.Name, exposed, c.Exposed)
		}
		ambiguous := scope.Ambiguous
		if ambiguous == nil {
			ambiguous = map[string][]string{}
		}
		if !maps.EqualFunc(ambiguous, c.Ambiguous, slices.Equal[[]string]) {
			t.Errorf("%s: ambiguous %v, want %v", c.Name, ambiguous, c.Ambiguous)
		}
	}
}
