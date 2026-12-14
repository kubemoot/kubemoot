package conformance

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// obj is a decoded JSON object.
type obj = map[string]any

// The paths and the JSON members the checks use more than twice.
const (
	pathWrite      = "/v1/memory/write"
	pathRecall     = "/v1/memory/recall"
	pathExport     = "/v1/memory/export"
	pathDelete     = "/v1/memory/delete"
	pathForgotten  = "/v1/memory/forgotten"
	pathPromote    = "/v1/memory/promote"
	pathEraseScope = "/v1/erase/scope"
	pathEraseConv  = "/v1/erase/conversation"
	pathErasePrin  = "/v1/erase/principal"
	pathClaim      = "/v1/conversations/claim"
	pathAuditList  = "/v1/audit/list"
	pathCaps       = "/v1/capabilities"

	kScope   = "scope"
	kRef     = "ref"
	kCrew    = "crew"
	kFact    = "fact"
	kID      = "id"
	kText    = "text"
	kSource  = "source"
	kConv    = "conversationId"
	kPrin    = "principal"
	kFacts   = "facts"
	kStatus  = "status"
	kReason  = "reason"
	kHits    = "hits"
	kOwner   = "owner"
	kAction  = "action"
	kMode    = "mode"
	kObjects = "objects"
	kQuery   = "query"
	kTitle   = "title"
	kVector  = "vector"
	kCreated = "createdAt"
	kScen    = "scenario"

	scopeCrew   = "crew"
	scopeMoot   = "moot"
	scopePerson = "person"
	scopeTrial  = "trial"

	statusAccepted = "accepted"
	statusRejected = "rejected"
)

// rig is one check's view of the store: the callers, a run id every name carries, and the headers sent.
type rig struct {
	t      testing.TB
	cfg    Config
	id     string
	client *http.Client
	// assertion is sent with every request while it is not empty.
	assertion string
	caps      obj
}

func newRig(t testing.TB, cfg Config) *rig {
	t.Helper()
	raw := make([]byte, 4)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	r := &rig{t: t, cfg: cfg, id: "cf" + hex.EncodeToString(raw), client: client}
	// Each check starts from empty crew scopes, so a check never sees another's facts.
	for _, c := range []string{cfg.CrewA.Crew, cfg.CrewB.Crew} {
		r.want(http.StatusOK, cfg.Operator, pathEraseScope, obj{kScope: crewScope(c)})
	}
	return r
}

// name is an identifier no other run uses.
func (r *rig) name(s string) string { return r.id + "-" + s }

// send makes one request and returns its status and decoded body.
func (r *rig) send(token, method, path string, body io.Reader) (int, obj) {
	r.t.Helper()
	req, err := http.NewRequest(method, r.cfg.URL+path, body)
	if err != nil {
		r.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if r.assertion != "" {
		req.Header.Set("X-Kubemoot-Person-Assertion", r.assertion)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		r.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	out := obj{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (r *rig) post(token, path string, body any) (int, obj) {
	r.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		r.t.Fatal(err)
	}
	return r.send(token, http.MethodPost, path, bytes.NewReader(raw))
}

// want posts and fails the check unless the answer has the status.
func (r *rig) want(status int, token, path string, body any) obj {
	r.t.Helper()
	got, out := r.post(token, path, body)
	if got != status {
		r.t.Fatalf("POST %s: status %d, want %d (%v)", path, got, status, out)
	}
	return out
}

// wantOneOf is want for a refusal the contract words as either of two statuses.
func (r *rig) wantOneOf(a, b int, token, path string, body any) {
	r.t.Helper()
	if got, out := r.post(token, path, body); got != a && got != b {
		r.t.Fatalf("POST %s: status %d, want %d or %d (%v)", path, got, a, b, out)
	}
}

// capabilities is what the store says it offers.
func (r *rig) capabilities() obj {
	r.t.Helper()
	if r.caps == nil {
		got, out := r.send(r.cfg.Operator, http.MethodGet, pathCaps, nil)
		if got != http.StatusOK {
			r.t.Fatalf("GET %s: status %d", pathCaps, got)
		}
		r.caps = out
	}
	return r.caps
}

// needPeople skips the check unless the store keeps people and the suite can sign for them.
func (r *rig) needPeople() {
	r.t.Helper()
	if r.capabilities()["people"] != true {
		r.t.Skip("the store's people switch is off")
	}
}

// needAssertion skips the check unless the suite can sign the door's assertions.
func (r *rig) needAssertion() {
	r.t.Helper()
	if r.cfg.Assertion == nil {
		r.t.Skip("no door assertion source configured")
	}
	r.needPeople()
}

// asserting sends the door's assertion for who with every following request.
func (r *rig) asserting(who string) {
	r.t.Helper()
	tok, err := r.cfg.Assertion(who)
	if err != nil {
		r.t.Fatalf("the door's assertion for a person: %v", err)
	}
	r.assertion = tok
}

func crewScope(crew string) obj { return obj{kScope: scopeCrew, kRef: crew} }
func personScope(who string) obj {
	return obj{kScope: scopePerson, kRef: who}
}
func mootScope() obj { return obj{kScope: scopeMoot} }

// writeBody is a write of one fact; an empty conversation or principal leaves that source member out.
func writeBody(scope obj, id, text, conv, principal string) obj {
	src := obj{}
	if conv != "" {
		src[kConv] = conv
	}
	if principal != "" {
		src[kPrin] = principal
	}
	return obj{kScope: scope, kFact: obj{kID: id, kText: text, kSource: src}}
}

func recallBody(scope obj, text string, k int) obj {
	return obj{kScope: scope, kQuery: obj{kText: text, "k": k}}
}

// list is the array a member holds.
func list(o obj, key string) []any {
	v, _ := o[key].([]any)
	return v
}

// hitIDs are the ids of a recall's hits that this run wrote.
func (r *rig) hitIDs(out obj) []string {
	var ids []string
	for _, h := range list(out, kHits) {
		if id, _ := factOf(h)[kID].(string); strings.HasPrefix(id, r.id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// factOf is the fact a hit or an export entry carries.
func factOf(v any) obj {
	m, _ := v.(obj)
	if f, ok := m[kFact].(obj); ok {
		return f
	}
	return m
}

// recallIDs recalls what this run wrote into the scope as the token's caller.
func (r *rig) recallIDs(token string, scope obj) []string {
	r.t.Helper()
	return r.hitIDs(r.want(http.StatusOK, token, pathRecall, recallBody(scope, r.id, 100)))
}

// sameSet is true when both hold the same ids, in any order.
func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, s := range a {
		seen[s]++
	}
	for _, s := range b {
		seen[s]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

// wantIDs fails the check unless what this run holds in the scope is exactly ids.
func (r *rig) wantIDs(token string, scope obj, why string, ids ...string) {
	r.t.Helper()
	if got := r.recallIDs(token, scope); !sameSet(got, ids) {
		r.t.Fatalf("%s: the scope holds %v, want %v", why, got, ids)
	}
}
