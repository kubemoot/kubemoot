/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package retrievalcheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	toolName    = "docs_search"
	keyType     = "type"
	keyPassages = "passages"
)

// engine serves one tool at /mcp with the handler's behavior and returns its URL.
func engine(t *testing.T, tool *mcp.Tool, handler mcp.ToolHandler) string {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "fake-engine", Version: "1"}, nil)
	if tool != nil {
		srv.AddTool(tool, handler)
	}
	ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, DisableLocalhostProtection: true}))
	t.Cleanup(ts.Close)
	return ts.URL
}

func searchTool(name string) *mcp.Tool {
	return &mcp.Tool{
		Name:        name,
		InputSchema: map[string]any{keyType: "object", "properties": map[string]any{"query": map[string]any{keyType: "string"}}},
	}
}

func answer(structured any, isErr bool) mcp.ToolHandler {
	return func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			IsError: isErr, StructuredContent: structured,
			Content: []mcp.Content{&mcp.TextContent{Text: "text answer"}},
		}, nil
	}
}

func good() map[string]any {
	return map[string]any{keyPassages: []any{map[string]any{"text": "t", "source": "a.md", "score": 0.5}}}
}

func TestAnEngineThatMeetsTheContractPasses(t *testing.T) {
	url := engine(t, searchTool(toolName), answer(good(), false))
	if err := (&Checker{}).Check(context.Background(), url, toolName); err != nil {
		t.Fatal(err)
	}
}

func TestAnEngineWithNoPassagesAnswersAProbe(t *testing.T) {
	url := engine(t, searchTool(toolName), answer(map[string]any{keyPassages: []any{}}, false))
	if err := (&Checker{}).Check(context.Background(), url, toolName); err != nil {
		t.Errorf("an empty answer is an answer: %v", err)
	}
}

func TestAnEngineThatFallsShortSaysWhere(t *testing.T) {
	noQuery := &mcp.Tool{Name: toolName, InputSchema: map[string]any{keyType: "object", "properties": map[string]any{"q": map[string]any{keyType: "string"}}}}
	cases := map[string]struct {
		url  string
		tool string
		want string
	}{
		"no such tool":           {engine(t, searchTool("other_search"), answer(good(), false)), toolName, "lists no tool named"},
		"no query input":         {engine(t, noQuery, answer(good(), false)), toolName, "no string input named query"},
		"a tool error":           {engine(t, searchTool(toolName), answer(nil, true)), toolName, "tool error"},
		"no structured answer":   {engine(t, searchTool(toolName), answer(nil, false)), toolName, "no structuredContent"},
		"no passages list":       {engine(t, searchTool(toolName), answer(map[string]any{"results": []any{}}, false)), toolName, "no passages list"},
		"a passage without text": {engine(t, searchTool(toolName), answer(map[string]any{keyPassages: []any{map[string]any{"source": "a", "score": 1}}}, false)), toolName, "lacks text, source or score"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := (&Checker{}).Check(context.Background(), c.url, c.tool)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want it to say %q", err, c.want)
			}
		})
	}
}

func TestAnAddressThatIsNotAnMCPServerFails(t *testing.T) {
	plain := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(plain.Close)
	if err := (&Checker{}).Check(context.Background(), plain.URL, toolName); err == nil {
		t.Error("a server that is not MCP passed")
	}
	if err := (&Checker{}).Check(context.Background(), "http://127.0.0.1:1", toolName); err == nil {
		t.Error("an address nobody listens on passed")
	}
}
