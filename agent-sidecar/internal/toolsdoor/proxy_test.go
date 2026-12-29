package toolsdoor

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kubemoot/kubemoot/agent-sidecar/internal/turn"
)

const (
	allowedToken = "token-allowed"
	listedEcho   = "a__echo"
	toolEcho     = "echo"
	serverA      = "a"
)

// fakeProxy is a tool gateway proxy: MCP over streamable HTTP behind a token check, listing a__echo and
// ping, and recording the tokens it saw and the tool names it was called by.
type fakeProxy struct {
	*httptest.Server
	mu     sync.Mutex
	tokens []string
	called []string
	rest   int
}

func newFakeProxy(t *testing.T) *fakeProxy {
	t.Helper()
	p := &fakeProxy{}
	srv := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "1"}, nil)
	schema := map[string]any{"type": "object"}
	handler := func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		p.mu.Lock()
		p.called = append(p.called, req.Params.Name)
		p.mu.Unlock()
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok " + req.Params.Name}}}, nil
	}
	srv.AddTool(&mcp.Tool{Name: listedEcho, InputSchema: schema, Meta: mcp.Meta{metaServer: serverA, metaTool: toolEcho},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, handler)
	srv.AddTool(&mcp.Tool{Name: "ping", InputSchema: schema, Meta: mcp.Meta{metaServer: "b", metaTool: "ping"}}, handler)
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("/tools", func(http.ResponseWriter, *http.Request) {
		p.mu.Lock()
		p.rest++
		p.mu.Unlock()
	})
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		p.mu.Lock()
		p.tokens = append(p.tokens, auth)
		p.mu.Unlock()
		if auth != "Bearer "+allowedToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	})
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	return p
}

func tokenFile(t *testing.T, value string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte(value+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func proxyDoor(p *fakeProxy, file string) *Door {
	return New(Config{Gateway: p.URL, TokenFile: file, ViaProxy: true, RequireTurn: false}, turn.NewRegistry(), nil)
}

func TestWithATokenFileToolsAreListedThroughTheProxyWithTheirServers(t *testing.T) {
	p := newFakeProxy(t)
	tools, err := proxyDoor(p, tokenFile(t, allowedToken)).List(context.Background())
	if err != nil || len(tools) != 2 {
		t.Fatalf("tools = %v, err = %v", tools, err)
	}
	if tools[0].Name != toolEcho || tools[0].ServerName != serverA || !tools[0].Reusable() {
		t.Errorf("first tool = %+v", tools[0])
	}
	if tools[1].Name != "ping" || tools[1].ServerName != "b" || tools[1].Reusable() {
		t.Errorf("second tool = %+v", tools[1])
	}
	if p.rest != 0 {
		t.Errorf("%d REST requests in proxy mode", p.rest)
	}
}

func TestACallGoesUnderTheListedNameWithTheToken(t *testing.T) {
	p := newFakeProxy(t)
	d := proxyDoor(p, tokenFile(t, allowedToken))
	if _, err := d.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	text, failed, err := d.call(context.Background(), serverA, toolEcho, []byte(`{"x":"1"}`), map[string]string{"timeZone": "UTC"})
	if err != nil || failed || text != "ok "+listedEcho {
		t.Fatalf("text %q failed %v err %v", text, failed, err)
	}
	if len(p.called) != 1 || p.called[0] != listedEcho {
		t.Errorf("called %v", p.called)
	}
	for _, tok := range p.tokens {
		if tok != "Bearer "+allowedToken {
			t.Errorf("a request carried %q", tok)
		}
	}
}

func TestTheTokenIsReadForEachRequestSoARenewedTokenIsUsed(t *testing.T) {
	p := newFakeProxy(t)
	file := tokenFile(t, "token-stale")
	d := proxyDoor(p, file)
	if _, err := d.List(context.Background()); err == nil {
		t.Fatal("a stale token listed tools")
	}
	if err := os.WriteFile(file, []byte(allowedToken), 0o600); err != nil {
		t.Fatal(err)
	}
	tools, err := d.List(context.Background())
	if err != nil || len(tools) != 2 {
		t.Fatalf("the renewed token was not used: %v %v", tools, err)
	}
}

func TestARefusedCallIsAFailedCallThatSaysSo(t *testing.T) {
	p := newFakeProxy(t)
	text, failed, err := proxyDoor(p, tokenFile(t, "garbage")).call(context.Background(), serverA, toolEcho, nil, nil)
	if err != nil || !failed || !strings.Contains(text, toolEcho) {
		t.Errorf("text %q failed %v err %v", text, failed, err)
	}
	if len(p.called) != 0 {
		t.Errorf("a refused call reached a tool: %v", p.called)
	}
}

func TestAnUnreadableTokenFileSendsNoRequest(t *testing.T) {
	p := newFakeProxy(t)
	d := proxyDoor(p, filepath.Join(t.TempDir(), "absent"))
	if _, err := d.List(context.Background()); err == nil {
		t.Error("listed with no token")
	}
	if _, failed, _ := d.call(context.Background(), serverA, toolEcho, nil, nil); !failed {
		t.Error("called with no token")
	}
	if len(p.tokens) != 0 {
		t.Errorf("requests left without a token: %v", p.tokens)
	}
}

func TestWithoutATokenFileTheRestRoutesAreUsed(t *testing.T) {
	gw := gateway(t)
	d := New(Config{Gateway: gw.URL}, turn.NewRegistry(), nil)
	if d.viaProxy() {
		t.Fatal("proxy mode without a token file")
	}
	tools, err := d.List(context.Background())
	if err != nil || len(tools) != 3 {
		t.Errorf("tools %v err %v", tools, err)
	}
}

func TestAToolNamedServerUnderscoresToolIsSplitWhenNoMetaSaysOtherwise(t *testing.T) {
	g := gatewayToolOf(&mcp.Tool{Name: "b__echo"})
	if g.ServerName != "b" || g.Name != toolEcho {
		t.Errorf("%+v", g)
	}
	bare := gatewayToolOf(&mcp.Tool{Name: "search_tools"})
	if bare.ServerName != "" || bare.Name != "search_tools" {
		t.Errorf("%+v", bare)
	}
}
