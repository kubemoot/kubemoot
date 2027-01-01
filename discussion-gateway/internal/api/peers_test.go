package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"github.com/kubemoot/kubemoot/operator/pkg/lineage"
	"github.com/kubemoot/kubemoot/operator/pkg/peerpolicy"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
	natsclient "github.com/kubemoot/kubemoot/discussion-gateway/internal/nats"
)

const (
	tokenCrewA    = "agents-of-crew-a"
	tokenCrewB    = "agents-of-crew-b"
	tokenStranger = "someone-else"
	callerTid     = "ta"
	peerConv      = "conv-peer"
	peerAskPath   = "/api/v1/peers/ask"
)

// crewVerifier gives each agents' ServiceAccount token the identity the API server would.
type crewVerifier struct{}

func (crewVerifier) Review(_ context.Context, token string) (*identity.Identity, error) {
	subject := map[string]string{
		tokenCrewA:    "system:serviceaccount:ns:crew-a-agents",
		tokenCrewB:    "system:serviceaccount:ns:crew-b-agents",
		tokenStranger: "system:serviceaccount:ns:default",
	}[token]
	if subject == "" {
		return nil, identity.ErrInvalid
	}
	return &identity.Identity{Issuer: identity.IssuerKubernetes, Subject: subject}, nil
}

type peerSetup struct {
	mootSetup
	policy string
	// h is the door, and the rest is what built it, so a test can start another door on the same bus.
	h       *Handler
	nc      *natsclient.Client
	crews   CrewDirectory
	authz   identity.Authorizer
	recruit RecruitmentStore
	// open makes the door verify no one.
	open bool
}

func newPeerSetup(t *testing.T, policy peerpolicy.Policy) peerSetup {
	t.Helper()
	return newPeerSetupWith(t, policy, fakeCrews{standardCrews()})
}

func newPeerSetupWith(t *testing.T, policy peerpolicy.Policy, crews CrewDirectory) peerSetup {
	t.Helper()
	return newPeerSetupRecruiting(t, policy, crews, nil)
}

// newPeerSetupRecruiting is a peer setup whose door also knows the namespace's Recruitments (nil: it knows none).
func newPeerSetupRecruiting(t *testing.T, policy peerpolicy.Policy, crews CrewDirectory, recruits RecruitmentStore) peerSetup {
	t.Helper()
	authz := refuses{inner: identity.OIDCAuthorizer{Crew: identity.CrewRef{Namespace: "ns", Name: identity.AnyCrew}}}
	return newPeerSetupAuthorizing(t, policy, crews, recruits, authz)
}

// newPeerSetupAuthorizing is a peer setup whose door asks the given authorizer what a person may use.
func newPeerSetupAuthorizing(
	t *testing.T, policy peerpolicy.Policy, crews CrewDirectory, recruits RecruitmentStore, authz identity.Authorizer,
) peerSetup {
	t.Helper()
	nc, js := jetStreamServer(t)
	createConversationsBucket(t, js)
	kv, err := js.KeyValue(context.Background(), ownersBucket)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), peerpolicy.FileName)
	setPolicy(t, file, policy)
	m := peerSetup{mootSetup: mootSetup{js: js, kv: kv}, policy: file, nc: nc, crews: crews, authz: authz, recruit: recruits}
	return m.startDoor(t)
}

// startDoor is a new door on the setup's bus, with nothing in memory: what a restart leaves.
func (m peerSetup) startDoor(t *testing.T) peerSetup {
	t.Helper()
	auth := identity.NewAuthenticator(identity.Hasher{Key: []byte("install-key")}, false, tokenVerifier{})
	mux := http.NewServeMux()
	h := NewHandler(m.nc, "ns").WithCrews(m.crews, identity.Restrictor{}).
		WithPeers(PeerSettings{PolicyFile: m.policy, Verifier: crewVerifier{}})
	if !m.open {
		h.WithAccess(auth, m.authz)
	}
	if m.recruit != nil {
		h.WithRecruitments(m.recruit)
	}
	h.RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	m.srv, m.h = srv, h
	return m
}

func setPolicy(t *testing.T, file string, p peerpolicy.Policy) {
	t.Helper()
	data, err := p.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func policyAB() peerpolicy.Policy {
	p := peerpolicy.Default()
	p.Enabled = true
	p.Calls = map[string][]string{crewA: {crewB}}
	return p
}

// openCallerThread has the person ask crew A and the crew's thread start, so the call has a thread to be
// made from and a person to ask for.
func (m peerSetup) openCallerThread(t *testing.T) {
	t.Helper()
	if got := m.ask(t, tokenStaff, crewA, peerConv); got != http.StatusOK {
		t.Fatalf("the person asks crew A: %d", got)
	}
	data, _ := json.Marshal(turnStart(callerTid, peerConv, "q"))
	if _, err := m.js.Publish(context.Background(), "kubemoot.discuss.ns."+crewA+".broadcast."+callerTid, data); err != nil {
		t.Fatal(err)
	}
}

func (m peerSetup) call(t *testing.T, token, body string) (int, bus.PeerAskResponse) {
	t.Helper()
	resp := do(t, http.MethodPost, m.srv.URL+peerAskPath, token, body)
	var got bus.PeerAskResponse
	_ = json.NewDecoder(resp.Body).Decode(&got)
	_ = resp.Body.Close()
	return resp.StatusCode, got
}

func callBody(callee, thread string) string {
	return `{"callee":"` + callee + `","question":"what runs on the nodes","threadId":"` + thread + `","conversationId":"` + peerConv + `"}`
}

// requestsOfB are the questions queued on crew B's request subject by the door.
func (m peerSetup) requestsOfB(t *testing.T) []bus.DiscussionRequest {
	t.Helper()
	pending, err := readRequestQueue(context.Background(), m.js, mustScope(t, crewB))
	if err != nil {
		t.Fatal(err)
	}
	out := make([]bus.DiscussionRequest, 0, len(pending))
	for _, p := range pending {
		out = append(out, p.req)
	}
	return out
}

func recordsOf(t *testing.T, m peerSetup) []lineage.Record {
	t.Helper()
	records, err := lineage.KV{Bucket: m.kv}.Of(context.Background(), peerConv)
	if err != nil {
		t.Fatal(err)
	}
	return records
}

// A listed pair, from an open thread of the caller, as the person who asked it: the question is queued on
// the callee with the call's request id, the caller crew and the person's principal, and the lineage records it.
func TestAListedPairCallsTheCalleeAsTheCallersPerson(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	code, got := m.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusAccepted || got.Outcome != bus.PeerAskResponseOutcomeAccepted || got.RequestID == "" {
		t.Fatalf("the call: %d %+v", code, got)
	}
	assertCalleeQueued(t, m, got.RequestID)
	records := recordsOf(t, m)
	if len(records) != 1 || records[0].CallerThread != callerTid || records[0].CalleeCrew != crewB || records[0].Depth != 1 {
		t.Fatalf("the lineage: %+v", records)
	}
}

// assertCalleeQueued checks the callee's request names the call, its caller, the conversation and a person.
func assertCalleeQueued(t *testing.T, m peerSetup, requestID string) {
	t.Helper()
	queued := m.requestsOfB(t)
	if len(queued) != 1 {
		t.Fatalf("the callee's queue: %+v", queued)
	}
	q := queued[0]
	if q.RequestID != requestID || q.CallerCrew != crewA || q.ConversationID != peerConv || q.Principal == nil {
		t.Fatalf("the callee's request: %+v", q)
	}
}

// Each refusal keeps the call off the callee's queue and writes no lineage.
func TestACallTheDoorRefusesQueuesNothing(t *testing.T) {
	cases := map[string]struct {
		token  string
		body   string
		policy func(*peerpolicy.Policy)
		code   int
	}{
		"policy off":           {tokenCrewA, callBody(crewB, callerTid), func(p *peerpolicy.Policy) { p.Enabled = false }, http.StatusForbidden},
		"pair not listed":      {tokenCrewA, callBody(crewOff, callerTid), nil, http.StatusForbidden},
		"reverse of a pair":    {tokenCrewB, callBody(crewA, callerTid), nil, http.StatusForbidden},
		"no such thread":       {tokenCrewA, callBody(crewB, "nope"), nil, http.StatusForbidden},
		"another conversation": {tokenCrewA, `{"callee":"crew-b","question":"q","threadId":"ta","conversationId":"other-conv"}`, nil, http.StatusForbidden},
		"not a crew account":   {tokenStranger, callBody(crewB, callerTid), nil, http.StatusForbidden},
		"no token":             {"", callBody(crewB, callerTid), nil, http.StatusUnauthorized},
		"blank question":       {tokenCrewA, `{"callee":"crew-b","question":" ","threadId":"ta","conversationId":"conv-peer"}`, nil, http.StatusBadRequest},
		"callee as a path":     {tokenCrewA, callBody("../crew-b", callerTid), nil, http.StatusBadRequest},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := policyAB()
			if c.policy != nil {
				c.policy(&p)
			}
			m := newPeerSetup(t, p)
			m.openCallerThread(t)
			code, _ := m.call(t, c.token, c.body)
			if code != c.code && (c.token != "" || code != http.StatusForbidden) {
				t.Errorf("status %d, want %d", code, c.code)
			}
			if len(m.requestsOfB(t)) != 0 || len(recordsOf(t, m)) != 0 {
				t.Errorf("a refused call left a trace")
			}
		})
	}
}

// The callee's asker rule is the person's: crew B admits staff only, and a guest's conversation is refused.
func TestThePersonsStandingDecidesWhetherTheCalleeIsCalled(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	if got := m.ask(t, tokenGuest, crewA, peerConv); got != http.StatusOK {
		t.Fatalf("the guest asks crew A: %d", got)
	}
	data, _ := json.Marshal(turnStart(callerTid, peerConv, "q"))
	if _, err := m.js.Publish(context.Background(), "kubemoot.discuss.ns."+crewA+".broadcast."+callerTid, data); err != nil {
		t.Fatal(err)
	}
	code, got := m.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusForbidden || got.Outcome != bus.PeerAskResponseOutcomeRefused {
		t.Fatalf("the guest's crew calls a crew the guest may not ask: %d %+v", code, got)
	}
	if len(m.requestsOfB(t)) != 0 {
		t.Fatal("the callee was queued")
	}
	if !strings.Contains(peerAnswerOf(t, m, crewA, callerTid), reasonPerson) {
		t.Fatal("the refusal is not a peer_answer in the caller's thread")
	}
}

// peerAnswerOf is the content of the last peer_answer in the thread of the crew.
func peerAnswerOf(t *testing.T, m peerSetup, crew, thread string) string {
	t.Helper()
	out := ""
	err := readSubject(context.Background(), m.js, mustScope(t, crew), threadFilter(mustScope(t, crew), thread), func(d discussMsg) {
		if d.data.MessageType == msgPeerAnswer {
			out = d.data.Content
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Depth, a repeat of a crew and the per-thread count are the lineage's: a callee that calls back is
// refused as a cycle, and a call past the limit is refused, with no clock anywhere.
func TestTheLineageRefusesACycleAndTheCallLimit(t *testing.T) {
	p := policyAB()
	p.Calls[crewB] = []string{crewA}
	p.MaxCallsPerThread = 1
	m := newPeerSetup(t, p)
	m.openCallerThread(t)
	if code, _ := m.call(t, tokenCrewA, callBody(crewB, callerTid)); code != http.StatusAccepted {
		t.Fatalf("the first call: %d", code)
	}
	code, got := m.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusForbidden || !strings.Contains(got.Reason, lineage.ErrCallLimit.Error()) {
		t.Fatalf("a second call of the thread: %d %+v", code, got)
	}
	if len(m.requestsOfB(t)) != 1 {
		t.Fatal("the refused call was queued")
	}
}

// A door with no peer settings refuses every call; so does one whose policy file is missing.
func TestADoorWithoutPeersOrPolicyAllowsNoCall(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	if err := os.Remove(m.policy); err != nil {
		t.Fatal(err)
	}
	if code, _ := m.call(t, tokenCrewA, callBody(crewB, callerTid)); code != http.StatusForbidden {
		t.Fatalf("a missing policy: %d", code)
	}
	setPolicy(t, m.policy, policyAB())
	if code, _ := m.call(t, tokenCrewA, callBody(crewB, callerTid)); code != http.StatusAccepted {
		t.Fatalf("a policy edited back in is read at once: %d", code)
	}
	plain := newMootSetup(t, false, standardCrews(), "")
	if resp := do(t, http.MethodPost, plain.srv.URL+peerAskPath, tokenCrewA, callBody(crewB, callerTid)); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("a door with no peers: %d", resp.StatusCode)
	}
}

// Stopping the conversation through the caller stops the callee's thread too.
func TestStoppingTheCallersThreadEndsTheCall(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	code, got := m.call(t, tokenCrewA, callBody(crewB, callerTid))
	if code != http.StatusAccepted {
		t.Fatalf("the call: %d", code)
	}
	// the callee's coordinator takes the request and starts a thread
	start := turnStart("tb", peerConv, "q")
	start["metadata"].(map[string]interface{})[metaRequestID] = got.RequestID
	data, _ := json.Marshal(start)
	publish(t, m.js, "kubemoot.discuss.ns."+crewB+".broadcast.tb", data)
	closeThread := func(crew, thread string) {
		d, _ := json.Marshal(msgOf(thread, thread+"-close", msgThreadClose, ""))
		publish(t, m.js, "kubemoot.discuss.ns."+crew+".broadcast."+thread, d)
	}
	waitFor(t, func() bool { return joined(t, m) })
	closeThread(crewA, callerTid)
	waitFor(t, func() bool {
		r := recordsOf(t, m)
		return len(r) == 1 && r[0].StopRequested && r[0].Outcome == ""
	})
	if len(controlsOfType(t, m, crewB, "tb", bus.DiscussionMessageMessageTypeStopRequested)) == 0 {
		t.Fatal("the callee's thread was not asked to stop")
	}
	// the call is canceled once the callee's thread has closed, and not before
	closeThread(crewB, "tb")
	waitFor(t, func() bool {
		r := recordsOf(t, m)
		return len(r) == 1 && r[0].Outcome == lineage.OutcomeCanceled
	})
}

func joined(t *testing.T, m peerSetup) bool {
	t.Helper()
	r := recordsOf(t, m)
	return len(r) == 1 && r[0].CalleeThread == "tb"
}

func publish(t *testing.T, js jetstream.JetStream, subject string, data []byte) {
	t.Helper()
	if _, err := js.Publish(context.Background(), subject, data); err != nil {
		t.Fatal(err)
	}
}

// waitFor polls a state until it holds; the deadline is the test's safety net, not its flow.
func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("the state did not come about")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func mustScope(t *testing.T, crew string) crewscope.Scope {
	t.Helper()
	s, err := crewscope.New("ns", crew)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// controlsOf are the control messages in the thread of the crew, by their action.
func controlsOf(t *testing.T, m peerSetup, crew, thread string) []string {
	t.Helper()
	return controlsOfType(t, m, crew, thread, bus.DiscussionMessageMessageTypeThreadPause)
}

// controlsOfType are the messages of one type in the thread of the crew.
func controlsOfType(t *testing.T, m peerSetup, crew, thread string, typ bus.DiscussionMessageMessageType) []string {
	t.Helper()
	var out []string
	err := readSubject(context.Background(), m.js, mustScope(t, crew), threadFilter(mustScope(t, crew), thread), func(d discussMsg) {
		if d.data.MessageType == typ {
			out = append(out, d.data.Content)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A pause of the conversation through the caller reaches the callee's open thread, which the lineage names,
// and a delete erases the lineage with the conversation.
func TestConversationControlsReachThePeerThreadsTheLineageNames(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	_, got := m.call(t, tokenCrewA, callBody(crewB, callerTid))
	start := turnStart("tb", peerConv, "q")
	start["metadata"].(map[string]interface{})[metaRequestID] = got.RequestID
	data, _ := json.Marshal(start)
	publish(t, m.js, "kubemoot.discuss.ns."+crewB+".broadcast.tb", data)
	waitFor(t, func() bool { return joined(t, m) })

	if resp := do(t, http.MethodPost, m.srv.URL+"/api/v1/discussions/"+crewA+"/"+peerConv+"/pause", tokenStaff, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("pause: %d", resp.StatusCode)
	}
	if len(controlsOf(t, m, crewB, "tb")) == 0 || len(controlsOf(t, m, crewA, callerTid)) == 0 {
		t.Fatal("the pause did not reach both crews' threads")
	}
	url := m.srv.URL + "/api/v1/discussions/" + crewA + "/" + peerConv + "?force=true"
	if resp := do(t, http.MethodDelete, url, tokenStaff, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	if len(recordsOf(t, m)) != 0 {
		t.Fatal("the lineage outlived the conversation")
	}
}

// Calls racing on one thread, as the agent may make by calling the tool several times at once, admit exactly
// the policy's limit: the slot of each call is claimed atomically in the bucket, not decided from a read.
func TestParallelCallsFromOneThreadAdmitExactlyTheLimit(t *testing.T) {
	p := policyAB()
	p.MaxCallsPerThread = 3
	p.MaxDepth = 3
	m := newPeerSetup(t, p)
	m.openCallerThread(t)
	const callers = 10
	codes := make(chan int, callers)
	for i := 0; i < callers; i++ {
		go func() {
			code, _ := m.call(t, tokenCrewA, callBody(crewB, callerTid))
			codes <- code
		}()
	}
	accepted := 0
	for i := 0; i < callers; i++ {
		if <-codes == http.StatusAccepted {
			accepted++
		}
	}
	if accepted != 3 || len(m.requestsOfB(t)) != 3 || len(recordsOf(t, m)) != 3 {
		t.Fatalf("accepted %d, queued %d, records %d", accepted, len(m.requestsOfB(t)), len(recordsOf(t, m)))
	}
}

// A conversation id of another conversation than the thread's is refused, and a body with none is invalid.
func TestACallMustNameTheConversationOfItsThread(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	none := `{"callee":"crew-b","question":"q","threadId":"ta"}`
	if code, _ := m.call(t, tokenCrewA, none); code != http.StatusBadRequest {
		t.Fatalf("no conversation id: %d", code)
	}
	other := `{"callee":"crew-b","question":"q","threadId":"ta","conversationId":"someone-elses"}`
	if code, _ := m.call(t, tokenCrewA, other); code != http.StatusForbidden {
		t.Fatalf("another conversation: %d", code)
	}
	if len(m.requestsOfB(t)) != 0 {
		t.Fatal("a refused call was queued")
	}
}

// A conversation asked incognito stays incognito on the callee.
func TestAnIncognitoConversationIsIncognitoOnTheCallee(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	body := `{"message":"hi","conversationId":"` + peerConv + `","incognito":true}`
	if resp := do(t, http.MethodPost, m.srv.URL+"/api/v1/discussions/"+crewA, tokenStaff, body); resp.StatusCode != http.StatusOK {
		t.Fatalf("ask: %d", resp.StatusCode)
	}
	data, _ := json.Marshal(turnStart(callerTid, peerConv, "q"))
	publish(t, m.js, "kubemoot.discuss.ns."+crewA+".broadcast."+callerTid, data)
	if code, _ := m.call(t, tokenCrewA, callBody(crewB, callerTid)); code != http.StatusAccepted {
		t.Fatalf("the call: %d", code)
	}
	if queued := m.requestsOfB(t); len(queued) != 1 || !queued[0].Incognito {
		t.Fatalf("the callee's request: %+v", queued)
	}
}

// liveCrews is a namespace's crews that change while a test runs, and say so as a CrewWatcher does.
type liveCrews struct {
	mu      sync.Mutex
	crews   map[string]Crew
	changed chan struct{}
}

func newLiveCrews() *liveCrews {
	return &liveCrews{crews: standardCrews(), changed: make(chan struct{}, 1)}
}

func (l *liveCrews) Get(ctx context.Context, name string) (Crew, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return fakeCrews{l.crews}.Get(ctx, name)
}

func (l *liveCrews) List(ctx context.Context) ([]Crew, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return fakeCrews{l.crews}.List(ctx)
}

func (l *liveCrews) Changes(context.Context) (<-chan struct{}, error) {
	l.changed <- struct{}{} // a watch says so once when it begins
	return l.changed, nil
}

// set changes a crew and wakes the watchers.
func (l *liveCrews) set(c Crew) {
	l.mu.Lock()
	l.crews[c.Name] = c
	l.mu.Unlock()
	select {
	case l.changed <- struct{}{}:
	default:
	}
}

// A call whose callee crew stops being ready before it began a thread is ended unavailable, and the caller's
// thread, which is held while the call has no outcome, reads why. Nothing waits for a time to pass.
func TestACalleeThatStopsBeingReadyEndsTheCallUnavailable(t *testing.T) {
	crews := newLiveCrews()
	m := newPeerSetupWith(t, policyAB(), crews)
	m.openCallerThread(t)
	if code, _ := m.call(t, tokenCrewA, callBody(crewB, callerTid)); code != http.StatusAccepted {
		t.Fatalf("the call: %d", code)
	}
	down := crews.crews[crewB]
	down.Ready = false
	crews.set(down)

	waitFor(t, func() bool {
		r := recordsOf(t, m)
		return len(r) == 1 && r[0].Outcome == lineage.OutcomeUnavailable
	})
	waitFor(t, func() bool { return strings.Contains(peerAnswerOf(t, m, crewA, callerTid), reasonNotReady) })
}

// A crew that stays ready leaves the call alone, whatever else about the crews changes.
func TestAChangeToAnotherCrewLeavesTheCallAlone(t *testing.T) {
	crews := newLiveCrews()
	m := newPeerSetupWith(t, policyAB(), crews)
	m.openCallerThread(t)
	if code, _ := m.call(t, tokenCrewA, callBody(crewB, callerTid)); code != http.StatusAccepted {
		t.Fatalf("the call: %d", code)
	}
	other := crews.crews[crewA]
	other.Ready = false
	crews.set(other)
	crews.set(crews.crews[crewB])
	time.Sleep(200 * time.Millisecond)
	if r := recordsOf(t, m); len(r) != 1 || r[0].Outcome != "" {
		t.Fatalf("%+v", r)
	}
}

// The callee of an incognito conversation is given no person assertion, so it has no person scope in the Moot's
// store, and the call's lineage holds no principal. The same call of an ordinary conversation is given one.
func TestTheCalleeOfAnIncognitoConversationHasNoPersonScope(t *testing.T) {
	for _, incognito := range []bool{false, true} {
		m := newPeerSetup(t, policyAB())
		signer, _ := personKeys(t)
		m.h.WithPersonSigner(signer)
		body := `{"message":"hi","conversationId":"` + peerConv + `","incognito":` + strconv.FormatBool(incognito) + `}`
		if resp := do(t, http.MethodPost, m.srv.URL+"/api/v1/discussions/"+crewA, tokenStaff, body); resp.StatusCode != http.StatusOK {
			t.Fatalf("ask: %d", resp.StatusCode)
		}
		data, _ := json.Marshal(turnStart(callerTid, peerConv, "q"))
		publish(t, m.js, "kubemoot.discuss.ns."+crewA+".broadcast."+callerTid, data)
		if code, _ := m.call(t, tokenCrewA, callBody(crewB, callerTid)); code != http.StatusAccepted {
			t.Fatalf("the call: %d", code)
		}
		queued := m.requestsOfB(t)
		if len(queued) != 1 || queued[0].Principal == nil || queued[0].Incognito != incognito {
			t.Fatalf("incognito=%v: the callee's request: %+v", incognito, queued)
		}
		if has := queued[0].Principal.Assertion != ""; has == incognito {
			t.Fatalf("incognito=%v but the callee's request has an assertion: %v", incognito, has)
		}
		raw, _ := json.Marshal(recordsOf(t, m))
		if strings.Contains(string(raw), queued[0].Principal.ID) {
			t.Fatalf("the lineage holds the person: %s", raw)
		}
	}
}

// The order of a close: the call is queued, the caller's thread closes, the queued question is dropped, and nothing
// of the callee runs.
func TestACallerThatClosesFirstLeavesNothingQueuedAndNothingRunning(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	if code, _ := m.call(t, tokenCrewA, callBody(crewB, callerTid)); code != http.StatusAccepted {
		t.Fatalf("the call: %d", code)
	}
	if len(m.requestsOfB(t)) != 1 {
		t.Fatal("the callee's question was not queued")
	}
	publish(t, m.js, "kubemoot.discuss.ns."+crewA+".broadcast."+callerTid,
		mustJSON(t, msgOf(callerTid, callerTid+"-c", msgThreadClose, "")))
	waitFor(t, func() bool { return len(m.requestsOfB(t)) == 0 })
	waitFor(t, func() bool {
		recs := recordsOf(t, m)
		return len(recs) == 1 && recs[0].Outcome == lineage.OutcomeCanceled
	})
	if recs := recordsOf(t, m); recs[0].CalleeThread != "" {
		t.Fatalf("a callee thread began: %+v", recs[0])
	}
	if got := controlsOf(t, m, crewB, callerTid); len(got) != 0 {
		t.Fatalf("the callee was sent controls: %v", got)
	}
}

// A direct ask of an incognito conversation is given the person assertion as before: only the callee of a peer call
// is withheld it.
func TestADirectIncognitoAskStillCarriesThePersonAssertion(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	signer, _ := personKeys(t)
	m.h.WithPersonSigner(signer)
	if got := m.askBody(t, tokenStaff, incognitoBody); got != http.StatusOK {
		t.Fatalf("ask: %d", got)
	}
	pending, err := readRequestQueue(context.Background(), m.js, mustScope(t, crewA))
	if err != nil || len(pending) != 1 || pending[0].req.Principal == nil || pending[0].req.Principal.Assertion == "" {
		t.Fatalf("the direct ask's request: %+v err=%v", pending, err)
	}
}

// dropQueued, the real one, against a request stream: it removes the call's own question and no other, and it
// cannot take back a question the callee's coordinator already took.
func TestDropQueuedRemovesOnlyTheCallsOwnQuestionAndNotOneTheCalleeTook(t *testing.T) {
	m := newPeerSetup(t, policyAB())
	m.openCallerThread(t)
	for range 2 {
		if code, _ := m.call(t, tokenCrewA, callBody(crewB, callerTid)); code != http.StatusAccepted {
			t.Fatalf("the call: %d", code)
		}
	}
	queued := m.requestsOfB(t)
	if len(queued) != 2 {
		t.Fatalf("queued %d", len(queued))
	}
	scope := mustScope(t, crewB)
	m.coordinatorTakesOne(t, scope)
	m.assertDropsOnlyTheOwnQuestion(t, queued)
}

// assertDropsOnlyTheOwnQuestion drops each of two queued calls' questions, the first of which the callee took.
func (m peerSetup) assertDropsOnlyTheOwnQuestion(t *testing.T, queued []bus.DiscussionRequest) {
	t.Helper()
	world := peerWorld{h: m.h}
	byID := map[string]lineage.Record{}
	for _, r := range recordsOf(t, m) {
		byID[r.RequestID] = r
	}
	first, second := byID[queued[0].RequestID], byID[queued[1].RequestID]
	if removed, err := world.dropQueued(context.Background(), first); err != nil || removed {
		t.Fatalf("a question the callee took was taken back: removed=%v err=%v", removed, err)
	}
	if removed, err := world.dropQueued(context.Background(), lineage.Record{RequestID: "req-unknown", CalleeCrew: crewB}); err != nil || removed {
		t.Fatalf("a call with no question queued: removed=%v err=%v", removed, err)
	}
	if len(m.requestsOfB(t)) != 2 {
		t.Fatal("a question was removed that should stay")
	}
	m.assertDropsTheSecond(t, world, first, second)
}

// assertDropsTheSecond drops the call's own question and checks the other call's stays.
func (m peerSetup) assertDropsTheSecond(t *testing.T, world peerWorld, first, second lineage.Record) {
	t.Helper()
	if removed, err := world.dropQueued(context.Background(), second); err != nil || !removed {
		t.Fatalf("the call's own queued question: removed=%v err=%v", removed, err)
	}
	left := m.requestsOfB(t)
	if len(left) != 1 || left[0].RequestID != first.RequestID {
		t.Fatalf("the other call's question was not kept: %+v", left)
	}
}

// coordinatorTakesOne is the crew's coordinator pulling the first queued question and not answering it.
func (m peerSetup) coordinatorTakesOne(t *testing.T, scope crewscope.Scope) {
	t.Helper()
	cons, err := m.js.CreateConsumer(context.Background(), scope.RequestStream(), jetstream.ConsumerConfig{
		Durable: requestConsumer(scope), AckPolicy: jetstream.AckExplicitPolicy, FilterSubject: scope.RequestSubject()})
	if err != nil {
		t.Fatal(err)
	}
	batch, err := cons.Fetch(1)
	if err != nil {
		t.Fatal(err)
	}
	for range batch.Messages() {
		// taking the message off the request queue is all the stand-in coordinator does with it
	}
}

// newPeerSetupOpen is a peer setup whose door verifies no one.
func newPeerSetupOpen(t *testing.T, policy peerpolicy.Policy, crews CrewDirectory) peerSetup {
	t.Helper()
	m := newPeerSetupWith(t, policy, crews)
	m.open = true
	return m.startDoor(t)
}
