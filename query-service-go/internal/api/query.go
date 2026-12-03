package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"time"

	"github.com/kubemoot/kubemoot/query-service-go/internal/embed"
	"github.com/kubemoot/kubemoot/query-service-go/internal/metrics"
	"github.com/kubemoot/kubemoot/query-service-go/internal/pgstore"
	"github.com/kubemoot/kubemoot/query-service-go/internal/registry"
	"github.com/kubemoot/kubemoot/query-service-go/internal/rerank"
)

// queryTimeout is a safety net for a query that never settles; callers give up sooner.
const queryTimeout = 30 * time.Second

// Result is one hit in a query answer.
type Result struct {
	Content  string         `json:"content"`
	Metadata map[string]any `json:"metadata"`
	Score    float64        `json:"score"`
	// VectorScore is the score of the vector search, present when the source reranks and Score is
	// the reranker's.
	VectorScore *float64 `json:"vector_score,omitempty"`
}

// QueryResponse is a query answer.
type QueryResponse struct {
	Query           string   `json:"query"`
	Results         []Result `json:"results"`
	Collection      string   `json:"collection"`
	EmbeddingTimeMS int64    `json:"embedding_time_ms"`
	SearchTimeMS    int64    `json:"search_time_ms"`
	// RerankTimeMS is the time the reranker took, present when the source reranks.
	RerankTimeMS *int64 `json:"rerank_time_ms,omitempty"`
}

// failure is a failed search with the HTTP status /query answers it with.
type failure struct {
	status int
	detail string
}

func (h *Handler) query(w http.ResponseWriter, r *http.Request, e *registry.Entry) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil {
		writeBodyError(w, err)
		return
	}
	req, problems := ParseQuery(body)
	if len(problems) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": problems})
		return
	}
	resp, fail := h.runSearch(r.Context(), e, req)
	if fail != nil {
		writeDetail(w, fail.status, fail.detail)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// runSearch is the one search the /query route and the MCP search tool both answer
// through: it counts the request, embeds the question, searches, and counts the outcome.
func (h *Handler) runSearch(ctx context.Context, e *registry.Entry, req QueryRequest) (*QueryResponse, *failure) {
	counters := h.Metrics.For(e.Name)
	counters.Requests.Inc()
	if why := h.notReady(e); why != "" {
		counters.Errors.Inc()
		return nil, &failure{http.StatusServiceUnavailable, why}
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	resp, err := h.search(ctx, e, req, counters)
	if err != nil {
		counters.Errors.Inc()
		return nil, h.describe(e, err)
	}
	counters.Successes.Inc()
	h.Log.Info("query answered", "source", e.Name, "queryChars", len(req.Query), "results", len(resp.Results),
		"embedMs", resp.EmbeddingTimeMS, "searchMs", resp.SearchTimeMS)
	return resp, nil
}

// notReady is why the source is held back, empty when it is served.
func (h *Handler) notReady(e *registry.Entry) string {
	if h.Fingerprints == nil {
		return ""
	}
	return h.Fingerprints.NotReady(e.Name)
}

// search embeds the question and runs the similarity query, timing each step.
func (h *Handler) search(ctx context.Context, e *registry.Entry, req QueryRequest,
	counters metrics.Source) (*QueryResponse, error) {
	topK := e.TopK(h.DefaultTopK)
	if req.TopK != nil {
		topK = *req.TopK
	}
	start := time.Now()
	vec, err := h.Embedder.Embed(ctx, e.Embedding.Endpoint, e.Embedding.Model, req.Query)
	if err != nil {
		return nil, err
	}
	embedMS := time.Since(start).Milliseconds()
	counters.EmbedMS.Add(float64(embedMS))

	fetch := topK
	if e.Rerank != nil {
		fetch = min(max(e.Rerank.Candidates, topK), registry.MaxTopK)
	}
	start = time.Now()
	rows, err := h.Store.Search(ctx, e, vec, fetch, req.Threshold)
	if err != nil {
		return nil, err
	}
	searchMS := time.Since(start).Milliseconds()
	counters.SearchMS.Add(float64(searchMS))

	resp := &QueryResponse{
		Query: req.Query, Results: toResults(rows), Collection: e.VectorStore.Collection,
		EmbeddingTimeMS: embedMS, SearchTimeMS: searchMS,
	}
	if e.Rerank != nil {
		if err := h.rerank(ctx, e, req.Query, topK, resp, counters); err != nil {
			return nil, err
		}
	}
	return resp, nil
}

// rerank reorders the candidates of a response by the cross-encoder's score and keeps the best topK.
// The vector score moves to vector_score and the reranker's becomes the score.
func (h *Handler) rerank(ctx context.Context, e *registry.Entry, query string, topK int, resp *QueryResponse,
	counters metrics.Source) error {
	if len(resp.Results) == 0 {
		zero := int64(0)
		resp.RerankTimeMS = &zero
		return nil
	}
	docs := make([]string, len(resp.Results))
	for i, r := range resp.Results {
		docs[i] = r.Content
	}
	start := time.Now()
	scores, err := h.Reranker.Rerank(ctx, *e.Rerank, query, docs)
	if err != nil {
		counters.RerankErrors.Inc()
		return err
	}
	ms := time.Since(start).Milliseconds()
	counters.RerankMS.Add(float64(ms))
	resp.RerankTimeMS = &ms
	resp.Results = reorder(resp.Results, scores, topK)
	return nil
}

// reorder puts the results in the order of their rerank scores, best first, and keeps topK of them.
func reorder(results []Result, scores []rerank.Score, topK int) []Result {
	sort.SliceStable(scores, func(i, j int) bool { return scores[i].Score > scores[j].Score })
	out := make([]Result, 0, min(topK, len(scores)))
	for _, s := range scores[:min(topK, len(scores))] {
		r := results[s.Index]
		vector := r.Score
		r.VectorScore, r.Score = &vector, s.Score
		out = append(out, r)
	}
	return out
}

func toResults(rows []pgstore.Row) []Result {
	out := make([]Result, len(rows))
	for i, row := range rows {
		out[i] = Result{Content: row.Content, Metadata: row.Metadata, Score: row.Score}
	}
	return out
}

// describe turns a failed search into its status and detail: 404 when the table is not
// there yet, 502 when the embedding server failed, 500 for anything else. Failures
// other than a missing table are logged here, with their detail.
func (h *Handler) describe(e *registry.Entry, err error) *failure {
	var unavailable *embed.UnavailableError
	var rerankErr *rerank.Error
	switch {
	case errors.Is(err, pgstore.ErrNoTable):
		return &failure{http.StatusNotFound, notFoundDetail(e.VectorStore.Collection)}
	case errors.Is(err, context.DeadlineExceeded):
		h.Log.Error("query timed out", "source", e.Name)
		return &failure{http.StatusGatewayTimeout, "Query timed out"}
	case errors.As(err, &rerankErr):
		h.Log.Error("rerank service error", "source", e.Name, "error", err)
		return &failure{http.StatusBadGateway, err.Error()}
	case errors.As(err, &unavailable):
		h.Log.Error("embedding service error", "source", e.Name, "error", err)
		return &failure{http.StatusBadGateway, err.Error()}
	}
	h.Log.Error("query failed", "source", e.Name, "error", err)
	return &failure{http.StatusInternalServerError, err.Error()}
}

func notFoundDetail(collection string) string {
	return fmt.Sprintf("Collection '%s' not found. Has indexing completed?", collection)
}

// writeBodyError answers a request body that could not be read: 413 when it is over the
// limit, 400 for any other read failure (a client that went away, a broken stream).
func writeBodyError(w http.ResponseWriter, err error) {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		writeDetail(w, http.StatusRequestEntityTooLarge, "Request body too large")
		return
	}
	writeDetail(w, http.StatusBadRequest, "Could not read the request body")
}
