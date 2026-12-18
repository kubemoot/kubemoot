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

	"github.com/go-logr/logr/funcr"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	authorizationv1 "k8s.io/api/authorization/v1"
)

const (
	standingConv  = peerConv
	callerTidTwo  = "tb"
	errStoreAway  = "the store is away"
	incognitoBody = `{"message":"hi","incognito":true,"conversationId":"` + peerConv + `"}`
	askCrewAPath  = "/api/v1/discussions/" + crewA
	farFuture     = "2999-01-01T00:00:00Z"
	longAgo       = "2000-01-01T00:00:00Z"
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

func memKey(conversation, crew string) string { return conversation + "/" + crew }

func (s *memStanding) Put(_ context.Context, rec standingRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return err
	}
	s.recs[memKey(rec.Conversation, rec.Crew)] = rec
	return nil
}

func (s *memStanding) Get(_ context.Context, conversation, crew string) (standingRecord, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.recs[memKey(conversation, crew)]
	return rec, ok, s.check()
}

func (s *memStanding) Of(_ context.Context, conversation string) ([]standingRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []standingRecord
	for _, r := range s.recs {
		if r.Conversation == conversation {
			out = append(out, r)
		}
	}
	return out, s.check()
}

func (s *memStanding) Delete(_ context.Context, conversation, crew string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.recs, memKey(conversation, crew))
	return s.check()
}

func (s *memStanding) DeleteOf(_ context.Context, conversation string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, r := range s.recs {
		if r.Conversation == conversation {
			delete(s.recs, k)
		}
	}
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

func sampleRecord(conversation, crew string) standingRecord {
	return standingRecord{
		Conversation: conversation, Crew: crew, PrincipalID: "p-1", Incognito: true, ExpiresAt: farFuture,
	}
}

// The one contract of the door's standing store, run against every implementation.
func runStandingContract(t *testing.T, store standingStore) {
	t.Helper()
	ctx := context.Background()
	if _, found, err := store.Get(ctx, "missing", crewA); found || err != nil {
		t.Fatalf("a record never written: found=%v err=%v", found, err)
	}
	assertReadsBack(t, store)
	if names, err := standingKeysOf(ctx, store); err != nil || strings.Join(names, ",") != "c1/crew-a,c1/crew-b,c2/crew-a" {
		t.Fatalf("all records: %v err=%v", names, err)
	}
	if of, err := store.Of(ctx, "c1"); err != nil || len(of) != 2 {
		t.Fatalf("the records of one conversation: %v err=%v", of, err)
	}
	assertDeletes(t, store)
}

// assertReadsBack writes a record for each crew of a conversation and one for another conversation, and reads one back.
func assertReadsBack(t *testing.T, store standingStore) {
	t.Helper()
	ctx := context.Background()
	for _, rec := range []standingRecord{sampleRecord("c1", crewA), sampleRecord("c1", crewB), sampleRecord("c2", crewA)} {
		if err := store.Put(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	got, found, err := store.Get(ctx, "c1", crewB)
	if err != nil || !found || got.Crew != crewB || !got.Incognito || got.PrincipalID != "p-1" {
		t.Fatalf("a record read back: %+v found=%v err=%v", got, found, err)
	}
}

// standingKeysOf are the conversation/crew pairs the store holds a record of, sorted.
func standingKeysOf(ctx context.Context, store standingStore) ([]string, error) {
	all, err := store.All(ctx)
	names := make([]string, 0, len(all))
	for _, r := range all {
		names = append(names, memKey(r.Conversation, r.Crew))
	}
	sort.Strings(names)
	return names, err
}

// assertDeletes checks that one crew's record can be deleted without the other's, that a conversation's records can
// be deleted together, and that deleting what is not there is not an error.
func assertDeletes(t *testing.T, store standingStore) {
	t.Helper()
	ctx := context.Background()
	if err := store.Delete(ctx, "c1", crewA); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := store.Get(ctx, "c1", crewA); found {
		t.Fatal("a deleted record is still there")
	}
	if _, found, _ := store.Get(ctx, "c1", crewB); !found {
		t.Fatal("another crew's record went with it")
	}
	if err := store.Delete(ctx, "c1", crewA); err != nil {
		t.Fatalf("deleting a record that is not there: %v", err)
	}
	if err := store.DeleteOf(ctx, "c1"); err != nil {
		t.Fatal(err)
	}
	if left, _ := store.Of(ctx, "c1"); len(left) != 0 {
		t.Fatalf("records of a deleted conversation: %v", left)
	}
	if left, _ := store.Of(ctx, "c2"); len(left) != 1 {
		t.Fatalf("another conversation's record went too: %v", left)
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
	if _, err := m.kv.Put(context.Background(), store.key("bad", crewA), []byte("{not json")); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Get(context.Background(), "bad", crewA); found || err != nil {
		t.Fatalf("found=%v err=%v", found, err)
	}
	if keys := standingKeys(t, m); len(keys) != 0 {
		t.Fatalf("the unreadable record stayed: %v", keys)
	}
}

// standingKeys are the conversation/crew pairs of the owner bucket's standing records.
func standingKeys(t *testing.T, m peerSetup) []string {
	t.Helper()
	names, err := standingKeysOf(context.Background(), kvStanding{kv: m.kv, namespace: "ns"})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func (m peerSetup) store() kvStanding { return kvStanding{kv: m.kv, namespace: "ns"} }

func (m peerSetup) askBody(t *testing.T, token, body string) int {
	t.Helper()
	return do(t, http.MethodPost, m.srv.URL+askCrewAPath, token, body).StatusCode
}

// publishThread has the crew start a thread of the conversation, and close it when closed is set.
func (m peerSetup) publishThread(t *testing.T, crew, thread string, closed bool) {
	t.Helper()
	msgs := []map[string]interface{}{turnStart(thread, peerConv, "q")}
	if closed {
		msgs = append(msgs, msgOf(thread, thread+"-c", msgThreadClose, ""))
	}
	for _, msg := range msgs {
		publish(t, m.js, "kubemoot.discuss.ns."+crew+".broadcast."+thread, mustJSON(t, msg))
	}
}

func (m peerSetup) closeThread(t *testing.T, thread string) {
	t.Helper()
	publish(t, m.js, "kubemoot.discuss.ns."+crewA+".broadcast."+thread,
		mustJSON(t, msgOf(thread, thread+"-c", msgThreadClose, "")))
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// setExpiry rewrites the stored record of crew A's standing with the expiry.
func (m peerSetup) setExpiry(t *testing.T, expiry string) {
	t.Helper()
	rec, found, err := m.store().Get(context.Background(), standingConv, crewA)
	if err != nil || !found {
		t.Fatalf("no standing to change: found=%v err=%v", found, err)
	}
	rec.ExpiresAt = expiry
	if err := m.store().Put(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
}

func TestTheStandingIsWrittenWhenTheDoorAdmitsThePerson(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	if got := m.ask(t, tokenStaff, crewA, standingConv); got != http.StatusOK {
		t.Fatalf("ask: %d", got)
	}
	entry, err := m.kv.Get(context.Background(), m.store().key(standingConv, crewA))
	if err != nil {
		t.Fatalf("no standing written: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(entry.Value(), &fields); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// The record names itself (conversation, crew) and holds the person as the hash alone: no identity attributes.
	if strings.Join(keys, ",") != "conversation,crew,principalId" {
		t.Fatalf("the record holds %v", keys)
	}
	owner, _, _ := ownerStore{kv: m.kv}.get(context.Background(), mustScope(t, crewA), standingConv)
	if fields["principalId"] == "" || fields["principalId"] != owner.ID {
		t.Fatalf("the standing does not hold the owner record's hash: %v owner=%s", fields, owner.ID)
	}
}

func TestAnIncognitoConversationKeepsItsStandingAndWritesNothingElse(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	if got := m.askBody(t, tokenStaff, incognitoBody); got != http.StatusOK {
		t.Fatalf("ask: %d", got)
	}
	rec, found, _ := m.store().Get(context.Background(), standingConv, crewA)
	if !found || !rec.Incognito {
		t.Fatalf("the incognito conversation's standing is not kept: %+v", rec)
	}
	keys, err := m.kv.Keys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(keys)
	want := []string{bus.ConversationOwnerKey("ns", standingConv), m.store().key(standingConv, crewA)}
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
	m.closeThread(t, callerTid)
	waitFor(t, func() bool { return len(standingKeys(t, m)) == 0 })
	if _, ok := m.h.peers.askers.get(standingConv); ok {
		t.Fatal("the asker stayed in memory")
	}
}

func TestAQuestionOnItsWayKeepsTheStandingPastAnEarlierClose(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	if got := m.ask(t, tokenStaff, crewA, standingConv); got != http.StatusOK {
		t.Fatalf("the second ask: %d", got)
	}
	m.closeThread(t, callerTid)
	m.publishThread(t, crewA, callerTidTwo, false)
	waitFor(t, func() bool { return m.h.watchOf().openThreads() == 1 })
	if len(standingKeys(t, m)) != 1 {
		t.Fatal("the standing ended while a thread was open")
	}
	m.closeThread(t, callerTidTwo)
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

// An end decided on a closed conversation does not delete the standing of a question admitted after it was decided.
func TestAnEndThatAQuestionOutdatedLeavesTheStandingAlone(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	w := m.h.watchOf()
	w.mu.Lock()
	w.threads = map[string]bool{callerTid: true}
	w.pending = 0
	over := w.overLocked()
	w.mu.Unlock()
	if !over {
		t.Fatal("the watch is not over")
	}
	w.expect(1)
	w.end(context.Background())
	if len(standingKeys(t, m)) != 1 || m.h.watchOf() != w {
		t.Fatal("a question on its way lost its standing")
	}
}

// Questions admitted while threads close leave the record and the watch together: both exist or neither does.
func TestAdmittingWhileThreadsCloseNeverLeavesARecordWithoutAWatch(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			m.ask(t, tokenStaff, crewA, standingConv)
		}()
		go func() {
			defer wg.Done()
			m.publishThread(t, crewA, "r"+string(rune('a'+i)), true)
		}()
	}
	wg.Wait()
	m.closeThread(t, callerTid)
	// Every begin and end of a standing is under watchMu, so at any moment under it the record and the watch agree.
	m.h.peers.watchMu.Lock()
	held := len(standingKeys(t, m)) == 1
	cf := m.h.peers.follows[crewA]
	watched := cf != nil && cf.watches[standingConv] != nil
	m.h.peers.watchMu.Unlock()
	if held != watched {
		t.Fatalf("record %v but watch %v", held, watched)
	}
}

func TestARecordWhoseThreadIsClosedOrMissingIsIgnoredAndRemovedAtStart(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.publishThread(t, crewA, callerTid, true)
	for _, rec := range []standingRecord{sampleRecord(standingConv, crewA), sampleRecord("conv-no-thread", crewA)} {
		if err := m.store().Put(context.Background(), rec); err != nil {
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

func TestAStandingSurvivesARestartWhileItsQuestionIsStillQueued(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	if got := m.ask(t, tokenStaff, crewA, standingConv); got != http.StatusOK {
		t.Fatalf("ask: %d", got)
	}
	restarted := m.startDoor(t)
	kept, err := restarted.h.ResumeStandings(context.Background())
	if err != nil || kept != 1 {
		t.Fatalf("kept=%d err=%v", kept, err)
	}
	restarted.publishThread(t, crewA, callerTid, true)
	waitFor(t, func() bool { return len(standingKeys(t, m)) == 0 })
}

// openCrews are the standard crews with crew B open to any asker.
func openCrews() fakeCrews {
	crews := standardCrews()
	b := crews[crewB]
	b.Restrict = nil
	crews[crewB] = b
	return fakeCrews{crews}
}

func TestARestartedDoorKeepsTheStandingBeforeItsExpiryAndRefusesAnIdentityCheckItCannotMake(t *testing.T) {
	m := newPeerSetupWith(t, policyAB(), openCrews())
	m.openCallerThread(t)
	m.setExpiry(t, farFuture)
	restarted := m.startDoor(t)
	kept, err := restarted.h.ResumeStandings(context.Background())
	if err != nil || kept != 1 {
		t.Fatalf("kept=%d err=%v", kept, err)
	}
	// The Moot's use check runs for the person on a door that verifies callers, and needs their identity.
	code, got := restarted.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusForbidden || got.Reason != reasonNoStanding || len(restarted.requestsOfB(t)) != 0 {
		t.Fatalf("%d %+v", code, got)
	}
	m.closeThread(t, callerTid)
	waitFor(t, func() bool { return len(standingKeys(t, m)) == 0 })
}

// A resumed standing is trusted on a door that verifies no one, where no check needs the person's identity.
func TestARestartedDoorThatVerifiesNoOneResumesTheCallBeforeTheExpiry(t *testing.T) {
	m := newPeerSetupOpen(t, policyAB(), openCrews())
	if got := m.ask(t, "", crewA, standingConv); got != http.StatusOK {
		t.Fatalf("ask: %d", got)
	}
	m.publishThread(t, crewA, callerTid, false)
	m.setExpiry(t, farFuture)
	restarted := m.startDoor(t)
	code, got := restarted.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusAccepted || got.Outcome != bus.PeerAskResponseOutcomeAccepted {
		t.Fatalf("%d %+v", code, got)
	}
}

// With the Moot's use check enforcing and the person lacking access, a resumed standing is refused, as is any other.
func TestAResumedStandingIsRefusedWhereTheMootsUseCheckWouldRun(t *testing.T) {
	authz := newToggleAuthz()
	m := newPeerSetupAuthorizing(t, policyAB(), openCrews(), nil, authz)
	m.openCallerThread(t)
	m.setExpiry(t, farFuture)
	authz.revoke(tokenStaff)
	restarted := m.startDoor(t)
	code, got := restarted.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusForbidden || got.Reason != reasonNoStanding {
		t.Fatalf("%d %+v", code, got)
	}
}

func TestARestartedDoorRefusesAndRemovesAStandingPastItsExpiry(t *testing.T) {
	for _, expiry := range []string{longAgo, ""} {
		m := newPeerSetup(t, policyAB())
		m.openCallerThread(t)
		m.setExpiry(t, expiry)
		restarted := m.startDoor(t)
		code, got := restarted.call(t, tokenCrewA, callBody(crewB, callerTid))
		if code != http.StatusForbidden || got.Reason != reasonNoStanding {
			t.Fatalf("expiry %q: %d %+v", expiry, code, got)
		}
		if len(standingKeys(t, m)) != 0 || len(restarted.requestsOfB(t)) != 0 {
			t.Fatalf("expiry %q: the record stayed or the callee was queued", expiry)
		}
		// The person's next question brings a fresh token and is admitted as usual.
		if got := restarted.ask(t, tokenStaff, crewA, standingConv); got != http.StatusOK {
			t.Fatalf("the next question: %d", got)
		}
		if code, got := restarted.call(t, tokenCrewA, callBody(crewB, callerTid)); code != http.StatusAccepted {
			t.Fatalf("after the next question: %d %+v", code, got)
		}
	}
}

func TestADoorWithNoStandingBehavesAsBefore(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	if err := m.store().DeleteOf(context.Background(), standingConv); err != nil {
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
	rec, _, _ := m.store().Get(context.Background(), standingConv, crewA)
	rec.PrincipalID, rec.ExpiresAt = "someone-else", farFuture
	if err := m.store().Put(context.Background(), rec); err != nil {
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

func TestTwoCrewsAskedInOneConversationKeepTheirOwnStandingAcrossARestart(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	if got := m.ask(t, tokenStaff, crewB, standingConv); got != http.StatusOK {
		t.Fatalf("ask crew B: %d", got)
	}
	m.publishThread(t, crewB, callerTidTwo, false)
	if len(standingKeys(t, m)) != 2 {
		t.Fatalf("a record for each crew: %v", standingKeys(t, m))
	}
	restarted := m.startDoor(t)
	kept, err := restarted.h.ResumeStandings(context.Background())
	if err != nil || kept != 2 {
		t.Fatalf("kept=%d err=%v", kept, err)
	}
	m.closeThread(t, callerTid)
	waitFor(t, func() bool { return len(standingKeys(t, m)) == 1 })
	if _, ok := restarted.h.peers.askers.get(standingConv); !ok {
		t.Fatal("crew A's end took the conversation's asker while crew B holds a thread")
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

func newToggleAuthz() *toggleAuthz {
	return &toggleAuthz{revoked: map[string]bool{},
		inner: identity.OIDCAuthorizer{Crew: identity.CrewRef{Namespace: "ns", Name: identity.AnyCrew}}}
}

// expireInMemory gives the live asker an expiry of 2030 and the door a clock of 2031.
func expireInMemory(t *testing.T, m peerSetup) {
	t.Helper()
	a, ok := m.h.peers.askers.get(standingConv)
	if !ok {
		t.Fatal("no asker in memory")
	}
	a.expires = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	m.h.peers.askers.remember(standingConv, a)
	m.h.peers.settings.Now = func() time.Time { return time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC) }
}

func TestAPersonWhoseAccessWasRevokedIsRefusedWhenTheTokenExpires(t *testing.T) {
	authz := newToggleAuthz()
	m := newPeerSetupAuthorizing(t, policyAB(), fakeCrews{standardCrews()}, nil, authz)
	m.openCallerThread(t)
	expireInMemory(t, m)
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
	authz := newToggleAuthz()
	m := newPeerSetupAuthorizing(t, policyAB(), fakeCrews{standardCrews()}, nil, authz)
	m.openCallerThread(t)
	a, _ := m.h.peers.askers.get(standingConv)
	a.expires = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	m.h.peers.settings.Now = func() time.Time { return time.Date(2029, 1, 1, 0, 0, 0, 0, time.UTC) }
	authz.revoke(tokenStaff)
	if refusal := m.h.checkStanding(context.Background(), standingConv, a); refusal != nil {
		t.Fatalf("%+v", refusal)
	}
}

func TestADoorThatCannotReadItsStandingFailsClosed(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	restarted := m.startDoor(t)
	away := newMemStanding()
	away.away = true
	restarted.h.peers.settings.Standing = func(context.Context) (standingStore, error) { return away, nil }
	code, got := restarted.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusServiceUnavailable || got.Reason != reasonCheck {
		t.Fatalf("%d %+v", code, got)
	}
	if len(restarted.requestsOfB(t)) != 0 {
		t.Fatal("the callee was queued")
	}
}

func TestAStandingThatCannotBeWrittenLeavesThePersonUnknownButAsksOn(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	away := newMemStanding()
	away.away = true
	m.h.peers.settings.Standing = func(context.Context) (standingStore, error) { return away, nil }
	if got := m.ask(t, tokenStaff, crewA, standingConv); got != http.StatusOK {
		t.Fatalf("ask: %d", got)
	}
	if _, ok := m.h.peers.askers.get(standingConv); ok {
		t.Fatal("an asker whose standing was not kept stayed in memory")
	}
}

func TestErasingAConversationForgetsItsStandingEverywhere(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	resp := do(t, http.MethodDelete, m.srv.URL+askCrewAPath+"/"+standingConv+"?force=true", tokenStaff, "")
	if resp.StatusCode >= http.StatusBadRequest {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	if len(standingKeys(t, m)) != 0 || m.h.watchOf() != nil {
		t.Fatal("the erased conversation's standing or watch stayed")
	}
	if _, ok := m.h.peers.askers.get(standingConv); ok {
		t.Fatal("the erased conversation's asker stayed in memory")
	}
	m.publishThread(t, crewA, callerTidTwo, false)
	code, got := m.call(t, tokenCrewA, callBody(crewB, callerTidTwo))
	if code != http.StatusForbidden {
		t.Fatalf("a call after the erase passed: %d %+v", code, got)
	}
}

// watchOf is crew A's watch of the standing conversation, nil when there is none.
func (h *Handler) watchOf() *standingWatch {
	p := h.peers
	p.watchMu.Lock()
	defer p.watchMu.Unlock()
	if cf := p.follows[crewA]; cf != nil {
		return cf.watches[standingConv]
	}
	return nil
}

// A resumed standing holds no identity, so it never does less than a live one: a callee whose rule excludes the person
// is refused, as the live standing refuses them, and a callee open to any asker is called.
func TestAResumedStandingNeverReachesARestrictedCallee(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	if got := m.ask(t, tokenGuest, crewA, standingConv); got != http.StatusOK {
		t.Fatalf("the guest asks crew A: %d", got)
	}
	m.publishThread(t, crewA, callerTid, false)
	live, got := m.call(t, tokenCrewA, callBody(crewB, callerTid))
	if live != http.StatusForbidden || got.Reason != reasonPerson {
		t.Fatalf("the live standing: %d %+v", live, got)
	}
	m.setExpiry(t, farFuture)
	restarted := m.startDoor(t)
	code, got := restarted.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusForbidden || got.Reason != reasonNoStanding || len(restarted.requestsOfB(t)) != 0 {
		t.Fatalf("the resumed standing: %d %+v", code, got)
	}
}

func TestALiveAskerThatWasEvictedBehavesLikeAResumedOne(t *testing.T) {
	m := newPeerSetupWith(t, policyAB(), openCrews())
	m.openCallerThread(t)
	m.setExpiry(t, farFuture)
	m.h.peers.askers.forget(standingConv)
	code, got := m.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusForbidden || got.Reason != reasonNoStanding {
		t.Fatalf("%d %+v", code, got)
	}
}

// A peer call that comes before any question after a restart reads the record: on a door that verifies callers it is
// refused for want of the person's identity, never admitted.
func TestARestartedDoorReadsTheStandingWhenAPeerCallComesFirst(t *testing.T) {
	m := newPeerSetupWith(t, policyAB(), openCrews())
	m.openCallerThread(t)
	m.setExpiry(t, farFuture)
	restarted := m.startDoor(t)
	code, got := restarted.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusForbidden || got.Reason != reasonNoStanding {
		t.Fatalf("%d %+v", code, got)
	}
	if _, ok := restarted.h.peers.askers.get(standingConv); !ok {
		t.Fatal("the door did not read the record into memory")
	}
}

// loggedLines swaps the handler's log for one that collects its lines, until the test ends.
func loggedLines(t *testing.T) *[]string {
	t.Helper()
	var mu sync.Mutex
	lines := []string{}
	saved := handlerLog
	handlerLog = funcr.New(func(prefix, args string) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, prefix+args)
	}, funcr.Options{})
	t.Cleanup(func() { handlerLog = saved })
	return &lines
}

func TestAFailedDeleteOfARecordIsLogged(t *testing.T) {
	lines := loggedLines(t)
	away := newMemStanding()
	away.away = true
	removeRecord(context.Background(), away, standingConv, crewA)
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "Could not remove") {
		t.Fatalf("log: %v", *lines)
	}
}

func TestAnUnreadableRecordIsLoggedAsAWarningAndRemoved(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	lines := loggedLines(t)
	store := m.store()
	if _, err := m.kv.Put(context.Background(), store.key("bad", crewA), []byte("{not json")); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Get(context.Background(), "bad", crewA); found || err != nil {
		t.Fatalf("found=%v err=%v", found, err)
	}
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "could not be read") || !strings.Contains((*lines)[0], "warning") {
		t.Fatalf("log: %v", *lines)
	}
	if _, err := m.kv.Get(context.Background(), store.key("bad", crewA)); err == nil {
		t.Fatal("the unreadable record stayed")
	}
}

// A resumed asker read from a record never overwrites a live one a question made in between.
func TestAResumedAskerNeverOverwritesALiveOne(t *testing.T) {
	book := newAskerBook(8)
	live := asker{principalID: "p-1", crew: crewA, id: identity.Identity{Subject: tokenStaff}}
	resumed := standingRecord{Conversation: standingConv, Crew: crewA, PrincipalID: "p-1"}.asker()
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(2)
		go func() { defer wg.Done(); book.keepResumed(standingConv, resumed) }()
		go func() { defer wg.Done(); book.remember(standingConv, live) }()
	}
	wg.Wait()
	if got, _ := book.get(standingConv); got.resumed || got.id.Subject != tokenStaff {
		t.Fatalf("the live asker was lost: %+v", got)
	}
}
