package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"github.com/nats-io/nats.go/jetstream"
	authorizationv1 "k8s.io/api/authorization/v1"
)

const (
	crewA        = "crew-a"
	crewB        = "crew-b"
	crewOff      = "crew-off"
	groupStaff   = "staff"
	phaseRunning = "Running"
	// door tokens: a person is the token's text, with the groups the verifier below gives them.
	tokenStaff = "staff-person"
	tokenGuest = "guest-person"
	tokenOther = "other-staff"
)

// tokenVerifier verifies a person from the bearer token alone, as an OIDC verifier would: staff
// are in the group staff, guests in the group guest.
type tokenVerifier struct{}

func (tokenVerifier) Verify(r *http.Request) (*identity.Identity, error) {
	switch identity.BearerToken(r) {
	case tokenStaff:
		return &identity.Identity{Issuer: identity.IssuerOIDC, Subject: tokenStaff, UID: tokenStaff, Groups: []string{groupStaff}}, nil
	case tokenOther:
		return &identity.Identity{Issuer: identity.IssuerOIDC, Subject: tokenOther, UID: tokenOther, Groups: []string{groupStaff}}, nil
	case tokenGuest:
		return &identity.Identity{Issuer: identity.IssuerOIDC, Subject: tokenGuest, UID: tokenGuest, Groups: []string{"guest"}}, nil
	case "":
		return nil, identity.ErrNoCredential
	}
	return nil, identity.ErrInvalid
}

// refuses is an authorizer that refuses one person for every crew: the Moot's rule saying no.
type refuses struct {
	inner   identity.Authorizer
	subject string
}

func (r refuses) Allowed(ctx context.Context, id *identity.Identity, a authorizationv1.ResourceAttributes) (bool, error) {
	if id.Subject == r.subject {
		return false, nil
	}
	return r.inner.Allowed(ctx, id, a)
}

// fakeCrews is the namespace's crews, held in memory.
type fakeCrews struct{ crews map[string]Crew }

func (f fakeCrews) Get(_ context.Context, name string) (Crew, error) {
	c, ok := f.crews[name]
	if !ok {
		return Crew{}, ErrCrewNotFound
	}
	return c, nil
}

func (f fakeCrews) List(context.Context) ([]Crew, error) {
	out := []Crew{}
	for _, name := range []string{crewA, crewB, crewOff} {
		if c, ok := f.crews[name]; ok {
			out = append(out, c)
		}
	}
	return out, nil
}

// mootSetup is a Moot's door over a NATS: one gateway for the namespace, serving two crews, the
// second of which narrows who may ask it to the group staff.
type mootSetup struct {
	srv *httptest.Server
	js  jetstream.JetStream
	kv  jetstream.KeyValue
}

func newMootSetup(t *testing.T, allowAnonymous bool, crews map[string]Crew, refuse string) mootSetup {
	t.Helper()
	nc, js := jetStreamServer(t)
	createConversationsBucket(t, js)
	kv, err := js.KeyValue(context.Background(), ownersBucket)
	if err != nil {
		t.Fatal(err)
	}
	auth := identity.NewAuthenticator(identity.Hasher{Key: []byte("install-key")}, allowAnonymous, tokenVerifier{})
	authz := refuses{inner: identity.OIDCAuthorizer{Crew: identity.CrewRef{Namespace: "ns", Name: identity.AnyCrew}}, subject: refuse}
	mux := http.NewServeMux()
	NewHandler(nc, "ns").WithAccess(auth, authz).WithCrews(fakeCrews{crews}, identity.Restrictor{}).RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return mootSetup{srv: srv, js: js, kv: kv}
}

// history is the crew's conversations bucket, where its histories live.
func (m mootSetup) history(t *testing.T, crew string) jetstream.KeyValue {
	t.Helper()
	kv, err := m.js.KeyValue(context.Background(), bus.ConversationsBucket(crew))
	if err != nil {
		t.Fatal(err)
	}
	return kv
}

func standardCrews() map[string]Crew {
	return map[string]Crew{
		crewA:   {Name: crewA, Description: "answers about A", Enabled: true, Ready: true, Phase: phaseRunning},
		crewB:   {Name: crewB, Description: "answers about B", Enabled: true, Ready: true, Restrict: &identity.Restriction{IssuerGroups: []string{groupStaff}}},
		crewOff: {Name: crewOff, Enabled: false},
	}
}

func (m mootSetup) ask(t *testing.T, token, crew, conversation string) int {
	t.Helper()
	body := `{"message":"hi","conversationId":"` + conversation + `"}`
	return do(t, http.MethodPost, m.srv.URL+"/api/v1/discussions/"+crew, token, body).StatusCode
}

// publishTurn publishes a closed thread of the conversation on the crew's discussion subjects.
func (m mootSetup) publishTurn(t *testing.T, crew, thread, conversation string) {
	t.Helper()
	for _, msg := range []map[string]interface{}{
		turnStart(thread, conversation, "q of "+conversation),
		msgOf(thread, thread+"-s", msgSynthesis, "answer"),
		msgOf(thread, thread+"-c", msgThreadClose, ""),
	} {
		data, _ := json.Marshal(msg)
		if _, err := m.js.Publish(context.Background(), "kubemoot.discuss.ns."+crew+".broadcast."+thread, data); err != nil {
			t.Fatal(err)
		}
	}
}

func (m mootSetup) conversations(t *testing.T, token string) (int, bus.ConversationList) {
	t.Helper()
	resp := do(t, http.MethodGet, m.srv.URL+"/api/v1/conversations", token, "")
	var got bus.ConversationList
	if resp.StatusCode == http.StatusOK {
		_ = json.NewDecoder(resp.Body).Decode(&got)
	}
	return resp.StatusCode, got
}

// One conversation may involve several crews of the Moot. Its owner sees it, once, with the crews
// that answered; no one else asks on it, reads it, or sees it listed, through either crew.
func TestAConversationAcrossTwoCrewsBelongsToItsOwnerAndNoOneElse(t *testing.T) {
	m := newMootSetup(t, false, standardCrews(), "")
	if got := m.ask(t, tokenStaff, crewA, "shared"); got != http.StatusOK {
		t.Fatalf("staff asks crew A: %d", got)
	}
	if got := m.ask(t, tokenStaff, crewB, "shared"); got != http.StatusOK {
		t.Fatalf("the same person continues with crew B: %d", got)
	}
	m.publishTurn(t, crewA, "t1", "shared")
	m.publishTurn(t, crewB, "t2", "shared")

	assertNoOneElseReaches(t, m, "shared")

	code, mine := m.conversations(t, tokenStaff)
	if code != http.StatusOK || len(mine.Conversations) != 1 || mine.Conversations[0].ConversationID != "shared" {
		t.Fatalf("the owner's list: %d %+v", code, mine)
	}
	if got := strings.Join(mine.Conversations[0].Crews, ","); got != crewA+","+crewB || mine.Conversations[0].Turns != 2 {
		t.Errorf("the conversation lists the crews that answered: %q turns %d", got, mine.Conversations[0].Turns)
	}
	if code, theirs := m.conversations(t, tokenOther); code != http.StatusOK || len(theirs.Conversations) != 0 {
		t.Errorf("another person's list shows the conversation: %d %+v", code, theirs)
	}
}

// assertNoOneElseReaches checks that another person asks on, and streams, the conversation through
// neither crew.
func assertNoOneElseReaches(t *testing.T, m mootSetup, conversation string) {
	t.Helper()
	for _, crew := range []string{crewA, crewB} {
		if got := m.ask(t, tokenOther, crew, conversation); got != http.StatusNotFound {
			t.Errorf("another person asks on the conversation through %s: %d, want 404", crew, got)
		}
		resp := do(t, http.MethodGet, m.srv.URL+"/api/v1/discussions/"+crew+"/"+conversation+"/stream", tokenOther, "")
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("another person streams the conversation through %s: %d, want 404", crew, resp.StatusCode)
		}
	}
}

// A person who ends a conversation's owner record cannot attach to its history through another
// crew: while any crew holds the history, the id is not free.
func TestAnIdWithHistoryUnderOneCrewIsNotFreeThroughAnother(t *testing.T) {
	m := newMootSetup(t, false, standardCrews(), "")
	if _, err := m.history(t, crewA).Put(context.Background(), bus.ConversationHistoryKey("ns", crewA, "orphan"), []byte("[]")); err != nil {
		t.Fatal(err)
	}
	if got := m.ask(t, tokenStaff, crewB, "orphan"); got != http.StatusNotFound {
		t.Fatalf("claiming an id whose history crew A holds, through crew B: %d, want 404", got)
	}
}

func TestAnAskNamesACrewThatExistsAndIsServed(t *testing.T) {
	m := newMootSetup(t, false, standardCrews(), "")
	for _, crew := range []string{"no-such-crew", crewOff} {
		if got := m.ask(t, tokenStaff, crew, "c"); got != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", crew, got)
		}
	}
	if got := m.ask(t, tokenStaff, crewA, "c"); got != http.StatusOK {
		t.Errorf("a served crew: %d", got)
	}
}

// A crew's restriction narrows and never widens: the Moot's rule is asked first and a person it
// refuses stays refused whatever the crew names.
func TestACrewRestrictionNarrowsWhoMayAskAndNeverWidens(t *testing.T) {
	m := newMootSetup(t, true, standardCrews(), tokenOther)
	cases := []struct {
		name, token, crew string
		want              int
	}{
		{"staff, unrestricted crew", tokenStaff, crewA, http.StatusOK},
		{"guest, unrestricted crew", tokenGuest, crewA, http.StatusOK},
		{"staff, restricted crew", tokenStaff, crewB, http.StatusOK},
		{"guest, restricted crew: narrowed out", tokenGuest, crewB, http.StatusForbidden},
		{"staff the Moot refuses, restricted crew naming their group: not widened", tokenOther, crewB, http.StatusForbidden},
		{"staff the Moot refuses, unrestricted crew", tokenOther, crewA, http.StatusForbidden},
		{"anonymous, unrestricted crew (the Moot allows it)", "", crewA, http.StatusOK},
		{"anonymous, restricted crew: narrowed out", "", crewB, http.StatusForbidden},
	}
	for i, c := range cases {
		if got := m.ask(t, c.token, c.crew, "conv-"+string(rune('a'+i))); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

// A restriction that cannot be checked refuses.
func TestACrewRestrictionThatCannotBeCheckedRefuses(t *testing.T) {
	crews := standardCrews()
	crews[crewB] = Crew{Name: crewB, Enabled: true, Restrict: &identity.Restriction{ConnectedAccount: "library"}}
	m := newMootSetup(t, false, crews, "")
	if got := m.ask(t, tokenStaff, crewB, "c"); got != http.StatusServiceUnavailable && got != http.StatusForbidden {
		t.Fatalf("a connectedAccount restriction with no broker admitted: %d", got)
	}
}

// The list shows no more than an ask would allow.
func TestTheDoorListsOnlyTheCrewsTheCallerMayAsk(t *testing.T) {
	m := newMootSetup(t, true, standardCrews(), "")
	names := func(token string) string {
		t.Helper()
		resp := do(t, http.MethodGet, m.srv.URL+"/api/v1/crews", token, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("list: %d", resp.StatusCode)
		}
		var list crewList
		if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
			t.Fatal(err)
		}
		out := make([]string, 0, len(list.Crews))
		for _, c := range list.Crews {
			out = append(out, c.Name)
		}
		return strings.Join(out, ",")
	}
	if got := names(tokenStaff); got != crewA+","+crewB {
		t.Errorf("staff: %q", got)
	}
	if got := names(tokenGuest); got != crewA {
		t.Errorf("guest: %q, want only the unrestricted crew", got)
	}
	if got := names(""); got != crewA {
		t.Errorf("anonymous: %q", got)
	}
	resp := do(t, http.MethodGet, m.srv.URL+"/api/v1/crews", tokenStaff, "")
	var list crewList
	_ = json.NewDecoder(resp.Body).Decode(&list)
	if list.Crews[0].Description != "answers about A" || !list.Crews[0].Ready || list.Crews[0].Phase != phaseRunning {
		t.Errorf("a listed crew carries its description and readiness: %+v", list.Crews[0])
	}
}

// Deleting a conversation through one crew leaves its owner record while another crew still holds
// its history, so the other crew's history is never left without an owner or free to claim.
func TestDeletingThroughOneCrewKeepsTheOwnerWhileAnotherCrewHoldsHistory(t *testing.T) {
	m := newMootSetup(t, false, standardCrews(), "")
	if got := m.ask(t, tokenStaff, crewA, "shared"); got != http.StatusOK {
		t.Fatalf("ask: %d", got)
	}
	ctx := context.Background()
	for _, crew := range []string{crewA, crewB} {
		if _, err := m.history(t, crew).Put(ctx, bus.ConversationHistoryKey("ns", crew, "shared"), []byte(`{"turns":[]}`)); err != nil {
			t.Fatal(err)
		}
	}
	if got := do(t, http.MethodDelete, m.srv.URL+"/api/v1/discussions/"+crewA+"/shared", tokenStaff, "").StatusCode; got != http.StatusOK {
		t.Fatalf("delete through crew A: %d", got)
	}
	if _, err := m.kv.Get(ctx, bus.ConversationOwnerKey("ns", "shared")); err != nil {
		t.Errorf("the owner record went while crew B still holds the history: %v", err)
	}
	if got := m.ask(t, tokenOther, crewB, "shared"); got != http.StatusNotFound {
		t.Errorf("another person claims the conversation crew B still holds: %d, want 404", got)
	}
	if got := do(t, http.MethodDelete, m.srv.URL+"/api/v1/discussions/"+crewB+"/shared", tokenStaff, "").StatusCode; got != http.StatusOK {
		t.Fatalf("delete through crew B: %d", got)
	}
	if _, err := m.kv.Get(ctx, bus.ConversationOwnerKey("ns", "shared")); err == nil {
		t.Error("the owner record outlived the last crew's history")
	}
}

// A Moot that allows anonymous callers and verifies no one still serves only crews that exist and
// are served, and a crew's restriction refuses the anonymous caller there too.
func TestADoorThatVerifiesNoOneStillAppliesTheCrewsRules(t *testing.T) {
	nc, js := jetStreamServer(t)
	createConversationsBucket(t, js)
	mux := http.NewServeMux()
	NewHandler(nc, "ns").WithCrews(fakeCrews{standardCrews()}, identity.Restrictor{}).RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	ask := func(crew string) int {
		return do(t, http.MethodPost, srv.URL+"/api/v1/discussions/"+crew, "", `{"message":"hi"}`).StatusCode
	}
	for crew, want := range map[string]int{
		crewA: http.StatusOK, crewB: http.StatusForbidden, crewOff: http.StatusNotFound,
		"no-such-crew": http.StatusNotFound, identity.AnyCrew: http.StatusNotFound,
	} {
		if got := ask(crew); got != want {
			t.Errorf("%s: %d, want %d", crew, got, want)
		}
	}
	resp := do(t, http.MethodGet, srv.URL+"/api/v1/crews", "", "")
	var list crewList
	_ = json.NewDecoder(resp.Body).Decode(&list)
	if len(list.Crews) != 1 || list.Crews[0].Name != crewA {
		t.Errorf("the list offers the anonymous caller only the unrestricted crew: %+v", list.Crews)
	}
}

// The wildcard is no crew: a door that guards every crew of the namespace must not take it for one.
func TestTheWildcardIsNotACrewName(t *testing.T) {
	m := newMootSetup(t, false, standardCrews(), "")
	if got := m.ask(t, tokenStaff, identity.AnyCrew, "c"); got != http.StatusNotFound {
		t.Errorf("asking crew *: %d, want 404", got)
	}
}
