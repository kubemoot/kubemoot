package bridge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestReady_FlipsAfterInitializeResponse pins the JIT-readiness contract
// the Kubernetes startupProbe + readinessProbe rely on. Without this gate,
// the Service would route tool calls to a pod whose pipes are connected
// but whose MCP server is still initialising — the exact race observed
// 2026-05-25 with FastMCP returning "Received request before initialization
// was complete" during the ~45s cold-start window.
func TestReady_FlipsAfterInitializeResponse(t *testing.T) {
	b := New("/tmp", 8080, "/healthz")

	// Phase 1: brand new bridge, nothing initialised yet → 503
	rec := httptest.NewRecorder()
	b.handleReady(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("fresh bridge: /readyz should be 503, got %d", rec.Code)
	}

	// Phase 2: pipes connect → still 503 (initialize handshake not done)
	b.connected.Store(true)
	rec = httptest.NewRecorder()
	b.handleReady(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("pipes connected but no init: /readyz should be 503, got %d", rec.Code)
	}

	// Phase 3: outgoing initialize is observed, response comes back → 200
	outgoing := []byte(`{"jsonrpc":"2.0","method":"initialize","id":1,"params":{}}`)
	b.trackOutgoingInitialize(outgoing)
	incoming := []byte(`{"jsonrpc":"2.0","id":1,"result":{"capabilities":{}}}`)
	b.maybeMarkInitialized(incoming)

	rec = httptest.NewRecorder()
	b.handleReady(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("after initialize handshake: /readyz should be 200, got %d", rec.Code)
	}
}

// TestMaybeMarkInitialized_IgnoresNonInitializeResponses ensures the
// gate is specific to the actual initialize handshake. Random tool-call
// responses that happen to have matching IDs must NOT flip readiness.
func TestMaybeMarkInitialized_IgnoresNonInitializeResponses(t *testing.T) {
	b := New("/tmp", 8080, "/healthz")
	b.connected.Store(true)

	// Tool-call response with id=42 — bridge never saw an outgoing
	// initialize with id=42, so this MUST NOT flip initialized.
	b.maybeMarkInitialized([]byte(`{"jsonrpc":"2.0","id":42,"result":{"content":"ok"}}`))
	if b.initialized.Load() {
		t.Fatalf("orphan response with id=42 should not flip initialized; pendingInits was empty")
	}
}

// TestMaybeMarkInitialized_IgnoresErrorResponses ensures we don't flip
// initialized when the MCP server actually FAILED its initialize call.
// A failed handshake means the server is broken — readiness should stay
// false so Kubernetes restarts the pod via the liveness path eventually.
func TestMaybeMarkInitialized_IgnoresErrorResponses(t *testing.T) {
	b := New("/tmp", 8080, "/healthz")
	b.connected.Store(true)
	b.trackOutgoingInitialize([]byte(`{"jsonrpc":"2.0","method":"initialize","id":7}`))

	// Server replies with an error to the initialize request
	b.maybeMarkInitialized([]byte(`{"jsonrpc":"2.0","id":7,"error":{"code":-32603,"message":"init failed"}}`))
	if b.initialized.Load() {
		t.Fatalf("error response to initialize should not flip initialized")
	}
}

// TestTrackOutgoingInitialize_IgnoresOtherMethods ensures we don't
// pollute pendingInits with random tool calls. Only `initialize`
// requests are tracked.
func TestTrackOutgoingInitialize_IgnoresOtherMethods(t *testing.T) {
	b := New("/tmp", 8080, "/healthz")

	b.trackOutgoingInitialize([]byte(`{"jsonrpc":"2.0","method":"tools/call","id":99,"params":{}}`))
	if _, ok := b.pendingInits.Load("99"); ok {
		t.Fatalf("tools/call should not be tracked as pending initialize")
	}
}

func TestReadStdoutPipe_NormalMessages(t *testing.T) {
	b := New("/tmp", 8080, "/healthz")
	var received []string

	ch := make(chan []byte, 64)
	b.clientMu.Lock()
	b.clients["test"] = ch
	b.clientMu.Unlock()

	input := `{"jsonrpc":"2.0","id":1,"result":"ok"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"result":"done"}` + "\n"

	err := b.readStdoutPipe(strings.NewReader(input), 4*1024*1024)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	close(ch)
	for msg := range ch {
		received = append(received, string(msg))
	}

	if len(received) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(received))
	}
	if received[0] != `{"jsonrpc":"2.0","id":1,"result":"ok"}` {
		t.Errorf("unexpected first message: %s", received[0])
	}
}

func TestReadStdoutPipe_SkipsEmptyAndNonJSON(t *testing.T) {
	b := New("/tmp", 8080, "/healthz")

	ch := make(chan []byte, 64)
	b.clientMu.Lock()
	b.clients["test"] = ch
	b.clientMu.Unlock()

	input := "\n" + "not json\n" + `{"id":1}` + "\n"

	err := b.readStdoutPipe(strings.NewReader(input), 4*1024*1024)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	close(ch)
	var received []string
	for msg := range ch {
		received = append(received, string(msg))
	}

	if len(received) != 1 {
		t.Fatalf("expected 1 message, got %d", len(received))
	}
}

func subscribe(b *Bridge) chan []byte {
	ch := make(chan []byte, 8)
	b.clientMu.Lock()
	b.clients["gateway"] = ch
	b.clientMu.Unlock()
	return ch
}

// TestHandshakeWithARestartedServerAnnouncesToolsListChanged: an SSE client that
// stayed connected while the MCP server process restarted is told to list tools
// again once the new process has completed its handshake.
func TestHandshakeWithARestartedServerAnnouncesToolsListChanged(t *testing.T) {
	b := New("/tmp", 8080, "/healthz")
	ch := subscribe(b)
	stdin := &strings.Builder{}
	b.stdin = nopWriteCloser{stdin}
	b.pipeSessions.Store(2)

	b.sendBridgeInitializedNotification()

	select {
	case msg := <-ch:
		if string(msg) != toolsListChanged {
			t.Fatalf("expected %s, got %s", toolsListChanged, msg)
		}
	default:
		t.Fatalf("no notifications/tools/list_changed after a restarted server's handshake")
	}
	if !strings.Contains(stdin.String(), "notifications/initialized") {
		t.Fatalf("the handshake notification was not sent to the server: %q", stdin.String())
	}
}

// TestHandshakeWithTheFirstServerProcessAnnouncesNothing: clients list tools when
// they connect, so the first server process needs no announcement.
func TestHandshakeWithTheFirstServerProcessAnnouncesNothing(t *testing.T) {
	b := New("/tmp", 8080, "/healthz")
	ch := subscribe(b)
	b.stdin = nopWriteCloser{&strings.Builder{}}
	b.pipeSessions.Store(1)

	b.sendBridgeInitializedNotification()

	select {
	case msg := <-ch:
		t.Fatalf("unexpected message to SSE client: %s", msg)
	default:
	}
}

// TestAFailedHandshakeAnnouncesNothing: when the notification cannot reach the
// server (no stdin), the handshake is not complete and clients are not told to
// list tools from a server that cannot answer.
func TestAFailedHandshakeAnnouncesNothing(t *testing.T) {
	b := New("/tmp", 8080, "/healthz")
	ch := subscribe(b)
	b.pipeSessions.Store(3)

	b.sendBridgeInitializedNotification()

	select {
	case msg := <-ch:
		t.Fatalf("unexpected message to SSE client: %s", msg)
	default:
	}
}

// The bridge is called server to server by the discussion gateway and the MCP gateway, never by a
// browser, so no response may carry a CORS header.
func TestNoResponseCarriesACORSHeader(t *testing.T) {
	assertNoCORS := func(name string, rec *httptest.ResponseRecorder) {
		t.Helper()
		for header := range rec.Header() {
			if strings.HasPrefix(strings.ToLower(header), "access-control-") {
				t.Errorf("%s sent %s", name, header)
			}
		}
	}
	b := New("/tmp", 8080, "/healthz")

	rec := httptest.NewRecorder()
	b.handleHealth(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	assertNoCORS("healthz", rec)

	rec = httptest.NewRecorder()
	b.handleReady(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	assertNoCORS("readyz", rec)

	rec = httptest.NewRecorder()
	preflight := httptest.NewRequest(http.MethodOptions, "/message", nil)
	preflight.Header.Set("Origin", "https://evil.example")
	b.handleMessage(rec, preflight)
	assertNoCORS("message preflight", rec)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("preflight status = %d, want 405", rec.Code)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec = httptest.NewRecorder()
	b.handleSSE(rec, httptest.NewRequest(http.MethodGet, "/sse", nil).WithContext(ctx))
	assertNoCORS("sse", rec)
	if got := rec.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Errorf("sse content type = %q", got)
	}
}

// flushWatcher records how many SSE sessions the bridge had registered each time the response was
// flushed, which is when a client can first read the endpoint event.
type flushWatcher struct {
	*httptest.ResponseRecorder
	b       *Bridge
	flushed []int
}

func (f *flushWatcher) Flush() {
	f.b.clientMu.Lock()
	f.flushed = append(f.flushed, len(f.b.clients))
	f.b.clientMu.Unlock()
}

// A client posts as soon as it reads the endpoint event, and a reply for a session the bridge has not
// registered yet is dropped, so the session must exist before the event is flushed.
func TestHandleSSE_RegistersTheSessionBeforeAnnouncingIt(t *testing.T) {
	b := New("/tmp", 8080, "/healthz")
	w := &flushWatcher{ResponseRecorder: httptest.NewRecorder(), b: b}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b.handleSSE(w, httptest.NewRequest(http.MethodGet, "/sse", nil).WithContext(ctx))
	if len(w.flushed) == 0 || w.flushed[0] != 1 {
		t.Fatalf("sessions registered at the first flush = %v, want 1", w.flushed)
	}
	if !strings.Contains(w.Body.String(), "event: endpoint") {
		t.Fatalf("no endpoint event: %q", w.Body.String())
	}
}
