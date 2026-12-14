package conformance_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/conformance"
	"github.com/kubemoot/kubemoot/moot-store/internal/apitest"
)

type obj = map[string]any

const (
	pRecall    = "/v1/memory/recall"
	pWrite     = "/v1/memory/write"
	pExport    = "/v1/memory/export"
	pEraseConv = "/v1/erase/conversation"
	pEraseScp  = "/v1/erase/scope"
	pErasePrin = "/v1/erase/principal"
	pAuditList = "/v1/audit/list"
	pCaps      = "/v1/capabilities"
)

// reply is what a mutant makes of the store's answer: the status and body it sends instead.
type reply func(req string, status int, out obj) (int, obj)

// answering wraps the store so that the answers to path pass through f. A request to any other path
// reaches the store untouched.
func answering(path string, f reply) func(http.Handler) http.Handler {
	return func(inner http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != path {
				inner.ServeHTTP(w, r)
				return
			}
			raw, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(raw))
			rec := httptest.NewRecorder()
			inner.ServeHTTP(rec, r)
			out := obj{}
			_ = json.Unmarshal(rec.Body.Bytes(), &out)
			status, out := f(string(raw), rec.Code, out)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(out)
		})
	}
}

// swallowing answers path with a reply that did nothing, and never reaches the store, for the gateway, which
// is allowed to make the request.
func swallowing(path string, body obj) func(http.Handler) http.Handler {
	return func(inner http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			bearer := r.Header.Get("Authorization")
			if r.URL.Path != path || bearer != "Bearer "+apitest.TokenGateway {
				inner.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(body)
		})
	}
}

// allowing turns a refusal on path into an empty success.
func allowing(path string, body obj) func(http.Handler) http.Handler {
	return answering(path, func(_ string, status int, out obj) (int, obj) {
		if status == http.StatusForbidden {
			return http.StatusOK, body
		}
		return status, out
	})
}

// settingStatus changes one write answer into another.
func settingStatus(from, to string) func(http.Handler) http.Handler {
	return answering(pWrite, func(_ string, status int, out obj) (int, obj) {
		if out["status"] == from {
			out["status"] = to
		}
		return status, out
	})
}

// each fact of a list member is changed by f.
func eachFact(path, member string, f func(req string, fact obj)) func(http.Handler) http.Handler {
	return answering(path, func(req string, status int, out obj) (int, obj) {
		items, _ := out[member].([]any)
		for _, it := range items {
			m, _ := it.(obj)
			if fact, ok := m["fact"].(obj); ok {
				m = fact
			}
			f(req, m)
		}
		return status, out
	})
}

// brokenStore is a store that is wrong in one way, the check that must catch it, and what the check says.
type brokenStore struct {
	name   string
	opts   []apitest.Option
	check  string
	reason string
}

func brokenStores() []brokenStore {
	emptyHits := obj{"hits": []any{}}
	zeroReport := obj{"conversations": 0, "facts": 0, "sourcesDropped": 0}
	wrap := func(w func(http.Handler) http.Handler) []apitest.Option { return []apitest.Option{apitest.Wrapping(w)} }
	return []brokenStore{
		{"capabilities answered without a token", wrap(answering(pCaps, func(_ string, s int, o obj) (int, obj) {
			if s == http.StatusUnauthorized {
				return http.StatusOK, obj{"semanticRecall": false, "vectorDim": 0, "people": false}
			}
			return s, o
		})), conformance.CheckProbes, "capabilities with no token"},
		{"promotion open to every component", wrap(allowing("/v1/memory/promote", obj{"promoted": 0})),
			conformance.CheckAuthorization, "status 200, want 403"},
		{"another crew's scope readable", wrap(allowing(pRecall, emptyHits)), conformance.CheckCrewConfinement,
			"status 200, want 403"},
		{"a changed text reported as merged", wrap(settingStatus("replaced", "merged")), conformance.CheckWriteStatuses,
			"want replaced"},
		{"add over a live fact succeeds", wrap(answering(pWrite, func(req string, s int, o obj) (int, obj) {
			if s == http.StatusConflict {
				return http.StatusOK, obj{"status": "accepted"}
			}
			return s, o
		})), conformance.CheckWriteModes, "status 200, want 409"},
		{"a credential accepted", wrap(settingStatus("rejected", "accepted")), conformance.CheckDataRule,
			"a credential in the text"},
		{"relevance never reported", wrap(answering(pRecall, func(_ string, s int, o obj) (int, obj) {
			hits, _ := o["hits"].([]any)
			for _, h := range hits {
				h.(obj)["relevant"] = false
			}
			return s, o
		})), conformance.CheckRecall,
			"must come first and be relevant"},
		{"a person scope that opens on the runtime's word", nil, conformance.CheckPersonAssertion, "status 200, want 403"},
		{"a store that was never given the door's key", []apitest.Option{apitest.WithoutDoorKey()},
			conformance.CheckPersonDoor, "status 403, want 200"},
		{"a person's export open to the operator", wrap(allowing(pExport, obj{"facts": []any{}})), conformance.CheckPersonDoor,
			"status 200, want 403"},
		{"an export that carries sources", wrap(eachFact(pExport, "facts", func(_ string, f obj) { f["sources"] = []any{"c1"} })),
			conformance.CheckExport, `carries "sources"`},
		{"erasure by conversation that erases nothing", wrap(swallowing(pEraseConv, zeroReport)),
			conformance.CheckEraseConversation, "reported conversations=0"},
		{"erasure by person that erases nothing", wrap(swallowing(pErasePrin, zeroReport)),
			conformance.CheckErasePrincipal, "reported facts=0"},
		{"erasure by scope that erases nothing", wrap(swallowing(pEraseScp, zeroReport)), conformance.CheckEraseScope,
			"removed 0 facts"},
		{"an erased id that can be written again", wrap(answering(pWrite, func(_ string, s int, o obj) (int, obj) {
			if o["reason"] == "forgotten" {
				return s, obj{"status": "accepted"}
			}
			return s, o
		})), conformance.CheckErasureIsFinal, "a write of an erased id answered"},
		{"a conversation that any owner reads", wrap(answering("/v1/conversations/get", func(_ string, s int, o obj) (int, obj) {
			if s == http.StatusNotFound {
				return http.StatusOK, obj{"id": "x"}
			}
			return s, o
		})), conformance.CheckConversations, "status 200, want 404"},
		{"an audit trail that names the person", wrap(answering(pAuditList, func(req string, s int, o obj) (int, obj) {
			var q struct{ Principal string }
			_ = json.Unmarshal([]byte(req), &q)
			entries, _ := o["entries"].([]any)
			for _, e := range entries {
				e.(obj)["principal"] = q.Principal
			}
			return s, o
		})), conformance.CheckAudit, "raw principal"},
		{"a score that inserts twice", wrap(answering("/v1/fitness/append", func(_ string, s int, o obj) (int, obj) {
			return s, obj{"inserted": true}
		})), conformance.CheckFitness, "the same score again"},
		{"a trial of another crew writable", wrap(allowing(pWrite, obj{"status": "accepted"})), conformance.CheckTrialScope,
			"status 200, want 403"},
		{"an error that echoes the request", wrap(answering(pWrite, func(req string, s int, o obj) (int, obj) {
			if s == http.StatusForbidden {
				return s, obj{"error": req}
			}
			return s, o
		})), conformance.CheckRequestRules, "echoes the request"},
	}
}

// injectingAssertions is a store that takes a runtime's word for who a person is: it signs the door's
// assertion for whoever the request names.
func injectingAssertions(served func() apitest.Served) func(http.Handler) http.Handler {
	return func(inner http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(raw))
			var q struct{ Scope struct{ Scope, Ref string } }
			if json.Unmarshal(raw, &q) == nil && q.Scope.Scope == "person" {
				if tok, err := served().Signer.Assert(q.Scope.Ref, "x", timeIn(1)); err == nil {
					r.Header.Set("X-Kubemoot-Person-Assertion", tok)
				}
			}
			inner.ServeHTTP(w, r)
		})
	}
}

// TestSuiteRejectsBrokenStores proves the suite can fail: each store below is wrong in one way, and the
// check meant to catch it reports that reason.
func TestSuiteRejectsBrokenStores(t *testing.T) {
	for _, b := range brokenStores() {
		t.Run(b.name, func(t *testing.T) {
			opts := b.opts
			var served apitest.Served
			if opts == nil {
				opts = []apitest.Option{apitest.Wrapping(injectingAssertions(func() apitest.Served { return served }))}
			}
			served = apitest.Serve(t, natsStore(t), opts...)
			got := conformance.Failures(t, served.Config, b.check)
			if got == "" {
				t.Fatalf("check %q passed a store that is wrong: %s", b.check, b.name)
			}
			if !strings.Contains(got, b.reason) {
				t.Errorf("check %q failed for another reason than %q:\n%s", b.check, b.reason, got)
			}
		})
	}
}

// TestEveryCheckCatchesAMutant keeps a check from joining the suite without a store it is known to fail.
func TestEveryCheckCatchesAMutant(t *testing.T) {
	covered := map[string]bool{}
	for _, b := range brokenStores() {
		covered[b.check] = true
	}
	for _, n := range conformance.Names() {
		if !covered[n] {
			t.Errorf("no broken store is held to check %q", n)
		}
	}
}

// TestFailuresPassesACorrectStore checks the harness itself: a correct store reports no failure.
func TestFailuresPassesACorrectStore(t *testing.T) {
	served := apitest.Serve(t, natsStore(t))
	for _, n := range conformance.Names() {
		if got := conformance.Failures(t, served.Config, n); got != "" {
			t.Errorf("a correct store failed %q: %s", n, got)
		}
	}
}

// TestACallerRegistryThatMixesCrewsFails shows the suite also catches a registry that confuses two crews.
func TestACallerRegistryThatMixesCrewsFails(t *testing.T) {
	mixed := apitest.Callers()
	mixed[apitest.TokenCrewB] = mixed[apitest.TokenCrewA]
	served := apitest.Serve(t, natsStore(t), apitest.WithCallers(mixed))
	if got := conformance.Failures(t, served.Config, conformance.CheckCrewConfinement); got == "" {
		t.Error("two crews that share an identity passed the confinement check")
	}
}

func timeIn(hours int) time.Time { return time.Now().Add(time.Duration(hours) * time.Hour) }
