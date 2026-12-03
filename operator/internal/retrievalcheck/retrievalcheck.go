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

// Package retrievalcheck checks that an external retrieval engine meets the retrieval contract well
// enough to serve a RAGSource: its MCP endpoint lists the search tool with a query input, and one
// probe query is answered with structured passages. It is a readiness check, not the conformance
// suite (query-service-go/conformance), which proves the whole contract against an engine in CI.
package retrievalcheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ProbeQuery is the one question an external engine is asked. It is no real question: an engine with
// nothing that matches answers with no passages, which is an answer.
const ProbeQuery = "kubemoot readiness check"

// timeout is the safety net for the whole check.
const timeout = 30 * time.Second

// Checker checks an external engine.
type Checker struct {
	// HTTPClient reaches the engine; a default client when nil.
	HTTPClient *http.Client
}

// Check connects to the engine at url, lists its tools and runs one probe query through tool. The
// error says what the engine lacks.
func (c *Checker) Check(ctx context.Context, url, tool string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "kubemoot-operator", Version: "readiness"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: url, HTTPClient: c.HTTPClient}, nil)
	if err != nil {
		return fmt.Errorf("the engine does not answer as an MCP server at %s: %w", url, err)
	}
	defer func() { _ = session.Close() }()
	if err := checkTool(ctx, session, tool); err != nil {
		return err
	}
	return probe(ctx, session, tool)
}

// checkTool is nil when the engine lists the tool and the tool takes a query.
func checkTool(ctx context.Context, session *mcp.ClientSession, tool string) error {
	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		return fmt.Errorf("tools/list failed: %w", err)
	}
	for _, t := range listed.Tools {
		if t.Name != tool {
			continue
		}
		if !takesQuery(t.InputSchema) {
			return fmt.Errorf("tool %q has no string input named query", tool)
		}
		return nil
	}
	return fmt.Errorf("the engine lists no tool named %q", tool)
}

// takesQuery reports whether the input schema has a string property "query".
func takesQuery(schema any) bool {
	raw, err := json.Marshal(schema)
	if err != nil {
		return false
	}
	var s struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
	}
	return json.Unmarshal(raw, &s) == nil && s.Properties["query"].Type == "string"
}

// probe asks the tool one question and checks the answer is structured passages.
func probe(ctx context.Context, session *mcp.ClientSession, tool string) error {
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: map[string]any{"query": ProbeQuery, "top_k": 1}})
	if err != nil {
		return fmt.Errorf("the probe query failed: %w", err)
	}
	if result.IsError {
		return fmt.Errorf("the probe query was answered with a tool error: %s", firstText(result))
	}
	if err := checkPassages(result.StructuredContent); err != nil {
		return fmt.Errorf("the probe answer does not meet the retrieval contract: %w", err)
	}
	return nil
}

func firstText(r *mcp.CallToolResult) string {
	for _, c := range r.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			return t.Text
		}
	}
	return ""
}

// checkPassages is nil when the structured answer is {passages: [{text, source, score}]}.
func checkPassages(structured any) error {
	if structured == nil {
		return errors.New("no structuredContent: the answer must carry passages")
	}
	raw, err := json.Marshal(structured)
	if err != nil {
		return err
	}
	var answer struct {
		Passages *[]struct {
			Text   *string  `json:"text"`
			Source *string  `json:"source"`
			Score  *float64 `json:"score"`
		} `json:"passages"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil || answer.Passages == nil {
		return errors.New("structuredContent has no passages list")
	}
	for i, p := range *answer.Passages {
		if p.Text == nil || p.Source == nil || p.Score == nil {
			return fmt.Errorf("passage %d lacks text, source or score", i+1)
		}
	}
	return nil
}
