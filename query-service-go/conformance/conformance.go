package conformance

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Config says which engine to hold to the contract.
type Config struct {
	// Endpoint is the engine's MCP endpoint (streamable HTTP).
	Endpoint string
	// Tool is the engine's search tool name; <source>_search by the contract.
	Tool string
}

const (
	callTimeout = 30 * time.Second
	argQuery    = "query"
	argTopK     = "top_k"
	argFloor    = "threshold"
	wordPod     = "pod"
)

// Run holds the engine at cfg.Endpoint to the retrieval contract. The engine must serve Corpus with the
// embedding Embed. Each requirement is a subtest, so a failure names the clause it breaks.
func Run(t *testing.T, cfg Config) {
	t.Helper()
	session := connect(t, cfg)
	t.Run("lists the search tool with query, top_k and threshold", func(t *testing.T) { listsTheTool(t, session, cfg) })
	t.Run("answers with structured passages best first", func(t *testing.T) { structuredAnswer(t, session, cfg) })
	t.Run("top_k limits the passages", func(t *testing.T) { topKLimits(t, session, cfg) })
	t.Run("threshold is a floor on the score", func(t *testing.T) { thresholdFloors(t, session, cfg) })
	t.Run("a passage carries its source path and its link when it has one",
		func(t *testing.T) { sourceAndLink(t, session, cfg) })
	t.Run("a question that matches nothing is an answer with no passages",
		func(t *testing.T) { nothingMatches(t, session, cfg) })
	t.Run("also answers in text for clients without structured output", func(t *testing.T) { textAnswer(t, session, cfg) })
	t.Run("bad arguments are tool errors, not protocol errors", func(t *testing.T) { badArguments(t, session, cfg) })
}

func connect(t *testing.T, cfg Config) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "kubemoot-conformance", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: cfg.Endpoint}, nil)
	if err != nil {
		t.Fatalf("the engine does not answer as an MCP server at %s: %v", cfg.Endpoint, err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// call runs the tool and returns its result; a protocol error fails the test.
func call(t *testing.T, s *mcp.ClientSession, cfg Config, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: cfg.Tool, Arguments: args})
	if err != nil {
		t.Fatalf("%v: a bad call must be answered as a tool error, not a protocol error", err)
	}
	return res
}

type answered struct {
	Passages []struct {
		Text     string         `json:"text"`
		Source   string         `json:"source"`
		Link     string         `json:"link"`
		Score    float64        `json:"score"`
		Metadata map[string]any `json:"metadata"`
	} `json:"passages"`
}

// passages is the structured answer of a call that must have succeeded.
func passages(t *testing.T, s *mcp.ClientSession, cfg Config, args map[string]any) answered {
	t.Helper()
	res := call(t, s, cfg, args)
	if res.IsError {
		t.Fatalf("the call %v was answered with a tool error: %s", args, text(res))
	}
	if res.StructuredContent == nil {
		t.Fatalf("the call %v has no structuredContent", args)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var out answered
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("structuredContent is not {passages: [...]}: %v", err)
	}
	return out
}

func text(res *mcp.CallToolResult) string {
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			return tc.Text
		}
	}
	return ""
}

func listsTheTool(t *testing.T, s *mcp.ClientSession, cfg Config) {
	listed, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listed.Tools {
		if tool.Name != cfg.Tool {
			continue
		}
		raw, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Properties map[string]struct {
				Type string `json:"type"`
			} `json:"properties"`
			Required []string `json:"required"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{argQuery: "string", argTopK: "integer", argFloor: "number"}
		for name, typ := range want {
			if schema.Properties[name].Type != typ && !anyOfHas(raw, name, typ) {
				t.Errorf("input %q is not declared as %s (schema %s)", name, typ, raw)
			}
		}
		if len(schema.Required) != 1 || schema.Required[0] != argQuery {
			t.Errorf("required = %v, want only query", schema.Required)
		}
		return
	}
	t.Fatalf("the engine lists no tool named %q", cfg.Tool)
}

// anyOfHas is true when an optional input is declared as anyOf [type, null], which some engines write.
func anyOfHas(raw []byte, name, typ string) bool {
	var s struct {
		Properties map[string]struct {
			AnyOf []struct {
				Type string `json:"type"`
			} `json:"anyOf"`
		} `json:"properties"`
	}
	if json.Unmarshal(raw, &s) != nil {
		return false
	}
	for _, branch := range s.Properties[name].AnyOf {
		if branch.Type == typ {
			return true
		}
	}
	return false
}

func structuredAnswer(t *testing.T, s *mcp.ClientSession, cfg Config) {
	got := passages(t, s, cfg, map[string]any{argQuery: "how do I restart a pod", argTopK: 4})
	if len(got.Passages) == 0 || !strings.Contains(got.Passages[0].Text, "pod is the smallest") {
		t.Fatalf("the best passage for a question about pods is not the pods passage: %+v", got.Passages)
	}
	for i := 1; i < len(got.Passages); i++ {
		if got.Passages[i].Score > got.Passages[i-1].Score {
			t.Errorf("passages are not best first: %v then %v", got.Passages[i-1].Score, got.Passages[i].Score)
		}
	}
	for i, p := range got.Passages {
		if p.Text == "" || p.Source == "" {
			t.Errorf("passage %d lacks text or source: %+v", i+1, p)
		}
	}
}

func topKLimits(t *testing.T, s *mcp.ClientSession, cfg Config) {
	for _, k := range []int{1, 2} {
		got := passages(t, s, cfg, map[string]any{argQuery: "pod deployment secret service", argTopK: k})
		if len(got.Passages) > k || len(got.Passages) == 0 {
			t.Errorf("top_k=%d returned %d passages", k, len(got.Passages))
		}
	}
}

func thresholdFloors(t *testing.T, s *mcp.ClientSession, cfg Config) {
	// "pod deployment" is as like the pods passage as the deployments one (0.707); a floor of 0.9 drops both.
	open := passages(t, s, cfg, map[string]any{argQuery: "pod deployment", argTopK: 4, argFloor: 0.0})
	high := passages(t, s, cfg, map[string]any{argQuery: "pod deployment", argTopK: 4, argFloor: 0.9})
	if len(open.Passages) < 2 {
		t.Fatalf("a floor of 0 returned %d passages for a question about two objects", len(open.Passages))
	}
	if len(high.Passages) != 0 {
		t.Errorf("a floor of 0.9 kept %d passages that score about 0.71", len(high.Passages))
	}
	exact := passages(t, s, cfg, map[string]any{argQuery: wordPod, argTopK: 4, argFloor: 0.9})
	for _, p := range exact.Passages {
		if p.Score < 0.9 {
			t.Errorf("a passage scoring %v passed a floor of 0.9", p.Score)
		}
	}
	if len(exact.Passages) == 0 {
		t.Error("a floor of 0.9 dropped the passage that matches exactly")
	}
}

func sourceAndLink(t *testing.T, s *mcp.ClientSession, cfg Config) {
	got := passages(t, s, cfg, map[string]any{argQuery: "what is a deployment", argTopK: 1})
	if len(got.Passages) != 1 {
		t.Fatalf("got %d passages", len(got.Passages))
	}
	p := got.Passages[0]
	if !strings.HasSuffix(p.Source, "docs/deployments.md") {
		t.Errorf("source = %q, want the path the indexer stored", p.Source)
	}
	if p.Link != "" && !strings.HasPrefix(p.Link, "http") {
		t.Errorf("link = %q is not a web address", p.Link)
	}
}

func nothingMatches(t *testing.T, s *mcp.ClientSession, cfg Config) {
	got := passages(t, s, cfg, map[string]any{argQuery: "completely unrelated words", argTopK: 4, argFloor: 0.5})
	if len(got.Passages) != 0 {
		t.Errorf("a question that matches nothing returned %d passages", len(got.Passages))
	}
}

func textAnswer(t *testing.T, s *mcp.ClientSession, cfg Config) {
	res := call(t, s, cfg, map[string]any{argQuery: wordPod, argTopK: 1})
	if res.IsError || !strings.Contains(text(res), "pod is the smallest") {
		t.Errorf("the text answer lacks the passage: %q", text(res))
	}
}

func badArguments(t *testing.T, s *mcp.ClientSession, cfg Config) {
	cases := map[string]map[string]any{
		"an empty query":       {argQuery: ""},
		"no query":             {argTopK: 2},
		"top_k of zero":        {argQuery: wordPod, argTopK: 0},
		"a threshold above 1":  {argQuery: wordPod, argFloor: 1.5},
		"a negative threshold": {argQuery: wordPod, argFloor: -0.1},
	}
	for name, args := range cases {
		if res := call(t, s, cfg, args); !res.IsError {
			t.Errorf("%s was answered as a success", name)
		}
	}
}
