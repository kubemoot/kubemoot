package rerank

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kubemoot/kubemoot/query-service-go/internal/registry"
)

var docs = []string{"Paris is in France.", "Brasilia is in Brazil.", "Cats sleep a lot."}

// server answers one route with one body and records what it was sent.
type server struct {
	*httptest.Server
	path   string
	body   map[string]any
	auth   string
	status int
}

func newServer(t *testing.T, answer string) *server {
	t.Helper()
	s := &server{status: http.StatusOK}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.path, s.auth = r.URL.Path, r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &s.body)
		w.WriteHeader(s.status)
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(s.Close)
	return s
}

func rr(s *server, protocol string) registry.Rerank {
	return registry.Rerank{Endpoint: s.URL, Model: "bge", Protocol: protocol, Candidates: 3}
}

func TestVLLMIsAskedOnTheRerankRouteAndAnswersByRelevanceScore(t *testing.T) {
	s := newServer(t, `{"results":[{"index":1,"document":{"text":"x"},"relevance_score":0.2},{"index":0,"relevance_score":0.99},{"index":2,"relevance_score":0.01}]}`)
	c := &Client{HTTP: s.Client(), APIKey: "k"}

	scores, err := c.Rerank(context.Background(), rr(s, registry.RerankProtocolVLLM), "capital of France", docs)

	if err != nil || len(scores) != 3 || scores[1].Index != 0 || scores[1].Score != 0.99 {
		t.Fatalf("scores = %+v, %v", scores, err)
	}
	assertVLLMRequest(t, s)
}

func assertVLLMRequest(t *testing.T, s *server) {
	t.Helper()
	if s.path != "/v1/rerank" || s.body["model"] != "bge" || s.body["query"] != "capital of France" {
		t.Errorf("request to %s: %+v", s.path, s.body)
	}
	if s.body["top_n"] != float64(3) || len(s.body["documents"].([]any)) != 3 {
		t.Errorf("documents and top_n: %+v", s.body)
	}
	if s.auth != "Bearer k" {
		t.Errorf("Authorization = %q", s.auth)
	}
}

func TestTEIIsAskedOnItsRerankRouteAndAnswersWithAScore(t *testing.T) {
	s := newServer(t, `[{"index":0,"score":0.97},{"index":2,"score":0.3},{"index":1,"score":0.1}]`)
	c := &Client{HTTP: s.Client()}

	scores, err := c.Rerank(context.Background(), rr(s, registry.RerankProtocolTEI), "q", docs)

	if err != nil || len(scores) != 3 || scores[0].Score != 0.97 {
		t.Fatalf("scores = %+v, %v", scores, err)
	}
	if s.path != "/rerank" || s.body["query"] != "q" || s.body["raw_scores"] != false || len(s.body["texts"].([]any)) != 3 {
		t.Errorf("request to %s: %+v", s.path, s.body)
	}
	if _, has := s.body["model"]; has || s.auth != "" {
		t.Errorf("TEI is sent a model or a key it does not take: %+v %q", s.body, s.auth)
	}
}

func TestARankingThatIsNotOneIsAnError(t *testing.T) {
	cases := map[string]struct{ protocol, answer string }{
		"fewer documents scored": {registry.RerankProtocolTEI, `[{"index":0,"score":1}]`},
		"a document twice":       {registry.RerankProtocolTEI, `[{"index":0,"score":1},{"index":0,"score":1},{"index":1,"score":1}]`},
		"an index out of range":  {registry.RerankProtocolTEI, `[{"index":0,"score":1},{"index":1,"score":1},{"index":9,"score":1}]`},
		"a missing score":        {registry.RerankProtocolVLLM, `{"results":[{"index":0},{"index":1,"relevance_score":1},{"index":2,"relevance_score":1}]}`},
		"not JSON":               {registry.RerankProtocolVLLM, `<html>`},
		"another shape":          {registry.RerankProtocolVLLM, `[{"index":0,"score":1}]`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := newServer(t, c.answer)
			_, err := (&Client{HTTP: s.Client()}).Rerank(context.Background(), rr(s, c.protocol), "q", docs)
			var re *Error
			if !errors.As(err, &re) {
				t.Errorf("err = %v, want a *Error", err)
			}
		})
	}
}

func TestAServerThatRefusesOrIsGoneIsAnError(t *testing.T) {
	s := newServer(t, `{}`)
	s.status = http.StatusServiceUnavailable
	var re *Error
	if _, err := (&Client{HTTP: s.Client()}).Rerank(context.Background(), rr(s, registry.RerankProtocolVLLM), "q", docs); !errors.As(err, &re) {
		t.Errorf("a 503: %v", err)
	}
	s.Close()
	if _, err := (&Client{HTTP: http.DefaultClient}).Rerank(context.Background(), rr(s, registry.RerankProtocolVLLM), "q", docs); !errors.As(err, &re) {
		t.Errorf("a closed server: %v", err)
	}
}

func TestAnUnknownProtocolIsAnError(t *testing.T) {
	s := newServer(t, `[]`)
	if _, err := (&Client{HTTP: s.Client()}).Rerank(context.Background(), rr(s, "cohere"), "q", docs); err == nil {
		t.Error("an unknown protocol was spoken")
	}
}
