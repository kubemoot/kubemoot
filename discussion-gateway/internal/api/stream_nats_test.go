package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
	natsclient "github.com/kubemoot/kubemoot/discussion-gateway/internal/nats"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go/jetstream"
)

// jetStreamServer runs an in-process NATS server with the discussion and request
// streams, and returns a gateway client connected to it.
func jetStreamServer(t *testing.T) (*natsclient.Client, jetstream.JetStream) {
	t.Helper()
	srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	srv.Start()
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("NATS server did not start")
	}
	t.Cleanup(srv.Shutdown)

	nc := natsclient.NewClient(srv.ClientURL())
	if err := nc.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	createStreams(t, js)
	return nc, js
}

// createStreams creates the discussion and request streams.
func createStreams(t *testing.T, js jetstream.JetStream) {
	t.Helper()
	for name, subject := range map[string]string{
		streamName:    "kubemoot.discuss.ns.pilot.>",
		requestStream: "kubemoot.request.ns.pilot.>",
		crewscope.Scope{Crew: "other"}.DiscussStream(): "kubemoot.discuss.ns.other.>",
		crewscope.Scope{Crew: crewA}.DiscussStream():   "kubemoot.discuss.ns." + crewA + ".>",
		crewscope.Scope{Crew: crewB}.DiscussStream():   "kubemoot.discuss.ns." + crewB + ".>",
		crewscope.Scope{Crew: crewA}.RequestStream():   "kubemoot.request.ns." + crewA + ".>",
		crewscope.Scope{Crew: crewB}.RequestStream():   "kubemoot.request.ns." + crewB + ".>",
	} {
		if _, err := js.CreateStream(context.Background(), jetstream.StreamConfig{Name: name, Subjects: []string{subject}}); err != nil {
			t.Fatal(err)
		}
	}
}

// publishDiscuss publishes one discussion message of crew "pilot" in namespace "ns"
// and returns its stream sequence.
func publishDiscuss(t *testing.T, js jetstream.JetStream, msg map[string]interface{}) uint64 {
	t.Helper()
	data, _ := json.Marshal(msg)
	ack, err := js.Publish(context.Background(), "kubemoot.discuss.ns.pilot.broadcast."+msg[keyThreadID].(string), data)
	if err != nil {
		t.Fatal(err)
	}
	return ack.Sequence
}

// startOf is the thread_start of thread for the test conversation.
func startOf(thread string) map[string]interface{} {
	return map[string]interface{}{
		keyMessageID: "start-" + thread, keyMessageType: msgThreadStart, keyThreadID: thread,
		"metadata": map[string]string{metaConversationID: testConv},
	}
}

func msgOf(thread, id, messageType, content string) map[string]interface{} {
	return map[string]interface{}{keyMessageID: id, "messageType": messageType, keyThreadID: thread, "agentName": testAgent, "content": content}
}

// readStream reads a stream to its end and returns its non-empty field lines.
func readStream(t *testing.T, srv *httptest.Server, path string, header http.Header) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("stream did not end on thread_close: %v", err)
	}
	var lines []string
	for _, l := range strings.Split(string(body), "\n") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

func gatewayServer(t *testing.T, nc *natsclient.Client, opts ...func(*Handler)) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	h := NewHandler(nc, "ns")
	for _, opt := range opts {
		opt(h)
	}
	h.RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// The 2026-09-30 rollout: the first coordinator started thread A and was replaced; its
// successor answered the same request under thread B. The stream follows B to done.
func TestStreamFollowsTheThreadACoordinatorRestartStarted(t *testing.T) {
	nc, js := jetStreamServer(t)
	since := time.Now().UTC().Format(time.RFC3339Nano)
	publishDiscuss(t, js, startOf("A"))
	publishDiscuss(t, js, msgOf("A", "a1", phaseTriaging, ""))
	b := publishDiscuss(t, js, startOf("B"))
	publishDiscuss(t, js, msgOf("B", "b1", msgSynthesis, "the namespaces are ..."))
	closeSeq := publishDiscuss(t, js, msgOf("B", "b2", "thread_close", ""))

	lines := readStream(t, gatewayServer(t, nc), "/api/v1/discussions/pilot/conv-1/stream?since="+url.QueryEscape(since), nil)
	got := withoutTimestamps(strings.Join(lines, "\n"))
	for _, want := range []string{
		`data: {"type":"thread_found","threadId":"A"}`,
		`id: B:` + itoa(b) + "\n" + `data: {"type":"thread_found","threadId":"B"}`,
		`data: {"type":"synthesis","content":"the namespaces are ..."}`,
		`id: B:` + itoa(closeSeq) + "\n" + `data: {"type":"done"}`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stream lacks %q:\n%s", want, got)
		}
	}
}

// A client that lost its connection sends the last id it saw and receives only what
// came after, including the answer, without the events it already has.
func TestStreamResumesAfterTheLastEventID(t *testing.T) {
	nc, js := jetStreamServer(t)
	publishDiscuss(t, js, startOf("A"))
	publishDiscuss(t, js, msgOf("A", "a1", signalConcern, "seen before the drop"))
	seen := publishDiscuss(t, js, msgOf("A", "a2", signalAgree, "also seen"))
	publishDiscuss(t, js, msgOf("A", "a3", msgSynthesis, "answer"))
	publishDiscuss(t, js, msgOf("A", "a4", "thread_close", ""))
	srv := gatewayServer(t, nc)

	for name, path := range map[string]string{
		"header": "/api/v1/discussions/pilot/conv-1/stream",
		"query":  "/api/v1/discussions/pilot/conv-1/stream?lastEventId=" + url.QueryEscape(eventID("A", seen)),
	} {
		header := http.Header{}
		if name == "header" {
			header.Set("Last-Event-ID", eventID("A", seen))
		}
		got := strings.Join(readStream(t, srv, path, header), "\n")
		if strings.Contains(got, "seen before the drop") || strings.Contains(got, "also seen") || strings.Contains(got, eventThreadFound) {
			t.Errorf("%s: resumed stream repeated events:\n%s", name, got)
		}
		if !strings.Contains(got, `"content":"answer"`) || !strings.Contains(got, `"type":"done"`) {
			t.Errorf("%s: resumed stream lacks the answer:\n%s", name, got)
		}
	}
}

// A dual-published message is stored twice under one messageId. A client whose last
// event was the first copy must not receive the second after it resumes.
func TestStreamResumeSkipsTheTwinOfTheLastDeliveredMessage(t *testing.T) {
	nc, js := jetStreamServer(t)
	publishDiscuss(t, js, startOf("A"))
	first := publishDiscuss(t, js, msgOf("A", "dual", signalConcern, "said once"))
	publishDiscuss(t, js, msgOf("A", "dual", signalConcern, "said once"))
	publishDiscuss(t, js, msgOf("A", "a9", "thread_close", ""))
	header := http.Header{}
	header.Set("Last-Event-ID", eventID("A", first))
	got := strings.Join(readStream(t, gatewayServer(t, nc), "/api/v1/discussions/pilot/conv-1/stream", header), "\n")
	if strings.Contains(got, "said once") {
		t.Fatalf("the twin of the last delivered message was sent again:\n%s", got)
	}
	if !strings.Contains(got, `"type":"done"`) {
		t.Fatalf("want done:\n%s", got)
	}
}

// At shutdown open streams end at once, so their clients reconnect elsewhere, while a
// question posted meanwhile is still queued.
func TestEndStreamsOnEndsStreamsButNotQuestions(t *testing.T) {
	nc, js := jetStreamServer(t)
	publishDiscuss(t, js, startOf("A"))
	shutdown, stop := context.WithCancel(context.Background())
	mux := http.NewServeMux()
	NewHandler(nc, "ns").EndStreamsOn(shutdown).RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	time.AfterFunc(200*time.Millisecond, stop)
	got := strings.Join(readStream(t, srv, "/api/v1/discussions/pilot/conv-1/stream", nil), "\n")
	if !strings.Contains(got, eventThreadFound) || strings.Contains(got, `"type":"done"`) {
		t.Fatalf("want the stream to end open after thread_found:\n%s", got)
	}
	resp, err := http.Post(srv.URL+"/api/v1/discussions/pilot", mimeJSON, strings.NewReader(`{"message":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a question during shutdown: status %d, want 200", resp.StatusCode)
	}
}

func TestStreamRejectsAMalformedResumePointOrSince(t *testing.T) {
	nc, _ := jetStreamServer(t)
	srv := gatewayServer(t, nc)
	for _, path := range []string{
		"/api/v1/discussions/pilot/conv-1/stream?lastEventId=garbage",
		"/api/v1/discussions/pilot/conv-1/stream?since=yesterday",
	} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", path, resp.StatusCode)
		}
	}
}

// The POST returns when it queued the request, for the client to send back as since.
func TestPostDiscussionReturnsRequestedAt(t *testing.T) {
	nc, _ := jetStreamServer(t)
	srv := gatewayServer(t, nc)
	before := time.Now()
	resp, err := http.Post(srv.URL+"/api/v1/discussions/pilot", mimeJSON, strings.NewReader(`{"message":"hi","conversationId":"conv-9"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var body bus.PostDiscussionResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339Nano, body.RequestedAt)
	if err != nil || body.ConversationID != "conv-9" || at.Before(before.Add(-time.Second)) {
		t.Fatalf("got %+v (%v)", body, err)
	}
}

// queuedRequest posts a question with the given body and returns the request the gateway queued.
func queuedRequest(t *testing.T, body string) bus.DiscussionRequest {
	t.Helper()
	nc, js := jetStreamServer(t)
	srv := gatewayServer(t, nc)
	resp, err := http.Post(srv.URL+"/api/v1/discussions/pilot", mimeJSON, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status %d for %s", resp.StatusCode, body)
	}
	stream, err := js.Stream(context.Background(), requestStream)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := stream.GetMsg(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	var queued bus.DiscussionRequest
	if err := json.Unmarshal(raw.Data, &queued); err != nil {
		t.Fatal(err)
	}
	return queued
}

// The person's time zone and local time travel from the POST to the queued request.
func TestPostDiscussionQueuesTheRequestersZoneAndLocalTime(t *testing.T) {
	got := queuedRequest(t, `{"message":"hi","timeZone":"America/Los_Angeles","localDateTime":"2026-10-24T09:15:00"}`)
	if got.TimeZone != "America/Los_Angeles" || got.LocalDateTime != "2026-10-24T09:15:00" {
		t.Fatalf("got zone %q, local %q", got.TimeZone, got.LocalDateTime)
	}
}

// A client that sends neither behaves as before: the queued request carries neither.
func TestPostDiscussionWithoutAZoneQueuesNone(t *testing.T) {
	got := queuedRequest(t, `{"message":"hi"}`)
	if got.TimeZone != "" || got.LocalDateTime != "" {
		t.Fatalf("got zone %q, local %q, want none", got.TimeZone, got.LocalDateTime)
	}
}

// A zone that is not in the IANA database is dropped, not stored: the question is queued without it.
func TestPostDiscussionDropsAZoneThatIsNotInTheDatabase(t *testing.T) {
	cases := map[string]string{
		"zone with spaces": `{"message":"hi","timeZone":"Mars Base"}`,
		"unknown zone":     `{"message":"hi","timeZone":"Mars/Base"}`,
		"local":            `{"message":"hi","timeZone":"Local"}`,
		"blank zone":       `{"message":"hi","timeZone":"  "}`,
		"over-long zone":   `{"message":"hi","timeZone":"America/` + strings.Repeat("x", 80) + `"}`,
	}
	for name, body := range cases {
		if got := queuedRequest(t, body); got.TimeZone != "" {
			t.Errorf("%s: queued zone %q, want none", name, got.TimeZone)
		}
	}
}

// A local time that is not well formed is refused, not queued.
func TestPostDiscussionRefusesBadLocalTime(t *testing.T) {
	cases := map[string]string{
		"not a date":          `{"message":"hi","localDateTime":"soon"}`,
		"five-digit year":     `{"message":"hi","localDateTime":"12345-01-01T00:00:00"}`,
		"impossible date":     `{"message":"hi","localDateTime":"2026-13-45T00:00:00"}`,
		"over-long date-time": `{"message":"hi","localDateTime":"2026-10-24T09:00:00.` + strings.Repeat("1", 40) + `"}`,
	}
	nc, _ := jetStreamServer(t)
	srv := gatewayServer(t, nc)
	for name, body := range cases {
		resp, err := http.Post(srv.URL+"/api/v1/discussions/pilot", mimeJSON, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, resp.StatusCode)
		}
	}
}

// A well-formed zone without a local time, and a local time without seconds, are both accepted.
func TestPostDiscussionAcceptsPartialRequester(t *testing.T) {
	got := queuedRequest(t, `{"message":"hi","timeZone":"Etc/GMT+5","localDateTime":"2026-10-24T09:15"}`)
	if got.TimeZone != "Etc/GMT+5" || got.LocalDateTime != "2026-10-24T09:15" {
		t.Fatalf("got zone %q, local %q", got.TimeZone, got.LocalDateTime)
	}
}

func TestReadyFollowsTheNATSConnection(t *testing.T) {
	nc, _ := jetStreamServer(t)
	if code := readyStatus(t, nc); code != http.StatusOK {
		t.Fatalf("connected: status %d, want 200", code)
	}
	down := natsclient.NewClient("nats://127.0.0.1:1")
	if err := down.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(down.Close)
	if code := readyStatus(t, down); code != http.StatusServiceUnavailable {
		t.Fatalf("not connected: status %d, want 503", code)
	}
	if code := readyStatus(t, natsclient.NewClient("")); code != http.StatusServiceUnavailable {
		t.Fatalf("not configured: status %d, want 503", code)
	}
}

// A request the gateway cannot queue ends its stream with an explanation, not silence.
func TestCoordinatorErrorEndsTheStreamWithAnAnswer(t *testing.T) {
	nc, _ := jetStreamServer(t)
	h := NewHandler(nc, "ns")
	scope, _ := crewscope.New("ns", "pilot")
	h.publishCoordinatorError(scope, "conv-e", "the queue is full")
	got := strings.Join(readStream(t, gatewayServer(t, nc), "/api/v1/discussions/pilot/conv-e/stream", nil), "\n")
	if !strings.Contains(got, "the queue is full") || !strings.Contains(got, `"type":"done"`) {
		t.Fatalf("want the error as the answer, then done:\n%s", got)
	}
}

// Without a NATS connection a question is refused at once rather than lost.
func TestPostDiscussionWithNATSDownIsRefused(t *testing.T) {
	down := natsclient.NewClient("nats://127.0.0.1:1")
	if err := down.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(down.Close)
	srv := gatewayServer(t, down)
	resp, err := http.Post(srv.URL+"/api/v1/discussions/pilot", mimeJSON, strings.NewReader(`{"message":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", resp.StatusCode)
	}
	stream, err := http.Get(srv.URL + "/api/v1/discussions/pilot/conv-1/stream")
	if err != nil {
		t.Fatal(err)
	}
	_ = stream.Body.Close()
	if stream.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("stream status %d, want 503", stream.StatusCode)
	}
	health, err := http.Get(srv.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	_ = health.Body.Close()
	if health.StatusCode != http.StatusOK {
		t.Fatalf("health status %d, want 200: liveness does not depend on NATS", health.StatusCode)
	}
}

func readyStatus(t *testing.T, nc *natsclient.Client) int {
	t.Helper()
	mux := http.NewServeMux()
	NewHandler(nc, "ns").RegisterRoutes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ready", nil))
	return rec.Code
}

// When the NATS subscription ends before the thread closes, the stream ends with an
// error the client answers by reconnecting.
func TestProcessMessagesReportsAnEndedSubscription(t *testing.T) {
	ch := make(chan jetstream.Msg)
	close(ch)
	f := follower{tf: &threadFinder{conversationID: "c"}, dedup: newMessageDeduper(), activity: newActivityReporter(unknownLiveness{})}
	err := processMessages(context.Background(), ch, f, func(SSEEvent) {})
	if err != errSubscriptionEnded {
		t.Fatalf("err = %v, want errSubscriptionEnded", err)
	}
}

// timestampField matches the timestamp field of an event's data.
var timestampField = regexp.MustCompile(`,"timestamp":"[^"]*"`)

// withoutTimestamps drops the timestamp fields of a stream, for comparing the rest.
func withoutTimestamps(stream string) string {
	return timestampField.ReplaceAllString(stream, "")
}

func itoa(n uint64) string {
	return strconv.FormatUint(n, 10)
}
