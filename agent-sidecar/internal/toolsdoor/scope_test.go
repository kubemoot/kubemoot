package toolsdoor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kubemoot/kubemoot/agent-sidecar/internal/turn"
)

const (
	srvShared = "oreilly-mcp"
	srvPerson = "oreilly-person-mcp"
	toolAsk   = "ask"
)

// scopedGateway lists the given tools and records the server and tool of each call it receives.
type scopedGateway struct {
	*httptest.Server
	mu    sync.Mutex
	calls []string
}

func newScopedGateway(t *testing.T, tools []GatewayTool) *scopedGateway {
	t.Helper()
	g := &scopedGateway{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /tools", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{keyTools: tools})
	})
	mux.HandleFunc("POST /tools/{name}/call", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Server string `json:"server"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		g.mu.Lock()
		g.calls = append(g.calls, body.Server+"|"+r.PathValue("name"))
		g.mu.Unlock()
		_, _ = w.Write([]byte(`{"isError":false,"content":"ok"}`))
	})
	g.Server = httptest.NewServer(mux)
	t.Cleanup(g.Close)
	return g
}

func (g *scopedGateway) called() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.calls)
}

func twoServers() []GatewayTool {
	return []GatewayTool{
		{Name: toolSearch, ServerName: srvShared, ServerID: "id-shared"},
		{Name: toolSearch, ServerName: srvPerson, ServerID: "id-person"},
		{Name: toolAsk, ServerName: srvPerson, ServerID: "id-person"},
	}
}

func exposedNames(s Scope) []string {
	out := make([]string, 0, len(s.Exposed))
	for _, e := range s.Exposed {
		out = append(out, e.ModelName)
	}
	slices.Sort(out)
	return out
}

func TestTwoServersWithOneNameAreGivenPrefixedNamesOnlyForTheSharedName(t *testing.T) {
	got := exposedNames(Config{}.Scope(twoServers()))
	want := []string{toolAsk, srvShared + "__" + toolSearch, srvPerson + "__" + toolSearch}
	if !slices.Equal(got, want) {
		t.Fatalf("names %v, want %v", got, want)
	}
}

func TestToolsThatDoNotCollideKeepTheirNames(t *testing.T) {
	tools := []GatewayTool{{Name: toolSearch, ServerName: srvShared}, {Name: toolAsk, ServerName: srvPerson}}
	if got := exposedNames(Config{}.Scope(tools)); !slices.Equal(got, []string{toolAsk, toolSearch}) {
		t.Fatalf("names %v, want the plain names", got)
	}
}

func TestADeclaredServerAndToolIsTheOnlyOneExposedAndKeepsItsName(t *testing.T) {
	scope := Config{Enabled: []string{srvPerson + "/" + toolSearch}}.Scope(twoServers())

	if got := exposedNames(scope); !slices.Equal(got, []string{toolSearch}) {
		t.Fatalf("names %v, want just search", got)
	}
	if scope.Exposed[0].Tool.ServerName != srvPerson {
		t.Fatalf("exposed tool is on %q, want %q", scope.Exposed[0].Tool.ServerName, srvPerson)
	}
}

func TestABareNameTwoServersOfferIsAmbiguousAndNotExposed(t *testing.T) {
	cfg := Config{Enabled: []string{toolSearch, toolAsk}}
	scope := cfg.Scope(twoServers())

	if got := exposedNames(scope); !slices.Equal(got, []string{toolAsk}) {
		t.Fatalf("names %v, want only ask", got)
	}
	if !slices.Equal(scope.Ambiguous[toolSearch], []string{srvShared, srvPerson}) {
		t.Fatalf("ambiguous %v, want search offered by both servers", scope.Ambiguous)
	}
	if missing := cfg.MissingDeclared(twoServers()); !slices.Equal(missing, []string{toolSearch}) {
		t.Fatalf("missing %v, want the ambiguous entry", missing)
	}
}

func TestADisabledEntryTurnsOffABareNameEverywhereOrOneServersTool(t *testing.T) {
	if got := exposedNames(Config{Disabled: []string{toolSearch}}.Scope(twoServers())); !slices.Equal(got, []string{toolAsk}) {
		t.Fatalf("bare disabled: %v", got)
	}
	got := exposedNames(Config{Disabled: []string{srvShared + "/" + toolSearch}}.Scope(twoServers()))
	if !slices.Equal(got, []string{toolAsk, toolSearch}) {
		t.Fatalf("server-qualified disabled: %v", got)
	}
}

func TestEachCallReachesItsOwnServerUnderThePrefixedName(t *testing.T) {
	gw := newScopedGateway(t, twoServers())
	s := connect(t, Config{Gateway: gw.URL}, turn.NewRegistry())

	for _, name := range []string{srvPerson + "__" + toolSearch, srvShared + "__" + toolSearch} {
		res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", name, err, res)
		}
	}

	want := []string{srvPerson + "|" + toolSearch, srvShared + "|" + toolSearch}
	if got := gw.called(); !slices.Equal(got, want) {
		t.Fatalf("gateway saw %v, want %v: the server is named and the prefix is removed", got, want)
	}
}

func TestAPerPersonCallNeverNamesTheSharedKeyServer(t *testing.T) {
	gw := newScopedGateway(t, twoServers())
	s := connect(t, Config{Gateway: gw.URL, Enabled: []string{srvPerson + "/" + toolSearch}}, turn.NewRegistry())

	if _, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: toolSearch, Arguments: map[string]any{}}); err != nil {
		t.Fatal(err)
	}

	if got := gw.called(); !slices.Equal(got, []string{srvPerson + "|" + toolSearch}) {
		t.Fatalf("gateway saw %v, want one call for the per-person server", got)
	}
}

func TestAnAmbiguousBareNameIsNotOfferedAndNoCallIsRouted(t *testing.T) {
	gw := newScopedGateway(t, twoServers())
	s := connect(t, Config{Gateway: gw.URL, Enabled: []string{toolSearch}}, turn.NewRegistry())

	if got := names(t, s); len(got) != 0 {
		t.Fatalf("tools offered %v, want none", got)
	}
	if res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: toolSearch, Arguments: map[string]any{}}); err == nil && !res.IsError {
		t.Fatalf("an ambiguous tool ran: %+v", res)
	}
	if got := gw.called(); len(got) != 0 {
		t.Fatalf("gateway saw %v, want no call", got)
	}
}
