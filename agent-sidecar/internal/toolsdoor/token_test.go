package toolsdoor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/kubemoot/kubemoot/agent-sidecar/internal/turn"
)

// restGateway records the Authorization header and the _meta of each request to the REST routes.
type restGateway struct {
	mu    sync.Mutex
	auths []string
	metas []map[string]string
}

func (g *restGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.auths = append(g.auths, r.Header.Get("Authorization"))
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte(`{"tools":[{"name":"read","serverName":"ws","workspace":true}]}`))
		return
	}
	var body struct {
		Meta map[string]string `json:"_meta"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	g.metas = append(g.metas, body.Meta)
	_, _ = w.Write([]byte(`{"content":"ok"}`))
}

func TestTheRestRoutesCarryTheTokenReadForEachRequest(t *testing.T) {
	ctx := context.Background()
	rest := &restGateway{}
	srv := httptest.NewServer(rest)
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "token")
	writeToken := func(v string) {
		if err := os.WriteFile(file, []byte(v+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeToken("first")
	d := New(Config{Gateway: srv.URL, TokenFile: file}, turn.NewRegistry(), nil)

	tools, err := d.List(ctx)
	if err != nil || len(tools) != 1 || !tools[0].Workspace {
		t.Fatalf("tools = %+v, err %v", tools, err)
	}
	writeToken("renewed")
	if _, failed, err := d.call(ctx, "ws", "read", nil, nil); failed || err != nil {
		t.Fatalf("call failed=%v err=%v", failed, err)
	}
	if want := []string{"Bearer first", "Bearer renewed"}; !slices.Equal(rest.auths, want) {
		t.Errorf("authorization = %v, want %v", rest.auths, want)
	}
}

func TestOnlyAWorkspaceToolCallNamesTheTurnsFolder(t *testing.T) {
	registry := turn.NewRegistry()
	meter := registry.Open("k", turn.Info{ThreadID: "thread-1"})
	for crew, want := range map[string]string{"crew": "ns/crew/thread-1/", "": "ns/nocrew/thread-1/"} {
		d := New(Config{Namespace: "ns", Crew: crew}, registry, nil)
		if got := d.callMeta(meter, GatewayTool{Workspace: true})[metaWorkspacePrefix]; got != want {
			t.Errorf("crew %q: folder = %q, want %q", crew, got, want)
		}
		if got := d.callMeta(meter, GatewayTool{}); got != nil {
			t.Errorf("another tool carries %v", got)
		}
		if got := d.callMeta(nil, GatewayTool{Workspace: true}); got != nil {
			t.Errorf("a call outside a turn carries %v", got)
		}
	}
}
