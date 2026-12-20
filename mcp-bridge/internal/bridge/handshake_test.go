package bridge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// testSession is the session subscribe registers.
const testSession = "gateway"

const serverInitResult = `{"protocolVersion":"2024-11-05","capabilities":{"tools":{}},"serverInfo":{"name":"stdio","version":"1"}}`

// initializedBridge is a bridge whose server has answered the bridge's own initialize, as it has
// in a ready pod, with one SSE session subscribed and the server's stdin captured.
func initializedBridge(t *testing.T) (*Bridge, chan []byte, *strings.Builder) {
	t.Helper()
	b, stdin := connectedBridge()
	// An ordinary tracked id: the bridge's own id would also send notifications/initialized from
	// a goroutine, racing the test's reads of stdin.
	b.pendingInits.Store("1", struct{}{})
	b.maybeMarkInitialized([]byte(`{"jsonrpc":"2.0","id":1,"result":` + serverInitResult + `}`))
	if !b.initialized.Load() {
		t.Fatal("the bridge's own handshake did not complete")
	}
	return b, subscribe(b), stdin
}

// connectedBridge is a bridge whose server has connected its pipes but not yet completed a handshake.
func connectedBridge() (*Bridge, *strings.Builder) {
	b := New("/tmp", 8080, "/healthz")
	stdin := &strings.Builder{}
	b.stdin = nopWriteCloser{stdin}
	b.connected.Store(true)
	return b, stdin
}

func postMessage(b *Bridge, session, body string) int {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/message?sessionId="+session, strings.NewReader(body))
	b.handleMessage(rec, req)
	return rec.Code
}

func received(t *testing.T, ch chan []byte) map[string]json.RawMessage {
	t.Helper()
	select {
	case msg := <-ch:
		var out map[string]json.RawMessage
		if err := json.Unmarshal(msg, &out); err != nil {
			t.Fatalf("the session received invalid JSON %q: %v", msg, err)
		}
		return out
	default:
		t.Fatal("the session received nothing")
		return nil
	}
}

func TestAClientInitializeAfterTheHandshakeIsAnsweredByTheBridge(t *testing.T) {
	b, ch, stdin := initializedBridge(t)
	sent := stdin.Len()

	if code := postMessage(b, testSession, `{"jsonrpc":"2.0","id":7,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`); code != http.StatusAccepted {
		t.Fatalf("status %d, want 202", code)
	}

	reply := received(t, ch)
	if string(reply["id"]) != "7" {
		t.Fatalf("the reply carries id %s, want the client's 7", reply["id"])
	}
	if string(reply["result"]) != serverInitResult {
		t.Fatalf("the reply carries %s, want the server's initialize result", reply["result"])
	}
	if stdin.Len() != sent {
		t.Fatalf("a second initialize reached the server: %q", stdin.String()[sent:])
	}
}

func TestAStringIDIsAnsweredUnchanged(t *testing.T) {
	b, ch, _ := initializedBridge(t)

	postMessage(b, testSession, `{"jsonrpc":"2.0","id":"init-1","method":"initialize","params":{}}`)

	if id := string(received(t, ch)["id"]); id != `"init-1"` {
		t.Fatalf("the reply carries id %s, want \"init-1\"", id)
	}
}

func TestTheClientsInitializedNotificationDoesNotReachTheServer(t *testing.T) {
	b, ch, stdin := initializedBridge(t)
	sent := stdin.Len()

	if code := postMessage(b, testSession, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); code != http.StatusAccepted {
		t.Fatalf("status %d, want 202", code)
	}

	if stdin.Len() != sent {
		t.Fatalf("the notification reached the server: %q", stdin.String()[sent:])
	}
	select {
	case msg := <-ch:
		t.Fatalf("a notification has no reply, the session received %s", msg)
	default:
	}
}

func TestOtherRequestsStillReachTheServer(t *testing.T) {
	b, _, stdin := initializedBridge(t)
	sent := stdin.Len()

	postMessage(b, testSession, `{"jsonrpc":"2.0","id":8,"method":"tools/list"}`)

	if !strings.Contains(stdin.String()[sent:], `"tools/list"`) {
		t.Fatalf("tools/list did not reach the server: %q", stdin.String()[sent:])
	}
}

func TestAnInitializeBeforeTheHandshakeCompletesGoesToTheServer(t *testing.T) {
	b, stdin := connectedBridge()
	subscribe(b)

	postMessage(b, testSession, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)

	if !strings.Contains(stdin.String(), `"initialize"`) {
		t.Fatalf("with no handshake yet the initialize must reach the server: %q", stdin.String())
	}
}

func TestAnInitializeWithoutASessionGoesToTheServer(t *testing.T) {
	b, _, stdin := initializedBridge(t)
	sent := stdin.Len()

	postMessage(b, "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)

	if !strings.Contains(stdin.String()[sent:], `"initialize"`) {
		t.Fatalf("with no session to answer the initialize must reach the server: %q", stdin.String()[sent:])
	}
}

func TestAnInitializeWithAMissingOrNullIDIsNotAnswered(t *testing.T) {
	b, _, _ := initializedBridge(t)

	for _, body := range []string{
		`{"jsonrpc":"2.0","method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":null,"method":"initialize","params":{}}`,
	} {
		if b.answerHandshake(testSession, []byte(body)) {
			t.Fatalf("answered %s, which has no id to answer", body)
		}
	}
}

func TestAFailedServerHandshakeKeepsNoResult(t *testing.T) {
	b, _ := connectedBridge()
	subscribe(b)
	b.pendingInits.Store("7", struct{}{})

	b.maybeMarkInitialized([]byte(`{"jsonrpc":"2.0","id":7,"error":{"code":-32603,"message":"init failed"}}`))

	if b.initResult.Load() != nil {
		t.Fatal("an initialize error must not be kept as the handshake result")
	}
	if b.answerHandshake(testSession, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`)) {
		t.Fatal("answered an initialize with no successful server handshake")
	}
}

func TestANewServerProcessNeedsItsOwnHandshake(t *testing.T) {
	b, _, stdin := initializedBridge(t)

	b.resetHandshake()
	sent := stdin.Len()
	postMessage(b, testSession, `{"jsonrpc":"2.0","id":9,"method":"initialize","params":{}}`)

	if b.initialized.Load() || b.initResult.Load() != nil {
		t.Fatal("a new server process kept the old process's handshake")
	}
	if !strings.Contains(stdin.String()[sent:], `"initialize"`) {
		t.Fatalf("the new process must see the initialize: %q", stdin.String()[sent:])
	}
}

// A client whose initialize reached the server first made the handshake the server accepted, and
// the bridge's own was refused; that client's notifications/initialized completes it.
func TestTheNotificationOfAClientThatMadeTheHandshakeReachesTheServer(t *testing.T) {
	b, stdin := connectedBridge()
	ch := subscribe(b)

	postMessage(b, testSession, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	bridgeID := strings.TrimSpace(stdin.String())
	var forwarded struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal([]byte(bridgeID), &forwarded); err != nil {
		t.Fatalf("the initialize did not reach the server: %q", stdin.String())
	}
	b.handleLine([]byte(`{"jsonrpc":"2.0","id":` + string(forwarded.ID) + `,"result":` + serverInitResult + `}`))
	if id := string(received(t, ch)["id"]); id != "1" {
		t.Fatalf("the server's reply reached the client with id %s, want 1", id)
	}
	sent := stdin.Len()

	postMessage(b, testSession, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)

	if !strings.Contains(stdin.String()[sent:], "notifications/initialized") {
		t.Fatalf("the handshake's own notification was dropped: %q", stdin.String()[sent:])
	}
}

func TestAnInitializeFromASessionWithNoStreamGoesToTheServer(t *testing.T) {
	b, _, stdin := initializedBridge(t)
	sent := stdin.Len()

	postMessage(b, "no-stream", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)

	if !strings.Contains(stdin.String()[sent:], `"initialize"`) {
		t.Fatalf("with no stream to answer on the initialize must reach the server: %q", stdin.String()[sent:])
	}
}
