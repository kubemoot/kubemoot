package toolsdoor

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The keys of a listed tool's _meta: its server, its name at that server and whether that server lists per person.
const (
	metaServer    = "kubemoot.ai/server"
	metaTool      = "kubemoot.ai/tool"
	metaPerPerson = "kubemoot.ai/perPerson"
	metaWorkspace = "kubemoot.ai/workspace"
	// nameSeparator joins a server and a tool in the name a gateway lists when two servers offer one name.
	nameSeparator = "__"
)

// tokenTransport adds the agent's ServiceAccount token to every request. The kubelet renews the file in
// place, so it is read for each request; a token that cannot be read sends no request.
type tokenTransport struct {
	base http.RoundTripper
	file string
}

func (t tokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, err := os.ReadFile(t.file)
	if err != nil {
		return nil, fmt.Errorf("the tool gateway token cannot be read: %w", errors.Unwrap(err))
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return nil, errors.New("the tool gateway token file is empty")
	}
	out := req.Clone(req.Context())
	out.Header.Set("Authorization", "Bearer "+token)
	return t.base.RoundTrip(out)
}

// listedNames remembers the name the gateway lists each tool by, so a call goes under that name.
type listedNames struct {
	mu    sync.RWMutex
	names map[string]string
}

func nameKey(server, name string) string { return server + "\x00" + name }

func (l *listedNames) set(names map[string]string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.names = names
}

func (l *listedNames) get(server, name string) string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if listed, ok := l.names[nameKey(server, name)]; ok {
		return listed
	}
	return name
}

// viaProxy reports whether tools go through the tool gateway's proxy, with the agent's token.
func (d *Door) viaProxy() bool { return d.cfg.ViaProxy && d.cfg.TokenFile != "" && d.cfg.Gateway != "" }

// session opens an MCP session to the proxy's /mcp endpoint. It is short-lived: the token is read for each
// request and a restarted proxy costs the next operation nothing.
func (d *Door) session(ctx context.Context) (*mcp.ClientSession, error) {
	token := tokenTransport{base: d.http.Transport, file: d.cfg.TokenFile}
	client := &http.Client{Timeout: d.http.Timeout, Transport: token}
	transport := &mcp.StreamableClientTransport{Endpoint: d.cfg.Gateway + "/mcp", HTTPClient: client,
		MaxRetries: -1, DisableStandaloneSSE: true}
	return mcp.NewClient(&mcp.Implementation{Name: "agent-sidecar", Version: "1"}, nil).Connect(ctx, transport, nil)
}

// listProxy lists the tools the proxy offers this agent: only those its account may use.
func (d *Door) listProxy(ctx context.Context) ([]GatewayTool, error) {
	cs, err := d.session(ctx)
	if err != nil {
		return nil, fmt.Errorf("the tool gateway refused the agent or is unreachable: %w", err)
	}
	defer func() { _ = cs.Close() }()
	var out []GatewayTool
	names := map[string]string{}
	var cursor string
	for {
		page, err := cs.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if err != nil {
			return nil, err
		}
		for _, t := range page.Tools {
			g := gatewayToolOf(t)
			names[nameKey(g.ServerName, g.Name)] = t.Name
			out = append(out, g)
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	d.listed.set(names)
	return out, nil
}

// gatewayToolOf reads one listed tool: its server and its own name come from _meta, or from the
// server__tool form a gateway uses where two servers offer one name.
func gatewayToolOf(t *mcp.Tool) GatewayTool {
	g := GatewayTool{Name: t.Name, Description: t.Description}
	if schema, ok := t.InputSchema.(map[string]any); ok {
		g.InputSchema = schema
	}
	if t.Annotations != nil && t.Annotations.ReadOnlyHint {
		g.Annotations = map[string]any{"readOnlyHint": true}
	}
	g.Workspace = t.Meta[metaWorkspace] == true
	if server, ok := t.Meta[metaServer].(string); ok && server != "" {
		g.ServerName = server
		if tool, ok := t.Meta[metaTool].(string); ok && tool != "" {
			g.Name = tool
		}
	} else if server, tool, found := strings.Cut(t.Name, nameSeparator); found {
		g.ServerName, g.Name = server, tool
	}
	return g
}

// callProxy calls the tool through the proxy. A refusal is a failed call that says so, as a failing gateway is.
func (d *Door) callProxy(ctx context.Context, server, name string, arguments map[string]any,
	meta map[string]string) (string, bool, error) {
	cs, err := d.session(ctx)
	if err != nil {
		return "the tool gateway refused the call to " + name + " or is unreachable: " + err.Error(), true, nil
	}
	defer func() { _ = cs.Close() }()
	params := &mcp.CallToolParams{Name: d.listed.get(server, name), Arguments: arguments}
	if len(meta) > 0 {
		params.Meta = mcp.Meta{}
		for k, v := range meta {
			params.Meta[k] = v
		}
	}
	res, err := cs.CallTool(ctx, params)
	if err != nil {
		return "the tool gateway did not accept the call to " + name + ": " + err.Error(), true, nil
	}
	return textOf(res), res.IsError, nil
}

// textOf joins the text content of a tool result.
func textOf(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if text, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, text.Text)
		}
	}
	return strings.Join(parts, "\n")
}
