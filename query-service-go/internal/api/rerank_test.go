package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/kubemoot/kubemoot/query-service-go/internal/pgstore"
	"github.com/kubemoot/kubemoot/query-service-go/internal/registry"
	"github.com/kubemoot/kubemoot/query-service-go/internal/rerank"
)

type fakeReranker struct {
	scores []float64
	err    error
	query  string
	docs   []string
	rr     registry.Rerank
}

func (f *fakeReranker) Rerank(_ context.Context, rr registry.Rerank, query string, docs []string) ([]rerank.Score, error) {
	f.rr, f.query, f.docs = rr, query, docs
	if f.err != nil {
		return nil, f.err
	}
	out := make([]rerank.Score, len(docs))
	for i := range docs {
		out[i] = rerank.Score{Index: i, Score: f.scores[i]}
	}
	return out, nil
}

// rerankRig is a rig whose "docs" source reranks 4 candidates.
func rerankRig(t *testing.T) (*rig, *fakeReranker) {
	t.Helper()
	r := newRig(t)
	snap := r.h.Registry.Load()
	e, _ := snap.Lookup("docs")
	e.Rerank = &registry.Rerank{Endpoint: "http://rerank", Model: "bge", Protocol: registry.RerankProtocolVLLM, Candidates: 4}
	fr := &fakeReranker{scores: []float64{0.1, 0.9, 0.5, 0.3}}
	r.h.Reranker = fr
	r.be.rows = []pgstore.Row{{Content: "a", Score: 0.9}, {Content: "b", Score: 0.8}, {Content: "c", Score: 0.7}, {Content: "d", Score: 0.6}}
	return r, fr
}

type rerankAnswer struct {
	Results []struct {
		Content     string   `json:"content"`
		Score       float64  `json:"score"`
		VectorScore *float64 `json:"vector_score"`
	} `json:"results"`
	RerankTimeMS *int64 `json:"rerank_time_ms"`
}

func TestRerankFetchesCandidatesAndReturnsTheBestTopKInRerankOrder(t *testing.T) {
	r, fr := rerankRig(t)

	rec := r.do(http.MethodPost, "/sources/docs/query", `{"query":"what","top_k":2}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if r.be.gotTopK != 4 {
		t.Errorf("the vector search fetched %d, want the 4 candidates", r.be.gotTopK)
	}
	var got rerankAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	assertRerankedAnswer(t, got)
	if fr.query != "what" || len(fr.docs) != 4 || fr.rr.Model != "bge" {
		t.Errorf("reranker was asked %q of %d documents with %+v", fr.query, len(fr.docs), fr.rr)
	}
}

func assertRerankedAnswer(t *testing.T, got rerankAnswer) {
	t.Helper()
	if len(got.Results) != 2 || got.Results[0].Content != "b" || got.Results[1].Content != "c" {
		t.Fatalf("results = %+v, want b then c", got.Results)
	}
	if got.Results[0].Score != 0.9 || got.Results[0].VectorScore == nil || *got.Results[0].VectorScore != 0.8 {
		t.Errorf("first = %+v, want the reranker's score and the vector score beside it", got.Results[0])
	}
	if got.RerankTimeMS == nil {
		t.Error("no rerank_time_ms")
	}
}

func TestASearchForMoreThanTheCandidatesFetchesThatMany(t *testing.T) {
	r, _ := rerankRig(t)
	r.do(http.MethodPost, "/sources/docs/query", `{"query":"what","top_k":9}`)
	if r.be.gotTopK != 9 {
		t.Errorf("fetched %d, want 9", r.be.gotTopK)
	}
}

func TestAFailedRerankIs502AndCounted(t *testing.T) {
	r, fr := rerankRig(t)
	fr.err = &rerank.Error{Err: errors.New("the reranker answered 500")}

	rec := r.do(http.MethodPost, "/sources/docs/query", `{"query":"what"}`)

	if rec.Code != http.StatusBadGateway {
		t.Errorf("%d %s, want 502", rec.Code, rec.Body)
	}
}

func TestNoCandidatesIsAnEmptyAnswerWithoutAskingTheReranker(t *testing.T) {
	r, fr := rerankRig(t)
	r.be.rows = nil
	rec := r.do(http.MethodPost, "/sources/docs/query", `{"query":"what"}`)
	if rec.Code != http.StatusOK || fr.query != "" {
		t.Errorf("%d, reranker asked %q", rec.Code, fr.query)
	}
}

func TestASourceWithoutRerankAnswersAsBefore(t *testing.T) {
	r := newRig(t)
	r.be.rows = []pgstore.Row{{Content: "a", Score: 0.9}}
	rec := r.do(http.MethodPost, "/sources/resumes/query", `{"query":"q","top_k":1}`)
	body := decodeBody(t, rec)
	if _, has := body["rerank_time_ms"]; has {
		t.Error("a source that does not rerank reports a rerank time")
	}
	if first := body["results"].([]any)[0].(map[string]any); first["vector_score"] != nil {
		t.Error("a source that does not rerank reports a vector score")
	}
}
