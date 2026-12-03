package conformance

import (
	"math"
	"os"
	"testing"
)

// TestEndpoint holds a running engine to the contract: set KUBEMOOT_CONFORMANCE_ENDPOINT to its MCP
// endpoint and KUBEMOOT_CONFORMANCE_TOOL to its tool name. The engine must serve Corpus (the fixture in
// cmd/qs-conformance-fixture loads it into PostgreSQL and serves the embeddings). CI runs it against the
// Go and the Python query service.
func TestEndpoint(t *testing.T) {
	endpoint := os.Getenv("KUBEMOOT_CONFORMANCE_ENDPOINT")
	if endpoint == "" {
		t.Skip("KUBEMOOT_CONFORMANCE_ENDPOINT is not set")
	}
	tool := os.Getenv("KUBEMOOT_CONFORMANCE_TOOL")
	if tool == "" {
		t.Fatal("KUBEMOOT_CONFORMANCE_TOOL is not set")
	}
	Run(t, Config{Endpoint: endpoint, Tool: tool})
}

func TestEmbeddingIsDeterministicAndUnitLength(t *testing.T) {
	a, b := Embed("How do I restart a Pod?"), Embed("how do i restart a pod?")
	if Cosine(a, b) < 0.999999 {
		t.Errorf("the same words embed differently: %v %v", a, b)
	}
	if math.Abs(Cosine(Embed("pod deployment"), Embed("pod"))-0.7071) > 0.001 {
		t.Error("the embedding is not the keyword count the thresholds are written for")
	}
	for _, v := range Embed("unrelated") {
		if v != 0 {
			t.Fatal("a text that names no object must embed as zero")
		}
	}
	if len(Embed("x")) != Dimensions {
		t.Error("Dimensions does not match Embed")
	}
}
