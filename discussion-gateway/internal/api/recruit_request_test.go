package api

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/nats-io/nats.go/jetstream"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/watch"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

const recruitAskPath = "/api/v1/recruitments/request"

// phasedRecruitments answers Get as the operator's record would: not found until it is recorded, then each phase in order.
type phasedRecruitments struct {
	fakeRecruitments
	phases []string
	asked  []string
	mu2    sync.Mutex
	wakes  chan struct{}
	// message is the operator's sentence beside the reason.
	message string
}

// Changes says the Recruitment changed once when it begins and once more after each read, as a watch of the
// record does while its state moves.
func (p *phasedRecruitments) Changes(_ context.Context, _ string) (<-chan struct{}, error) {
	p.wakes = make(chan struct{}, 64)
	p.wakes <- struct{}{}
	return p.wakes, nil
}

func (p *phasedRecruitments) Get(_ context.Context, name string) (Recruitment, error) {
	p.mu2.Lock()
	defer p.mu2.Unlock()
	p.asked = append(p.asked, name)
	if p.wakes != nil {
		p.wakes <- struct{}{}
	}
	if len(p.asked) == 1 {
		return Recruitment{}, ErrRecruitmentNotFound
	}
	i := min(len(p.asked)-2, len(p.phases)-1)
	return Recruitment{Name: name, Phase: p.phases[i], Reason: "because", Message: p.message, SubCrew: "scribe-1", Agents: []string{"seat-1"}}, nil
}

func recruitSetup(t *testing.T, phases ...string) (peerSetup, *phasedRecruitments) {
	t.Helper()
	store := &phasedRecruitments{phases: phases}
	m := newPeerSetupRecruiting(t, policyAB(), fakeCrews{standardCrews()}, store)
	if _, err := m.js.CreateStream(context.Background(), jetstream.StreamConfig{
		Name: bus.RecruitStream(crewA), Subjects: []string{"kubemoot.recruit.ns." + crewA + ".>"}}); err != nil {
		t.Fatal(err)
	}
	return m, store
}

func recruitBody(thread string) string {
	return `{"scope":"agent","templates":["reviewer"],"purpose":"read the contract","threadId":"` + thread +
		`","conversationId":"` + peerConv + `"}`
}

func (m peerSetup) askForHelp(t *testing.T, token, body string) (int, bus.RecruitAskResponse) {
	t.Helper()
	resp := do(t, http.MethodPost, m.srv.URL+recruitAskPath, token, body)
	var got bus.RecruitAskResponse
	_ = json.NewDecoder(resp.Body).Decode(&got)
	_ = resp.Body.Close()
	return resp.StatusCode, got
}

func (m peerSetup) publishedRequest(t *testing.T) bus.RecruitRequest {
	t.Helper()
	stream, err := m.js.Stream(context.Background(), bus.RecruitStream(crewA))
	if err != nil {
		t.Fatal(err)
	}
	msg, err := stream.GetLastMsgForSubject(context.Background(), "kubemoot.recruit.ns."+crewA+".q")
	if err != nil {
		t.Fatal(err)
	}
	var req bus.RecruitRequest
	if err := json.Unmarshal(msg.Data, &req); err != nil {
		t.Fatal(err)
	}
	return req
}

// The door publishes the request for the verified crew and the conversation's person, and returns once the
// Recruitment's record exists, with a final phase in full.
func TestRequestHelpPublishesForTheVerifiedCrewAndReturnsAFinalPhaseInFull(t *testing.T) {
	m, store := recruitSetup(t, "Ready")
	m.openCallerThread(t)
	code, got := m.askForHelp(t, tokenCrewA, recruitBody(callerTid))
	if code != http.StatusOK || got.Outcome != "Ready" || got.Crew != "scribe-1" || len(got.Agents) != 1 {
		t.Fatalf("answer %d %+v", code, got)
	}
	req := m.publishedRequest(t)
	if req.RequestID != got.RequestID || req.ThreadID != callerTid || req.ConversationID != peerConv {
		t.Errorf("request %+v", req)
	}
	wantRequesterDigest(t, req)
	wantReadsUntilRecorded(t, store, req)
}

func wantRequesterDigest(t *testing.T, req bus.RecruitRequest) {
	t.Helper()
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(req.RequesterHash) || req.RequesterHash == digestOf("") {
		t.Errorf("the request carries no digest of the conversation's person: %q", req.RequesterHash)
	}
}

func wantReadsUntilRecorded(t *testing.T, store *phasedRecruitments, req bus.RecruitRequest) {
	t.Helper()
	if want := bus.RecruitmentName(crewA, req.RequestID); store.asked[len(store.asked)-1] != want {
		t.Errorf("read %v, want the Recruitment %s", store.asked, want)
	}
	if len(store.asked) < 2 {
		t.Errorf("the call returned before the record existed: read %d times", len(store.asked))
	}
}

func TestRequestHelpReturnsARefusalWithItsReason(t *testing.T) {
	m, _ := recruitSetup(t, "Refused")
	m.openCallerThread(t)
	if _, got := m.askForHelp(t, tokenCrewA, recruitBody(callerTid)); got.Outcome != "Refused" || got.Reason != "because" {
		t.Errorf("answer %+v", got)
	}
}

func TestRequestHelpIsRefusedOutsideAnOpenThreadOfTheCallersCrew(t *testing.T) {
	m, _ := recruitSetup(t, "Ready")
	m.openCallerThread(t)
	if code, got := m.askForHelp(t, tokenCrewA, recruitBody("no-such-thread")); code != http.StatusForbidden || got.Reason != reasonNoThread {
		t.Errorf("an unknown thread: %d %+v", code, got)
	}
	if code, _ := m.askForHelp(t, tokenStranger, recruitBody(callerTid)); code != http.StatusForbidden {
		t.Errorf("a caller that is no crew's agent: %d", code)
	}
	if code, _ := m.askForHelp(t, "", recruitBody(callerTid)); code == http.StatusOK {
		t.Error("an anonymous caller was answered")
	}
}

func TestRequestHelpRefusesABodyThatCannotBeARequest(t *testing.T) {
	m, _ := recruitSetup(t, "Ready")
	m.openCallerThread(t)
	for name, body := range map[string]string{
		"no purpose":      `{"scope":"agent","templates":["a"],"purpose":" ","threadId":"` + callerTid + `","conversationId":"` + peerConv + `"}`,
		"unknown scope":   `{"scope":"all","purpose":"p","threadId":"` + callerTid + `","conversationId":"` + peerConv + `"}`,
		"seat no seats":   `{"scope":"agent","purpose":"p","threadId":"` + callerTid + `","conversationId":"` + peerConv + `"}`,
		"crew no def":     `{"scope":"crew","purpose":"p","threadId":"` + callerTid + `","conversationId":"` + peerConv + `"}`,
		"no conversation": `{"scope":"crew","definition":"d","purpose":"p","threadId":"` + callerTid + `"}`,
		"bad memory":      `{"scope":"crew","definition":"d","memory":"all","purpose":"p","threadId":"` + callerTid + `","conversationId":"` + peerConv + `"}`,
		"not json":        `nope`,
	} {
		if code, _ := m.askForHelp(t, tokenCrewA, body); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
}

// A watch the API server ends is opened again, and the new one wakes the reader once.
func TestWatchWakeupsOpensAnEndedWatchAgain(t *testing.T) {
	first, second := watch.NewFake(), watch.NewFake()
	watches := []watch.Interface{first, second}
	var opened int
	open := func(context.Context) (watch.Interface, error) {
		w := watches[opened]
		opened++
		return w, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes, err := watchWakeups(ctx, open)
	if err != nil {
		t.Fatal(err)
	}
	<-changes // the first watch begins
	first.Stop()
	<-changes // the second watch begins, so a change in the gap is read
	if opened != 2 {
		t.Fatalf("opened %d watches, want 2", opened)
	}
	second.Modify(&unstructured.Unstructured{})
	<-changes // an event of the second watch
}

// A store that cannot say when a Recruitment changes is read once.
func TestRequestHelpReadsOnceWhenTheStoreCannotWatch(t *testing.T) {
	store := &fakeRecruitments{}
	h := &Handler{recruitments: store}
	got := h.awaitRecord(context.Background(), "r", "req-1")
	if got.Outcome != outcomePending {
		t.Errorf("answer %+v", got)
	}
}

// A refusal reaches the caller with the operator's sentence, which names what the catalog offers.
func TestRequestHelpReturnsTheSentenceThatNamesWhatIsOnOffer(t *testing.T) {
	m, store := recruitSetup(t, "Refused")
	store.message = "template ghost does not exist in namespace ns. Templates on offer: reviewer (reads contracts)."
	m.openCallerThread(t)
	_, got := m.askForHelp(t, tokenCrewA, recruitBody(callerTid))
	if got.Outcome != "Refused" || !strings.Contains(got.Reason, "Templates on offer: reviewer (reads contracts)") {
		t.Errorf("answer %+v", got)
	}
}

// A request that waits on a person or on pods is not held open: the answer is pending with its phase and its id.
func TestRequestHelpReturnsPendingWithThePhaseAndTheIdAtOnce(t *testing.T) {
	for _, phase := range []string{"NeedsApproval", "Forming", "Seating", "Pending"} {
		m, _ := recruitSetup(t, phase)
		m.openCallerThread(t)
		code, got := m.askForHelp(t, tokenCrewA, recruitBody(callerTid))
		if code != http.StatusOK || got.Outcome != outcomePending || got.Phase != phase || got.RequestID == "" {
			t.Errorf("%s: answer %d %+v", phase, code, got)
		}
	}
}

const readID = "req-0000000a"

func readBody(id string) string { return `{"requestId":"` + id + `"}` }

func readSetup(t *testing.T, recs ...*Recruitment) peerSetup {
	t.Helper()
	store := &fakeRecruitments{records: map[string]*Recruitment{}}
	for _, r := range recs {
		store.records[r.Name] = r
	}
	return newPeerSetupRecruiting(t, policyAB(), fakeCrews{standardCrews()}, store)
}

func recruitmentOfCrew(crew, id, phase string) *Recruitment {
	return &Recruitment{Name: bus.RecruitmentName(crew, id), Crew: crew, Phase: phase, Reason: "because",
		SubCrew: "scribe-1", Agents: []string{"seat-1"}}
}

// A read by requestId returns the state of the crew's own request, for each final phase, with no waiting.
func TestRequestHelpReadsARequestByItsIdForEachFinalPhase(t *testing.T) {
	for phase := range finalRecruitPhases {
		m := readSetup(t, recruitmentOfCrew(crewA, readID, phase))
		code, got := m.askForHelp(t, tokenCrewA, readBody(readID))
		if code != http.StatusOK || got.Outcome != phase || got.RequestID != readID || got.Phase != "" {
			t.Errorf("%s: answer %d %+v", phase, code, got)
		}
	}
}

func TestRequestHelpReadsAPendingRequestWithItsPhase(t *testing.T) {
	m := readSetup(t, recruitmentOfCrew(crewA, readID, "NeedsApproval"))
	code, got := m.askForHelp(t, tokenCrewA, readBody(readID))
	if code != http.StatusOK || got.Outcome != outcomePending || got.Phase != "NeedsApproval" {
		t.Errorf("answer %d %+v", code, got)
	}
}

// A crew reads only its own requests: the id of another crew's request, and one that names nothing, are not found.
func TestRequestHelpRefusesAnotherCrewsRequestIdAndAnUnknownOne(t *testing.T) {
	other := recruitmentOfCrew(crewB, readID, "Ready")
	mismatched := recruitmentOfCrew(crewA, "req-0000000b", "Ready")
	mismatched.Crew = crewB
	m := readSetup(t, other, mismatched)
	for name, id := range map[string]string{"another crew's": readID, "a record of another crew": "req-0000000b", "unknown": "req-0000000c"} {
		code, got := m.askForHelp(t, tokenCrewA, readBody(id))
		if code != http.StatusNotFound || got.Outcome != outcomeNotFound || got.Crew != "" {
			t.Errorf("%s: answer %d %+v", name, code, got)
		}
	}
	if code, _ := m.askForHelp(t, tokenCrewA, readBody("not-an-id")); code != http.StatusBadRequest {
		t.Errorf("a malformed id: %d, want 400", code)
	}
	if code, _ := m.askForHelp(t, tokenStranger, readBody(readID)); code != http.StatusForbidden {
		t.Errorf("a caller that is no crew's agent: %d, want 403", code)
	}
}
