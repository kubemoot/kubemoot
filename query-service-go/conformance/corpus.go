// Package conformance proves that a retrieval engine meets the retrieval contract
// (docs/reference/retrieval-contract.md): the MCP tool <source>_search with the inputs query, top_k and
// threshold, answering with structured passages (text, source path, a link when there is one, score).
//
// Run takes an endpoint, so any engine can be held to it: Kubemoot's Go and Python query services in
// this repository's CI, and an engine you run for RAGSource spec.engine.external. The engine under test
// serves the Corpus below; Embed is the deterministic embedding the fixture's embedding server and the
// in-process engines use, so what the best passage for a question is does not depend on a model.
package conformance

import (
	"math"
	"strings"
)

// Passage is one passage of the corpus an engine under test serves.
type Passage struct {
	// Text is the passage's content.
	Text string
	// Path is where it came from; an engine reports it as the passage's source.
	Path string
	// Link is the address of the document, when the passage has one.
	Link string
}

// Corpus is what an engine under test is loaded with. Each passage is about one Kubernetes object.
var Corpus = []Passage{
	{
		Text: "A pod is the smallest deployable unit: one or more containers that share a network namespace.",
		Path: "docs/pods.md",
	},
	{
		Text: "A deployment keeps a set of identical replicas running and rolls out a new version gradually.",
		Path: "docs/deployments.md", Link: "https://example.org/docs/deployments",
	},
	{
		Text: "A secret holds a small amount of sensitive data such as a password or a token.",
		Path: "docs/secrets.md",
	},
	{
		Text: "A service gives a set of pods one stable address and balances the traffic between them.",
		Path: "docs/services.md",
	},
}

// keywords are the dimensions of the deterministic embedding: a text's vector counts them.
var keywords = []string{wordPod, "deployment", "secret", "service"}

// Dimensions is the size of Embed's vectors.
var Dimensions = len(keywords)

// Embed is the deterministic embedding of a text: how often it names each of the corpus's objects,
// scaled to unit length. A text that names none embeds as the zero vector, which matches nothing.
func Embed(text string) []float64 {
	lower := strings.ToLower(text)
	vec := make([]float64, len(keywords))
	var norm float64
	for i, k := range keywords {
		vec[i] = float64(strings.Count(lower, k))
		norm += vec[i] * vec[i]
	}
	if norm == 0 {
		return vec
	}
	norm = math.Sqrt(norm)
	for i := range vec {
		vec[i] /= norm
	}
	return vec
}

// Cosine is the cosine similarity of two unit-length vectors.
func Cosine(a, b []float64) float64 {
	var dot float64
	for i := range a {
		dot += a[i] * b[i]
	}
	return dot
}
