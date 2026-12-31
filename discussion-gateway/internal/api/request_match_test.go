package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

const (
	pilotPath = "/api/v1/discussions/pilot"
	oldAnswer = "the previous answer"
	ownAnswer = "this turn's answer"
)

// askTurn queues a follow-up of the test conversation through the gateway.
func askTurn(t *testing.T, srv *httptest.Server) bus.PostDiscussionResponse {
	t.Helper()
	body := `{"message":"hi","conversationId":"` + testConv + `"}`
	resp, err := http.Post(srv.URL+pilotPath, mimeJSON, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out bus.PostDiscussionResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("ask: status %d, %v", resp.StatusCode, err)
	}
	return out
}

// startFor is the thread_start of thread answering the request requestID, none when empty.
func startFor(thread, requestID string) map[string]interface{} {
	msg := startOf(thread)
	if requestID != "" {
		msg["metadata"] = map[string]string{metaConversationID: testConv, metaRequestID: requestID}
	}
	return msg
}

// publishTurn publishes a whole thread: its start, answer and close.
func publishTurn(t *testing.T, js jetstream.JetStream, thread, requestID, answer string) {
	t.Helper()
	publishDiscuss(t, js, startFor(thread, requestID))
	publishDiscuss(t, js, msgOf(thread, thread+"-s", msgSynthesis, answer))
	publishDiscuss(t, js, msgOf(thread, thread+"-c", msgThreadClose, ""))
}

// streamPaths are the ways a client names its turn.
func streamPaths(ask bus.PostDiscussionResponse) map[string]string {
	base := pilotPath + "/" + testConv + "/stream"
	since := "since=" + url.QueryEscape(ask.RequestedAt)
	return map[string]string{
		"requestId and since": base + "?requestId=" + ask.RequestID + "&" + since,
		"requestId":           base + "?requestId=" + ask.RequestID,
		"since":               base + "?" + since,
	}
}

func requireOwnAnswer(t *testing.T, srv *httptest.Server, path, answer string, others ...string) {
	t.Helper()
	got := strings.Join(readStream(t, srv, path, nil), "\n")
	if !strings.Contains(got, answer) {
		t.Errorf("%s: stream lacks %q:\n%s", path, answer, got)
	}
	for _, other := range others {
		if strings.Contains(got, other) {
			t.Errorf("%s: stream holds another turn's %q:\n%s", path, other, got)
		}
	}
}

func TestAskReturnsTheRequestIDItQueued(t *testing.T) {
	nc, js := jetStreamServer(t)
	ask := askTurn(t, gatewayServer(t, nc))
	queue, err := readRequestQueue(context.Background(), js, crewscope.Scope{Namespace: "ns", Crew: "pilot"})
	if err != nil || len(queue) != 1 {
		t.Fatalf("queue = %+v, %v", queue, err)
	}
	if ask.RequestID == "" || queue[0].req.RequestID != ask.RequestID {
		t.Fatalf("response requestId %q, queued %q", ask.RequestID, queue[0].req.RequestID)
	}
}

// The live defect: a follow-up queued right after the previous turn's thread started got
// that turn's answer, its start being within the clock allowance.
func TestStreamOfAQuickFollowUpFollowsOnlyItsOwnThread(t *testing.T) {
	nc, js := jetStreamServer(t)
	srv := gatewayServer(t, nc)
	first := askTurn(t, srv)
	publishTurn(t, js, "prev", first.RequestID, oldAnswer)
	second := askTurn(t, srv)
	publishTurn(t, js, "own", second.RequestID, ownAnswer)

	paths := streamPaths(second)
	paths["neither"] = pilotPath + "/" + testConv + "/stream"
	for _, path := range paths {
		requireOwnAnswer(t, srv, path, ownAnswer, oldAnswer)
	}
}

func TestStreamsOfTwoRequestsQueuedTogetherFollowTheirOwnThreads(t *testing.T) {
	nc, js := jetStreamServer(t)
	srv := gatewayServer(t, nc)
	first, second := askTurn(t, srv), askTurn(t, srv)
	publishTurn(t, js, "one", first.RequestID, oldAnswer)
	publishTurn(t, js, "two", second.RequestID, ownAnswer)

	for _, path := range streamPaths(first) {
		requireOwnAnswer(t, srv, path, oldAnswer, ownAnswer)
	}
	for _, path := range streamPaths(second) {
		requireOwnAnswer(t, srv, path, ownAnswer, oldAnswer)
	}
}

func TestStreamWaitsForItsThreadToStart(t *testing.T) {
	nc, js := jetStreamServer(t)
	srv := gatewayServer(t, nc)
	first := askTurn(t, srv)
	publishTurn(t, js, "prev", first.RequestID, oldAnswer)
	second := askTurn(t, srv)

	published := make(chan struct{})
	timer := time.AfterFunc(300*time.Millisecond, func() {
		defer close(published)
		publishTurn(t, js, "own", second.RequestID, ownAnswer)
	})
	defer timer.Stop()
	requireOwnAnswer(t, srv, streamPaths(second)["requestId and since"], ownAnswer, oldAnswer, `"threadId":"prev"`)
	<-published
}

// During an upgrade an older runtime records no request ID: the thread that started after
// the request was queued is followed, and an earlier one is not.
func TestStreamMatchesAThreadWithoutARequestIDByItsStartTime(t *testing.T) {
	nc, js := jetStreamServer(t)
	srv := gatewayServer(t, nc)
	publishTurn(t, js, "prev", "", oldAnswer)
	time.Sleep(clockSkew + 100*time.Millisecond)
	ask := askTurn(t, srv)
	publishTurn(t, js, "own", "", ownAnswer)

	for _, path := range streamPaths(ask) {
		if strings.Contains(path, "since=") {
			requireOwnAnswer(t, srv, path, ownAnswer, oldAnswer)
		}
	}
}

func TestThreadFinderKeepsAThreadMatchedByIDOverOneWithout(t *testing.T) {
	tf := &threadFinder{conversationID: testConv, requestID: "r2"}
	drop := func(SSEEvent) {}
	other := threadStart("other", time.Now(), 1)
	other.data.Metadata[metaRequestID] = "r1"
	tf.process(other, drop)
	if tf.threadID != "" {
		t.Fatalf("a thread of another request was taken: %q", tf.threadID)
	}
	own := threadStart("own", time.Now(), 2)
	own.data.Metadata[metaRequestID] = "r2"
	tf.process(own, drop)
	tf.process(threadStart("scheduled", time.Now(), 3), drop)
	if tf.threadID != "own" {
		t.Fatalf("threadID = %q, want own", tf.threadID)
	}
}

func TestReadFromBoundsWhereAStreamStarts(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-time.Minute)
	for name, c := range map[string]struct {
		req  streamRequest
		want time.Time
	}{
		"unknown":       {streamRequest{}, now.Add(-startTimeOffset)},
		"queued":        {streamRequest{notBefore: recent}, recent},
		"too old":       {streamRequest{notBefore: now.Add(-48 * time.Hour)}, now.Add(-maxLookBack)},
		"untimed by ID": {streamRequest{notBefore: recent, untimed: true}, now.Add(-maxLookBack)},
	} {
		if got := readFrom(c.req, now); !got.Equal(c.want) {
			t.Errorf("%s: readFrom = %v, want %v", name, got, c.want)
		}
	}
}

func TestRequestLogFindsRequestsAndForgetsThem(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	l := newRequestLog(70 * time.Minute)
	l.now = func() time.Time { return now }
	queue := func(id string) { l.identify(testConv, id, l.record(testConv)) }
	named := func(id string) bool {
		_, ok := l.find(testConv, func(q loggedRequest) bool { return q.id == id })
		return ok
	}
	queue("old")
	now = now.Add(45 * time.Minute)
	queue("mid")
	now = now.Add(30 * time.Minute)
	queue("new")
	if named("old") || !named("mid") || !named("new") {
		t.Fatalf("want old pruned and the others kept: %+v", l.conversations[testConv])
	}
	if q, ok := l.find(testConv, func(loggedRequest) bool { return true }); !ok || q.id != "new" {
		t.Fatalf("latest = %+v, %v", q, ok)
	}
	l.forget(testConv)
	if named("new") {
		t.Fatal("a forgotten conversation keeps no requests")
	}
}

func TestBegunMatchesTheThreadByRequestID(t *testing.T) {
	queued := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	q := pendingQuestion{req: bus.DiscussionRequest{RequestID: "r2", Timestamp: queued.Format(time.RFC3339)}}
	thread := func(id string, at time.Time) []conversationThread {
		return []conversationThread{{requestID: id, startedAt: at}}
	}
	for name, c := range map[string]struct {
		threads []conversationThread
		want    bool
	}{
		"its own thread":                {thread("r2", queued), true},
		"another request's, later":      {thread("r1", queued.Add(time.Second)), false},
		"older runtime, started after":  {thread("", queued.Add(time.Second)), true},
		"older runtime, started before": {thread("", queued.Add(-time.Second)), false},
	} {
		if got := begun(q, c.threads, nil); got != c.want {
			t.Errorf("%s: begun = %v, want %v", name, got, c.want)
		}
	}
}

// A resumed stream of a known request keeps its thread when a thread without an ID starts.
func TestResumedStreamIsNotTakenOverByAThreadWithoutARequestID(t *testing.T) {
	tf := newThreadFinder(streamRequest{conversationID: testConv, requestID: "r1", resume: &resumePoint{threadID: "own", afterSeq: 1}})
	tf.process(threadStart("scheduled", time.Now(), 2), func(SSEEvent) {})
	if tf.threadID != "own" {
		t.Fatalf("threadID = %q, want own", tf.threadID)
	}
}

// A replica that did not queue the question matches by the request ID the client sends.
func TestStreamOnAReplicaThatDidNotQueueTheQuestionFollowsItsThread(t *testing.T) {
	nc, js := jetStreamServer(t)
	queued, other := gatewayServer(t, nc), gatewayServer(t, nc)
	first := askTurn(t, queued)
	publishTurn(t, js, "prev", first.RequestID, oldAnswer)
	second := askTurn(t, queued)
	publishTurn(t, js, "own", second.RequestID, ownAnswer)

	for name, path := range streamPaths(second) {
		if name != "since" {
			requireOwnAnswer(t, other, path, ownAnswer, oldAnswer)
		}
	}
}

// The resume point's thread ID comes from the client: one of another conversation, or one that
// would widen the subject read, is not followed.
func TestAResumeCannotReadAThreadOfAnotherConversation(t *testing.T) {
	nc, js := jetStreamServer(t)
	srv := gatewayServer(t, nc)
	ask := askTurn(t, srv)
	foreign := startOf("theirs")
	foreign["metadata"] = map[string]string{metaConversationID: "conv-of-another"}
	seq := publishDiscuss(t, js, foreign)
	publishDiscuss(t, js, msgOf("theirs", "theirs-s", msgSynthesis, oldAnswer))
	publishDiscuss(t, js, msgOf("theirs", "theirs-c", msgThreadClose, ""))
	publishTurn(t, js, "own", ask.RequestID, ownAnswer)

	for _, thread := range []string{"theirs", ">", "*", "never-started"} {
		path := streamPaths(ask)["requestId and since"] + "&lastEventId=" + url.QueryEscape(eventID(thread, seq))
		requireOwnAnswer(t, srv, path, ownAnswer, oldAnswer, "theirs")
	}
}
