// Package rerank orders passages by their relevance to a question with a cross-encoder served by a
// model server. Two request shapes are spoken, the ones those servers publish:
//
//   - vllm: POST {endpoint}/v1/rerank with {model, query, documents, top_n}, answered with
//     {results: [{index, relevance_score}]}. This is the Jina and Cohere compatible rerank API of vLLM
//     (https://docs.vllm.ai/en/latest/models/pooling_models/scoring.html, "Cohere Rerank API"); it
//     also answers /rerank and /v2/rerank.
//   - tei: POST {endpoint}/rerank with {query, texts, raw_scores}, answered with [{index, score}], the
//     rerank route of Hugging Face Text Embeddings Inference
//     (https://github.com/huggingface/text-embeddings-inference, docs/openapi.json).
package rerank

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/kubemoot/kubemoot/query-service-go/internal/registry"
)

const (
	rerankTimeout = 60 * time.Second
	maxBody       = 64 << 20
)

// Error means the reranker could not be reached, refused the request, or answered something that is
// not a ranking. The API answers it with 502.
type Error struct{ Err error }

func (e *Error) Error() string { return "Rerank service error: " + e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// Score is the relevance of the document at Index in the request, higher is more relevant.
type Score struct {
	Index int
	Score float64
}

// Client calls rerank servers; one client serves every source.
type Client struct {
	HTTP   *http.Client
	APIKey string
}

// NewClient returns a client with the service's timeout. apiKey is sent as a bearer token when set.
func NewClient(apiKey string) *Client {
	return &Client{HTTP: &http.Client{Timeout: rerankTimeout}, APIKey: apiKey}
}

// Rerank scores every document against the query, in the order of documents. It is an error for the
// server to score fewer or more documents than were sent, or one twice.
func (c *Client) Rerank(ctx context.Context, rr registry.Rerank, query string, documents []string) ([]Score, error) {
	path, body, parse, err := shape(rr, query, documents)
	if err != nil {
		return nil, &Error{err}
	}
	raw, err := c.post(ctx, rr.Endpoint+path, body)
	if err != nil {
		return nil, &Error{err}
	}
	scores, err := parse(raw)
	if err != nil {
		return nil, &Error{err}
	}
	if err := checkRanking(scores, len(documents)); err != nil {
		return nil, &Error{err}
	}
	return scores, nil
}

// shape is the route, the request body and the answer reader of a protocol.
func shape(rr registry.Rerank, query string, documents []string) (path string, body any,
	parse func([]byte) ([]Score, error), err error) {
	switch rr.Protocol {
	case registry.RerankProtocolVLLM:
		body := map[string]any{"model": rr.Model, "query": query, "documents": documents, "top_n": len(documents)}
		return "/v1/rerank", body, parseVLLM, nil
	case registry.RerankProtocolTEI:
		return "/rerank", map[string]any{"query": query, "texts": documents, "raw_scores": false}, parseTEI, nil
	}
	return "", nil, nil, fmt.Errorf("unknown rerank protocol %q", rr.Protocol)
}

func (c *Client) post(ctx context.Context, url string, body any) ([]byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("the reranker answered %d", resp.StatusCode)
	}
	return raw, nil
}

func parseVLLM(raw []byte) ([]Score, error) {
	var out struct {
		Results []struct {
			Index          int      `json:"index"`
			RelevanceScore *float64 `json:"relevance_score"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("the reranker's answer is not a ranking: %w", err)
	}
	scores := make([]Score, 0, len(out.Results))
	for _, r := range out.Results {
		if r.RelevanceScore == nil {
			return nil, errors.New("the reranker's answer has a result without a relevance_score")
		}
		scores = append(scores, Score{Index: r.Index, Score: *r.RelevanceScore})
	}
	return scores, nil
}

func parseTEI(raw []byte) ([]Score, error) {
	var out []struct {
		Index int      `json:"index"`
		Score *float64 `json:"score"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("the reranker's answer is not a ranking: %w", err)
	}
	scores := make([]Score, 0, len(out))
	for _, r := range out {
		if r.Score == nil {
			return nil, errors.New("the reranker's answer has a result without a score")
		}
		scores = append(scores, Score{Index: r.Index, Score: *r.Score})
	}
	return scores, nil
}

// checkRanking is nil when scores hold each of the n documents exactly once.
func checkRanking(scores []Score, n int) error {
	if len(scores) != n {
		return fmt.Errorf("the reranker scored %d of %d documents", len(scores), n)
	}
	seen := make([]bool, n)
	for _, s := range scores {
		if s.Index < 0 || s.Index >= n || seen[s.Index] {
			return fmt.Errorf("the reranker scored document %d out of range or twice", s.Index)
		}
		seen[s.Index] = true
	}
	return nil
}
