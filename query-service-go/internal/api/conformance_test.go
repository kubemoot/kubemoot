package api

import (
	"context"
	"net/http/httptest"
	"sort"
	"testing"

	"github.com/kubemoot/kubemoot/query-service-go/conformance"
	"github.com/kubemoot/kubemoot/query-service-go/internal/pgstore"
	"github.com/kubemoot/kubemoot/query-service-go/internal/registry"
)

// corpusBackend is a vector store holding the conformance corpus, searched by cosine similarity.
type corpusBackend struct{}

func (corpusBackend) Search(_ context.Context, _ *registry.Entry, vec []float64, topK int, th *float64) ([]pgstore.Row, error) {
	var rows []pgstore.Row
	for _, p := range conformance.Corpus {
		score := conformance.Cosine(vec, conformance.Embed(p.Text))
		if score <= 0 || (th != nil && score < *th) {
			continue
		}
		md := map[string]any{"file_path": p.Path}
		if p.Link != "" {
			md["repo_url"], md["ref"], md["repo_path"] = p.Link, "main", p.Path
		}
		rows = append(rows, pgstore.Row{Content: p.Text, Metadata: md, Score: score})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Score > rows[j].Score })
	return rows[:min(topK, len(rows))], nil
}

func (corpusBackend) Count(context.Context, *registry.Entry) (int64, error) {
	return int64(len(conformance.Corpus)), nil
}
func (corpusBackend) Ping(context.Context, *registry.Entry) error { return nil }

type corpusEmbedder struct{}

func (corpusEmbedder) Embed(_ context.Context, _, _, text string) ([]float64, error) {
	return conformance.Embed(text), nil
}
func (corpusEmbedder) Ping(context.Context, string) error { return nil }

// The Go query service meets the retrieval contract: the same suite CI runs against the running
// services, here against the handler with the corpus in memory.
func TestTheGoEngineMeetsTheRetrievalContract(t *testing.T) {
	r := newRig(t)
	r.h.Embedder, r.h.Store = corpusEmbedder{}, corpusBackend{}
	srv := httptest.NewServer(r.h.Routes())
	t.Cleanup(srv.Close)

	conformance.Run(t, conformance.Config{Endpoint: srv.URL + "/sources/docs/mcp", Tool: "docs_search"})
}
