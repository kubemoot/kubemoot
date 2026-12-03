package api

import (
	"net/http"
	"strings"
	"testing"
)

const heldSource = "docs"

// gate holds back the sources it names.
type gate map[string]string

func (g gate) NotReady(source string) string { return g[source] }

func TestASourceWhoseModelNoLongerMatchesItsIndexIsNotServed(t *testing.T) {
	r := newRig(t)
	r.h.Fingerprints = gate{heldSource: "embedding model nomic no longer embeds as it did when the index was built"}

	rec := r.do(http.MethodPost, "/sources/docs/query", `{"query":"q"}`)

	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "no longer embeds") {
		t.Fatalf("%d %s, want 503 with the reason", rec.Code, rec.Body)
	}
	if r.emb.text != "" {
		t.Error("the question was embedded for a source that is held back")
	}
	if got := r.do(http.MethodPost, "/sources/resumes/query", `{"query":"q"}`); got.Code != http.StatusOK {
		t.Errorf("another source of the service answered %d", got.Code)
	}
}

func TestAHeldBackSourceIsNotReadyAndSaysWhy(t *testing.T) {
	r := newRig(t)
	r.h.Fingerprints = gate{heldSource: "model changed"}

	rec := r.do(http.MethodGet, "/sources/docs/ready", "")

	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "fingerprint: model changed") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if ok := r.do(http.MethodGet, "/sources/resumes/ready", ""); ok.Code != http.StatusOK {
		t.Errorf("another source is not ready: %d", ok.Code)
	}
}

func TestWithoutAGateEverySourceIsServed(t *testing.T) {
	r := newRig(t)
	if rec := r.do(http.MethodPost, "/sources/docs/query", `{"query":"q"}`); rec.Code != http.StatusOK {
		t.Errorf("%d", rec.Code)
	}
}
