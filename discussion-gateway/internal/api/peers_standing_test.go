package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	authorizationv1 "k8s.io/api/authorization/v1"
)

const (
	standingConv   = peerConv
	callerTidTwo   = "tb"
	errStoreAway   = "the store is away"
	incognitoBody  = `{"message":"hi","incognito":true,"conversationId":"` + peerConv + `"}`
	askCrewAPrefix = "/api/v1/discussions/" + crewA
)

// memStanding is a standingStore held in memory, with a switch that makes it unreachable.
type memStanding struct {
	mu   sync.Mutex
	recs map[string]standingRecord
	away bool
}

func newMemStanding() *memStanding { return &memStanding{recs: map[string]standingRecord{}} }

func (s *memStanding) check() error {
	if s.away {
		return errors.New(errStoreAway)
	}
	return nil
}

func (s *memStanding) Put(_ context.Context, rec standingRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recs[rec.Conversation] = rec
	return s.check()
}

func (s *memStanding) Get(_ context.Context, conversation string) (standingRecord, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.recs[conversation]
	return rec, ok, s.check()
}

func (s *memStanding) Delete(_ context.Context, conversation string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.recs, conversation)
	return s.check()
}

func (s *memStanding) All(context.Context) ([]standingRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]standingRecord, 0, len(s.recs))
	for _, r := range s.recs {
		out = append(out, r)
	}
	return out, s.check()
}

func sampleRecord(conversation string) standingRecord {
	return standingRecord{
		Conversation: conversation, Crew: crewA, PrincipalID: "p-1", Incognito: true, Issuer: identity.IssuerOIDC,
		Subject: tokenStaff, UID: "u-1", Groups: []string{groupStaff}, ExpiresAt: "2030-01-02T03:04:05Z",
	}
}

// The one contract of the door's standing store, run against every implementation.
func runStandingContract(t *testing.T, store standingStore) {
	t.Helper()
	ctx := context.Background()
	if _, found, err := store.Get(ctx, "missing"); found || err != nil {
		t.Fatalf("a record never written: found=%v err=%v", found, err)
	}
	assertReadsBack(t, store)
	if names, err := standingConversations(ctx, store); err != nil || strings.Join(names, ",") != "c1,c2" {
		t.Fatalf("all records: %v err=%v", names, err)
	}
	assertDeletes(t, store)
}

// assertReadsBack writes two records and reads one of them back whole.
func assertReadsBack(t *testing.T, store standingStore) {
	t.Helper()
	ctx := context.Background()
	for _, conv := range []string{"c1", "c2"} {
		if err := store.Put(ctx, sampleRecord(conv)); err != nil {
			t.Fatal(err)
		}
	}
	got, found, err := store.Get(ctx, "c1")
	if err != nil || !found || got.Subject != tokenStaff || !got.Incognito || got.PrincipalID != "p-1" {
		t.Fatalf("a record read back: %+v found=%v err=%v", got, found, err)
	}
}

// standingConversations are the conversations the store holds a record of, sorted.
func standingConversations(ctx context.Context, store standingStore) ([]string, error) {
	all, err := store.All(ctx)
	names := make([]string, 0, len(all))
	for _, r := range all {
		names = append(names, r.Conversation)
	}
	sort.Strings(names)
	return names, err
}

// assertDeletes checks that a record can be deleted, and that deleting one that is not there is not an error.
func assertDeletes(t *testing.T, store standingStore) {
	t.Helper()
	ctx := context.Background()
	if err := store.Delete(ctx, "c1"); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := store.Get(ctx, "c1"); found {
		t.Fatal("a deleted record is still there")
	}
	if err := store.Delete(ctx, "c1"); err != nil {
		t.Fatalf("deleting a record that is not there: %v", err)
	}
}

func TestTheStandingStoreContractHoldsForBothStores(t *testing.T) {
	t.Run("memory", func(t *testing.T) { runStandingContract(t, newMemStanding()) })
	t.Run("owner bucket", func(t *testing.T) {
		m := newPeerSetup(t, policyAB())
		runStandingContract(t, kvStanding{kv: m.kv, namespace: "ns"})
	})
}

func TestARecordThatCannotBeReadIsNotThereAndIsRemoved(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	store := kvStanding{kv: m.kv, namespace: "ns"}
	if _, err := m.kv.Put(context.Background(), store.key("bad"), []byte("{not json")); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Get(context.Background(), "bad"); found || err != nil {
		t.Fatalf("found=%v err=%v", found, err)
	}
	if keys := standingKeys(t, m); len(keys) != 0 {
		t.Fatalf("the unreadable record stayed: %v", keys)
	}
}

// standingKeys are the standing keys of the owner bucket.
func standingKeys(t *testing.T, m peerSetup) []string {
	t.Helper()
	names, err := standingConversations(context.Background(), kvStanding{kv: m.kv, namespace: "ns"})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func (m peerSetup) askBody(t *testing.T, token, body string) int {
	t.Helper()
	return do(t, http.MethodPost, m.srv.URL+askCrewAPrefix, token, body).StatusCode
}

func (m peerSetup) publishThread(t *testing.T, crew, thread string, closed bool) {
	t.Helper()
	msgs := []map[string]interface{}{turnStart(thread, peerConv, "q")}
	if closed {
		msgs = append(msgs, msgOf(thread, thread+"-c", msgThreadClose, ""))
	}
	for _, msg := range msgs {
		data, _ := json.Marshal(msg)
		publish(t, m.js, "kubemoot.discuss.ns."+crew+".broadcast."+thread, data)
	}
}

func TestTheStandingIsWrittenWhenTheDoorAdmitsThePerson(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	if got := m.ask(t, tokenStaff, crewA, standingConv); got != http.StatusOK {
		t.Fatalf("ask: %d", got)
	}
	rec, found, err := kvStanding{kv: m.kv, namespace: "ns"}.Get(context.Background(), standingConv)
	if err != nil || !found {
		t.Fatalf("no standing written: found=%v err=%v", found, err)
	}
	owner, _, _ := ownerStore{kv: m.kv}.get(context.Background(), mustScope(t, crewA), standingConv)
	if rec.PrincipalID == "" || rec.PrincipalID != owner.ID || rec.Crew != crewA || rec.Subject != tokenStaff {
		t.Fatalf("the standing does not hold the owner record's hash: %+v owner=%s", rec, owner.ID)
	}
	raw, _ := json.Marshal(rec)
	if strings.Contains(string(raw), "hi") || strings.Contains(strings.ToLower(string(raw)), "token") {
		t.Fatalf("the record holds a question or a credential: %s", raw)
	}
}

func TestAnIncognitoConversationKeepsItsStandingAndWritesNothingElse(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	if got := m.askBody(t, tokenStaff, incognitoBody); got != http.StatusOK {
		t.Fatalf("ask: %d", got)
	}
	rec, found, _ := kvStanding{kv: m.kv, namespace: "ns"}.Get(context.Background(), standingConv)
	if !found || !rec.Incognito {
		t.Fatalf("the incognito conversation's standing is not kept: %+v", rec)
	}
	keys, err := m.kv.Keys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(keys)
	want := []string{bus.ConversationOwnerKey("ns", standingConv), standingKeyPrefix + "ns." + standingConv}
	sort.Strings(want)
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Fatalf("the owner bucket holds %v, want only %v", keys, want)
	}
}

func TestTheStandingIsDeletedWhenTheThreadCloses(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	if len(standingKeys(t, m)) != 1 {
		t.Fatal("no standing while the thread is open")
	}
	publish(t, m.js, "kubemoot.discuss.ns."+crewA+".broadcast."+callerTid,
		mustJSON(t, msgOf(callerTid, callerTid+"-c", msgThreadClose, "")))
	waitFor(t, func() bool { return len(standingKeys(t, m)) == 0 })
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestAQuestionOnItsWayKeepsTheStandingPastAnEarlierClose(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	if got := m.ask(t, tokenStaff, crewA, standingConv); got != http.StatusOK {
		t.Fatalf("the second ask: %d", got)
	}
	publish(t, m.js, "kubemoot.discuss.ns."+crewA+".broadcast."+callerTid,
		mustJSON(t, msgOf(callerTid, callerTid+"-c", msgThreadClose, "")))
	m.publishThread(t, crewA, callerTidTwo, false)
	// The first thread closed and the second began: the standing outlives the close and ends with the second.
	waitFor(t, func() bool { return m.h.watchOf(crewA, standingConv).openThreads() == 1 })
	if len(standingKeys(t, m)) != 1 {
		t.Fatal("the standing ended while a thread was open")
	}
	publish(t, m.js, "kubemoot.discuss.ns."+crewA+".broadcast."+callerTidTwo,
		mustJSON(t, msgOf(callerTidTwo, callerTidTwo+"-c", msgThreadClose, "")))
	waitFor(t, func() bool { return len(standingKeys(t, m)) == 0 })
}

// openThreads is how many threads the watch has seen that are not closed.
func (w *standingWatch) openThreads() int {
	if w == nil {
		return -1
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, closed := range w.threads {
		if !closed {
			n++
		}
	}
	return n
}

func TestARecordWhoseThreadIsClosedOrMissingIsIgnoredAndRemovedAtStart(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.publishThread(t, crewA, callerTid, true)
	store := kvStanding{kv: m.kv, namespace: "ns"}
	closedRec := sampleRecord(standingConv)
	missing := sampleRecord("conv-no-thread")
	for _, rec := range []standingRecord{closedRec, missing} {
		if err := store.Put(context.Background(), rec); err != nil {
			t.Fatal(err)
		}
	}
	kept, err := m.h.ResumeStandings(context.Background())
	if err != nil || kept != 0 {
		t.Fatalf("kept=%d err=%v", kept, err)
	}
	if keys := standingKeys(t, m); len(keys) != 0 {
		t.Fatalf("records stayed: %v", keys)
	}
}

func TestARestartedDoorResumesTheCallFromTheStanding(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	restarted := m.startDoor(t)
	kept, err := restarted.h.ResumeStandings(context.Background())
	if err != nil || kept != 1 {
		t.Fatalf("kept=%d err=%v", kept, err)
	}
	code, got := restarted.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusAccepted || got.Outcome != bus.PeerAskResponseOutcomeAccepted {
		t.Fatalf("the restarted door refused a call in flight: %d %+v", code, got)
	}
	// The resumed standing ends with the thread as well.
	publish(t, m.js, "kubemoot.discuss.ns."+crewA+".broadcast."+callerTid,
		mustJSON(t, msgOf(callerTid, callerTid+"-c", msgThreadClose, "")))
	waitFor(t, func() bool { return len(standingKeys(t, m)) == 0 })
}

func TestARestartedDoorReadsTheStandingWhenAPeerCallComesFirst(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	restarted := m.startDoor(t)
	code, got := restarted.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusAccepted || got.Outcome != bus.PeerAskResponseOutcomeAccepted {
		t.Fatalf("%d %+v", code, got)
	}
}

func TestADoorWithNoStandingBehavesAsBefore(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	if err := (kvStanding{kv: m.kv, namespace: "ns"}).Delete(context.Background(), standingConv); err != nil {
		t.Fatal(err)
	}
	restarted := m.startDoor(t)
	code, got := restarted.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusForbidden || got.Reason != reasonNoStanding {
		t.Fatalf("%d %+v", code, got)
	}
}

func TestARecordOfAnotherPersonThanTheOwnerIsIgnoredAndRemoved(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	store := kvStanding{kv: m.kv, namespace: "ns"}
	rec, _, _ := store.Get(context.Background(), standingConv)
	rec.PrincipalID = "someone-else"
	if err := store.Put(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	restarted := m.startDoor(t)
	code, got := restarted.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusForbidden || got.Reason != reasonNoStanding {
		t.Fatalf("%d %+v", code, got)
	}
	if len(standingKeys(t, m)) != 0 {
		t.Fatal("the record of another person stayed")
	}
}

// toggleAuthz allows what the inner authorizer allows until the person's access is revoked.
type toggleAuthz struct {
	inner   identity.Authorizer
	mu      sync.Mutex
	revoked map[string]bool
}

func (a *toggleAuthz) revoke(subject string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.revoked[subject] = true
}

func (a *toggleAuthz) Allowed(ctx context.Context, id *identity.Identity, at authorizationv1.ResourceAttributes) (bool, error) {
	a.mu.Lock()
	gone := a.revoked[id.Subject]
	a.mu.Unlock()
	if gone {
		return false, nil
	}
	return a.inner.Allowed(ctx, id, at)
}

func TestAPersonWhoseAccessWasRevokedIsRefusedWhenTheTokenExpires(t *testing.T) {
	authz := &toggleAuthz{revoked: map[string]bool{},
		inner: identity.OIDCAuthorizer{Crew: identity.CrewRef{Namespace: "ns", Name: identity.AnyCrew}}}
	m := newPeerSetupAuthorizing(t, policyAB(), fakeCrews{standardCrews()}, nil, authz)
	m.openCallerThread(t)
	m.h.peers.now = func() time.Time { return time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC) }
	store := kvStanding{kv: m.kv, namespace: "ns"}
	rec, _, _ := store.Get(context.Background(), standingConv)
	rec.ExpiresAt = "2030-01-01T00:00:00Z"
	if err := store.Put(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	m.h.peers.askers.forget(standingConv)
	if code, got := m.call(t, tokenCrewA, callBody(crewB, callerTid)); code != http.StatusAccepted {
		t.Fatalf("an expired token whose person still has access is checked again and admitted: %d %+v", code, got)
	}
	authz.revoke(tokenStaff)
	code, got := m.call(t, tokenCrewA, strings.Replace(callBody(crewB, callerTid), "what runs", "and what runs", 1))
	if code != http.StatusForbidden || got.Reason != reasonRevoked {
		t.Fatalf("a revoked person is not refused at the next check: %d %+v", code, got)
	}
	if len(standingKeys(t, m)) != 0 {
		t.Fatal("the standing of a revoked person stayed")
	}
}

func TestATokenThatHasNotExpiredIsNotCheckedAgain(t *testing.T) {
	authz := &toggleAuthz{revoked: map[string]bool{},
		inner: identity.OIDCAuthorizer{Crew: identity.CrewRef{Namespace: "ns", Name: identity.AnyCrew}}}
	m := newPeerSetupAuthorizing(t, policyAB(), fakeCrews{standardCrews()}, nil, authz)
	m.openCallerThread(t)
	a, _ := m.h.peers.askers.get(standingConv)
	a.expires = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	m.h.peers.askers.remember(standingConv, a)
	m.h.peers.now = func() time.Time { return time.Date(2029, 1, 1, 0, 0, 0, 0, time.UTC) }
	if refusal := m.h.recheckIfExpired(context.Background(), standingConv, a); refusal != nil {
		t.Fatalf("%+v", refusal)
	}
}

func TestADoorThatCannotReadItsStandingFailsClosed(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	restarted := m.startDoor(t)
	away := newMemStanding()
	away.away = true
	restarted.h.peers.standing = away
	code, got := restarted.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusServiceUnavailable || got.Reason != reasonCheck {
		t.Fatalf("%d %+v", code, got)
	}
	if len(restarted.requestsOfB(t)) != 0 {
		t.Fatal("the callee was queued")
	}
}

func TestAStandingThatCannotBeWrittenDoesNotRefuseThePersonsQuestion(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	away := newMemStanding()
	away.away = true
	m.h.peers.standing = away
	if got := m.ask(t, tokenStaff, crewA, standingConv); got != http.StatusOK {
		t.Fatalf("ask: %d", got)
	}
}

func TestErasingAConversationRemovesItsStanding(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	resp := do(t, http.MethodDelete, m.srv.URL+askCrewAPrefix+"/"+standingConv+"?force=true", tokenStaff, "")
	if resp.StatusCode >= http.StatusBadRequest {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	if len(standingKeys(t, m)) != 0 {
		t.Fatal("the erased conversation's standing stayed")
	}
}
