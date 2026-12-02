package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/moot-store/internal/api"
	"github.com/kubemoot/kubemoot/moot-store/internal/natsstore"
	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/moot-store/internal/workload"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// Names the tests reuse, as crews and as keys of the JSON they send.
const (
	crewAlpha   = "alpha"
	crewBravo   = "bravo"
	kCrew       = "crew"
	kMoot       = "moot"
	kPrin       = "principal"
	kOwner      = "owner"
	kAction     = "action"
	kScope      = "scope"
	kFact       = "fact"
	kUser       = "user"
	kRef        = "ref"
	kText       = "text"
	kTitle      = "title"
	tokAlpha    = "token-alpha"
	tokBravo    = "token-bravo"
	tokGateway  = "token-gateway"
	tokOperator = "token-operator"
	alice       = "oidc-subject-alice-1"
)

var (
	srv *server.Server
	seq atomic.Int64
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "mootstore-api")
	if err != nil {
		panic(err)
	}
	srv, err = server.NewServer(&server.Options{JetStream: true, StoreDir: dir, Port: -1, NoLog: true, NoSigs: true})
	if err != nil {
		panic(err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(10 * time.Second) {
		panic("nats not ready")
	}
	code := m.Run()
	srv.Shutdown()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

var verifier = workload.StaticVerifier{
	tokAlpha:    {Namespace: "m", ServiceAccount: crewAlpha, Component: workload.AgentRuntime, Crew: crewAlpha},
	tokBravo:    {Namespace: "m", ServiceAccount: crewBravo, Component: workload.AgentRuntime, Crew: crewBravo},
	tokGateway:  {Namespace: "m", ServiceAccount: "gateway", Component: workload.Gateway},
	tokOperator: {Namespace: "ko", ServiceAccount: "operator", Component: workload.Operator},
}

type fixture struct {
	t      *testing.T
	ts     *httptest.Server
	store  *natsstore.Store
	prefix string
	nc     *nats.Conn
	// signer is the door's: it signs the assertions the store verifies.
	signer *identity.PersonSigner
	// priv is the door's private key, for a signer on another clock.
	priv string
	// assertion is sent with every request while it is not empty.
	assertion string
	// logs is what the store logged.
	logs *strings.Builder
}

// asserting makes the next requests carry the door's assertion for who.
func (f *fixture) asserting(who string) {
	f.t.Helper()
	f.assertingUntil(who, f.signer, time.Now().Add(time.Hour))
}

// assertingUntil makes the next requests carry the assertion signer made for who, ending at expires.
func (f *fixture) assertingUntil(who string, signer *identity.PersonSigner, expires time.Time) {
	f.t.Helper()
	tok, err := signer.Assert(who, "conv-1", expires)
	if err != nil {
		f.t.Fatal(err)
	}
	f.assertion = tok
}

// doorAt is the fixture's door with its clock at now.
func (f *fixture) doorAt(now time.Time) *identity.PersonSigner {
	f.t.Helper()
	s, err := identity.NewPersonSigner(f.priv, "m", func() time.Time { return now })
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func newFixture(t *testing.T) *fixture { return newFixtureKeyed(t, true) }

// newFixtureKeyed is a store that holds the door's public key, or one that was never given it.
func newFixtureKeyed(t *testing.T, withKey bool) *fixture {
	t.Helper()
	nc, err := nats.Connect(srv.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("api%d", seq.Add(1))
	cfg := store.Config{People: true, HashKey: []byte("api-test-key-0123456789"), VectorDim: 3,
		ConversationRetention: time.Hour}
	s, err := natsstore.New(context.Background(), nc, natsstore.Options{Prefix: prefix, Memory: true}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	priv, pub, err := identity.PersonKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	signer, err := identity.NewPersonSigner(priv, "m", nil)
	if err != nil {
		t.Fatal(err)
	}
	pv, err := identity.NewPersonVerifier([]string{pub}, "m", nil)
	if err != nil {
		t.Fatal(err)
	}
	logs := &strings.Builder{}
	var opts []api.Option
	if withKey {
		opts = append(opts, api.WithPersonAssertions(pv))
	}
	ts := httptest.NewServer(api.New(s, verifier, slog.New(slog.NewTextHandler(logs, nil)), opts...))
	t.Cleanup(func() { ts.Close(); _ = s.Close() })
	return &fixture{t: t, ts: ts, store: s, prefix: prefix, nc: nc, signer: signer, priv: priv, logs: logs}
}

// post sends a JSON body and returns the status and the decoded answer.
func (f *fixture) post(token, path string, body any) (int, map[string]any) {
	f.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		f.t.Fatal(err)
	}
	return f.send(token, "POST", path, bytes.NewReader(raw))
}

func (f *fixture) send(token, method, path string, body io.Reader) (int, map[string]any) {
	f.t.Helper()
	req, err := http.NewRequest(method, f.ts.URL+path, body)
	if err != nil {
		f.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if f.assertion != "" {
		req.Header.Set(identity.PersonAssertionHeader, f.assertion)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (f *fixture) want(status int, token, path string, body any) map[string]any {
	f.t.Helper()
	got, out := f.post(token, path, body)
	if got != status {
		f.t.Fatalf("POST %s as %s: status %d, want %d (%v)", path, token, got, status, out)
	}
	return out
}

func write(crew, id, text, conv, principal string) map[string]any {
	scope := map[string]any{kScope: kCrew, kRef: crew}
	if crew == "" {
		scope = map[string]any{kScope: kMoot}
	}
	return map[string]any{kScope: scope, kFact: map[string]any{
		"id": id, kText: text, "source": map[string]any{"conversationId": conv, kPrin: principal},
	}}
}

func recall(scope map[string]any, text string) map[string]any {
	return map[string]any{kScope: scope, "query": map[string]any{kText: text, "k": 10}}
}

func hitIDs(out map[string]any) []string {
	hits, _ := out["hits"].([]any)
	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = h.(map[string]any)["fact"].(map[string]any)["id"].(string)
	}
	return ids
}

func TestAuthentication(t *testing.T) {
	f := newFixture(t)
	if got, _ := f.send("", "GET", "/v1/capabilities", nil); got != http.StatusUnauthorized {
		t.Fatalf("no token: %d", got)
	}
	if got, _ := f.send("forged", "GET", "/v1/capabilities", nil); got != http.StatusUnauthorized {
		t.Fatalf("a token nobody issued: %d", got)
	}
	f.want(http.StatusUnauthorized, "", "/v1/memory/recall", recall(map[string]any{kScope: kMoot}, "x"))
	if got, _ := f.send("", "GET", "/healthz", nil); got != http.StatusOK {
		t.Fatalf("liveness needs no token: %d", got)
	}
	if got, out := f.send(tokAlpha, "GET", "/v1/capabilities", nil); got != http.StatusOK ||
		out["vectorDim"] != float64(3) || out["people"] != true {
		t.Fatalf("capabilities: %d %v", got, out)
	}
}

// TestACallerIsConfinedToItsCrew is the confinement check: a caller cannot
// reach another crew's records, whatever its request names.
func TestACallerIsConfinedToItsCrew(t *testing.T) {
	f := newFixture(t)
	f.want(http.StatusOK, tokAlpha, "/v1/memory/write", write(crewAlpha, "a1", "alpha keeps a note about the cluster",
		"c1", ""))
	f.want(http.StatusOK, tokBravo, "/v1/memory/write", write(crewBravo, "b1", "bravo keeps a note about the cluster",
		"c2", ""))
	alpha := map[string]any{kScope: kCrew, kRef: crewAlpha}
	bravo := map[string]any{kScope: kCrew, kRef: crewBravo}
	if got := hitIDs(f.want(http.StatusOK, tokAlpha, "/v1/memory/recall", recall(alpha,
		"cluster note"))); len(got) != 1 || got[0] != "a1" {
		t.Fatalf("alpha reads its own: %v", got)
	}
	// Another crew's scope: recall, write and promotion are all refused.
	f.want(http.StatusForbidden, tokAlpha, "/v1/memory/recall", recall(bravo, "cluster note"))
	f.want(http.StatusForbidden, tokAlpha, "/v1/memory/write", write(crewBravo, "x", "planted", "c1", ""))
	f.want(http.StatusForbidden, tokAlpha, "/v1/memory/promote", map[string]any{kCrew: crewBravo})
	f.want(http.StatusForbidden, tokAlpha, "/v1/memory/promote", map[string]any{kCrew: crewAlpha})
	// The Moot's memory is read-only for a crew, and promotion is how it grows.
	f.want(http.StatusForbidden, tokAlpha, "/v1/memory/write", write("", "m", "straight to the moot", "c1", ""))
	f.want(http.StatusOK, tokAlpha, "/v1/memory/recall", recall(map[string]any{kScope: kMoot}, "cluster"))
	f.want(http.StatusOK, tokOperator, "/v1/memory/promote", map[string]any{kCrew: crewAlpha})
	if got := hitIDs(f.want(http.StatusOK, tokBravo, "/v1/memory/recall", recall(map[string]any{kScope: kMoot},
		"alpha cluster note"))); len(got) != 1 || got[0] != "a1" {
		t.Fatalf("the Moot's memory is shared by every crew: %v", got)
	}
	if got := hitIDs(f.want(http.StatusOK, tokBravo, "/v1/memory/recall", recall(bravo,
		"cluster note"))); len(got) != 1 || got[0] != "b1" {
		t.Fatalf("bravo's own memory is untouched: %v", got)
	}
}

func TestEachComponentReachesOnlyItsOperations(t *testing.T) {
	f := newFixture(t)
	moot := map[string]any{kScope: kMoot}
	claim := map[string]any{"id": "c1", kOwner: alice, kTitle: "t"}
	deny := []struct {
		token, path string
		body        any
	}{
		{tokAlpha, "/v1/conversations/claim", claim},
		{tokAlpha, "/v1/erase/principal", map[string]any{kPrin: alice}},
		{tokAlpha, "/v1/audit/list", map[string]any{}},
		{tokAlpha, "/v1/fitness/append", map[string]any{kCrew: crewAlpha, "runId": "r", "scenario": "s"}},
		{tokAlpha, "/v1/memory/unembedded", map[string]any{"limit": 5}},
		{tokGateway, "/v1/memory/recall", recall(moot, "x")},
		{tokGateway, "/v1/memory/write", write(crewAlpha, "x", "x", "", "")},
		{tokGateway, "/v1/fitness/history", map[string]any{kCrew: crewAlpha}},
		{tokOperator, "/v1/conversations/claim", claim},
		{tokOperator, "/v1/memory/write", write(crewAlpha, "x", "x", "", "")},
		{tokOperator, "/v1/memory/recall", recall(moot, "x")},
	}
	for _, d := range deny {
		f.want(http.StatusForbidden, d.token, d.path, d.body)
	}
	f.want(http.StatusOK, tokGateway, "/v1/conversations/claim", claim)
	f.want(http.StatusOK, tokOperator, "/v1/fitness/append", map[string]any{kCrew: crewAlpha, "runId": "r", "suite": "s",
		"scenario": "s1", "score": 100})
	f.want(http.StatusOK, tokOperator, "/v1/audit/append", map[string]any{kAction: "crew.form",
		"objects": []string{"crew/alpha"}})
	f.want(http.StatusOK, tokOperator, "/v1/audit/list", map[string]any{})
}

func TestConversationsAreOwnedByTheirOwner(t *testing.T) {
	f := newFixture(t)
	out := f.want(http.StatusOK, tokGateway, "/v1/conversations/claim", map[string]any{"id": "c1", kOwner: alice,
		kTitle: "first"})
	if out["won"] != true || out["owned"] != true {
		t.Fatalf("claim: %v", out)
	}
	f.want(http.StatusOK, tokGateway, "/v1/conversations/turns", map[string]any{"id": "c1", kOwner: alice,
		"role": kUser, kText: "hello", kCrew: crewAlpha})
	f.want(http.StatusNotFound, tokGateway, "/v1/conversations/turns", map[string]any{"id": "c1", kOwner: "mallory",
		"role": kUser, kText: "x"})
	f.want(http.StatusNotFound, tokGateway, "/v1/conversations/get", map[string]any{"id": "c1", kOwner: "mallory"})
	got := f.want(http.StatusOK, tokGateway, "/v1/conversations/get", map[string]any{"id": "c1", kOwner: alice})
	if turns, _ := got["turns"].([]any); len(turns) != 1 {
		t.Fatalf("get: %v", got)
	}
	list := f.want(http.StatusOK, tokGateway, "/v1/conversations/list", map[string]any{kOwner: alice})
	if cs, _ := list["conversations"].([]any); len(cs) != 1 {
		t.Fatalf("list: %v", list)
	}
}

// TestErasureReachesPromotedFacts covers erasure by conversation and by
// principal, through the API, after a fact was promoted to the Moot.
func TestErasureReachesPromotedFacts(t *testing.T) {
	f := newFixture(t)
	moot := map[string]any{kScope: kMoot}
	for _, c := range []string{"c1", "c2"} {
		f.want(http.StatusOK, tokGateway, "/v1/conversations/claim", map[string]any{"id": c, kOwner: alice, kTitle: c})
	}
	f.asserting(alice)
	f.want(http.StatusOK, tokAlpha, "/v1/memory/write", write(crewAlpha, "from-c1", "learned in the first conversation",
		"c1", alice))
	f.want(http.StatusOK, tokAlpha, "/v1/memory/write", write(crewAlpha, "from-c2", "learned in the second conversation",
		"c2", alice))
	f.want(http.StatusOK, tokOperator, "/v1/memory/promote", map[string]any{kCrew: crewAlpha})
	if got := hitIDs(f.want(http.StatusOK, tokBravo, "/v1/memory/recall", recall(moot,
		"learned conversation"))); len(got) != 2 {
		t.Fatalf("both promoted: %v", got)
	}
	rep := f.want(http.StatusOK, tokGateway, "/v1/erase/conversation", map[string]any{"id": "c1"})
	if rep["facts"] != float64(1) || rep["conversations"] != float64(1) {
		t.Fatalf("erase by conversation: %v", rep)
	}
	if got := hitIDs(f.want(http.StatusOK, tokBravo, "/v1/memory/recall", recall(moot,
		"learned conversation"))); len(got) != 1 || got[0] != "from-c2" {
		t.Fatalf("the first conversation's fact must be gone: %v", got)
	}
	rep = f.want(http.StatusOK, tokGateway, "/v1/erase/principal", map[string]any{kPrin: alice})
	if rep["facts"] != float64(1) {
		t.Fatalf("erase by principal: %v", rep)
	}
	if got := hitIDs(f.want(http.StatusOK, tokBravo, "/v1/memory/recall", recall(moot,
		"learned conversation"))); len(got) != 0 {
		t.Fatalf("nothing derived from alice may remain: %v", got)
	}
	audit := f.want(http.StatusOK, tokOperator, "/v1/audit/list", map[string]any{kAction: "erase.principal"})
	if es, _ := audit["entries"].([]any); len(es) != 1 {
		t.Fatalf("the erasure is audited: %v", audit)
	}
}

func TestErrorsAreClassified(t *testing.T) {
	f := newFixture(t)
	moot := map[string]any{kScope: kMoot}
	f.want(http.StatusBadRequest, tokAlpha, "/v1/memory/recall", map[string]any{kScope: moot, "surprise": 1})
	f.want(http.StatusBadRequest, tokAlpha, "/v1/memory/write", write(crewAlpha, "", "no id", "", ""))
	f.want(http.StatusBadRequest, tokAlpha, "/v1/memory/recall", map[string]any{kScope: map[string]any{kScope: kCrew,
		kRef: crewAlpha}, "query": map[string]any{"vector": []float32{1}}})
	if got, _ := f.send(tokAlpha, "POST", "/v1/memory/recall",
		strings.NewReader("{not json")); got != http.StatusBadRequest {
		t.Fatalf("malformed json: %d", got)
	}
	if got, _ := f.send(tokAlpha, "POST", "/v1/memory/recall",
		strings.NewReader(`{"scope":{"scope":"moot"}} {}`)); got != http.StatusBadRequest {
		t.Fatalf("trailing data: %d", got)
	}
	huge := strings.NewReader(`{"scope":{"scope":"moot"},"query":{"text":"` + strings.Repeat("a", api.MaxBody) + `"}}`)
	if got, _ := f.send(tokAlpha, "POST", "/v1/memory/recall", huge); got != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: %d", got)
	}
	out := f.want(http.StatusOK, tokAlpha, "/v1/memory/write", write(crewAlpha, "k",
		"the deploy token is ghp_abcdefghijklmnopqrstuvwxyz0123456789", "c9", ""))
	if out["status"] != "rejected" {
		t.Fatalf("a credential is a refusal the caller is told about, not an error: %v", out)
	}
	_ = f.store.Close()
	f.want(http.StatusServiceUnavailable, tokGateway, "/v1/conversations/get", map[string]any{"id": "c1",
		kOwner: alice})
}

// TestNothingAboutThePersonOrTheCallerIsStored sends names and tokens and then
// reads every record the store holds.
func TestNothingAboutThePersonOrTheCallerIsStored(t *testing.T) {
	f := newFixture(t)
	f.want(http.StatusOK, tokGateway, "/v1/conversations/claim", map[string]any{"id": "c1", kOwner: alice,
		kTitle: "t"})
	f.asserting(alice)
	f.want(http.StatusOK, tokAlpha, "/v1/memory/write", write(crewAlpha, "f", "the mirror is slow", "c1", alice))
	f.want(http.StatusOK, tokAlpha, "/v1/memory/write", map[string]any{
		kScope: map[string]any{kScope: "person", kRef: alice},
		kFact:  map[string]any{"id": "p", kText: "prefers terse answers", "source": map[string]any{kPrin: alice}},
	})
	f.want(http.StatusOK, tokGateway, "/v1/audit/append", map[string]any{kPrin: alice, kAction: "ask"})
	all := dumpAll(t, f)
	if !strings.Contains(all, "the mirror is slow") {
		t.Fatalf("the dump read nothing:\n%s", all)
	}
	for _, secret := range []string{alice, tokAlpha, tokGateway, tokOperator, "Bearer"} {
		if strings.Contains(all, secret) {
			t.Fatalf("the store holds %q:\n%s", secret, all)
		}
	}
}
