package liaison

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

// helpDoor imitates the Moot's door for POST /api/v1/recruitments/request.
type helpDoor struct {
	srv  *httptest.Server
	body bus.RecruitAskRequest
	auth string
}

func newHelpDoor(status int, reply string) *helpDoor {
	d := &helpDoor{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+recruitAskRoute, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &d.body)
		d.auth = r.Header.Get("Authorization")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	})
	d.srv = httptest.NewServer(mux)
	return d
}

func helpService(d *helpDoor) *Service {
	return NewService(staticLister{}, doorGateway(fixedDoors{"ns": d.srv.URL}), NewStore(time.Hour), 1)
}

func callRequestHelp(svc *Service, ctx context.Context, thread string, in RequestHelpInput) (*mcp.CallToolResult, RequestHelpOutput) {
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}
	if thread != "" {
		req.Params.SetMeta(map[string]any{metaThreadID: thread, metaConversationID: peerConversation})
	}
	res, out, _ := svc.RequestHelp(ctx, req, in)
	return res, out
}

// The call carries the thread and conversation from _meta and the caller's own token, never a crew or a person, and
// the door's final state is the tool's answer.
func TestRequestHelpForwardsTheTurnAndTheTokenAndAnswersWithTheFinalState(t *testing.T) {
	door := newHelpDoor(http.StatusOK, `{"outcome":"Ready","requestId":"req-1","crew":"second-look-req-1"}`)
	defer door.srv.Close()
	ctx := withCredential(context.Background(), peerToken)
	res, out := callRequestHelp(helpService(door), ctx, peerThread, RequestHelpInput{
		Kind: "subcrew", Namespace: "ns", Definition: "second-look", Purpose: " check the answer "})
	if res != nil || out.Outcome != "Ready" {
		t.Fatalf("result %+v %+v", res, out)
	}
	wantCrewAnswer(t, out)
	wantDoorSaw(t, door)
}

func wantCrewAnswer(t *testing.T, out RequestHelpOutput) {
	t.Helper()
	if out.Crew != "second-look-req-1" {
		t.Fatalf("answer %+v", out)
	}
}

func wantDoorSaw(t *testing.T, door *helpDoor) {
	t.Helper()
	if door.auth != "Bearer "+peerToken {
		t.Fatalf("the door saw the credential %q", door.auth)
	}
	b := door.body
	if b.ThreadID != peerThread || b.ConversationID != peerConversation {
		t.Fatalf("the door saw the turn %+v", b)
	}
	if b.Scope != "crew" || b.Definition != "second-look" || b.Purpose != "check the answer" {
		t.Fatalf("the door saw the request %+v", b)
	}
}

func TestRequestHelpSeatsAndSaysPlainlyWhenHelpWasRefused(t *testing.T) {
	door := newHelpDoor(http.StatusOK, `{"outcome":"Refused","reason":"OverMaxAgents"}`)
	defer door.srv.Close()
	ctx := withCredential(context.Background(), peerToken)
	_, out := callRequestHelp(helpService(door), ctx, peerThread, RequestHelpInput{
		Kind: "seat", Namespace: "ns", Templates: []string{"reviewer"}, Purpose: "read the contract"})
	if out.Outcome != "Refused" || out.Reason != "OverMaxAgents" || door.body.Scope != "agent" {
		t.Fatalf("result %+v, door saw %+v", out, door.body)
	}
}

func TestRequestHelpRefusesACallThatCannotBeMade(t *testing.T) {
	door := newHelpDoor(http.StatusOK, `{"outcome":"Ready"}`)
	defer door.srv.Close()
	svc := helpService(door)
	ctx := withCredential(context.Background(), peerToken)
	ok := RequestHelpInput{Kind: "seat", Namespace: "ns", Templates: []string{"a"}, Purpose: "p"}
	for name, c := range map[string]struct {
		thread string
		in     RequestHelpInput
	}{
		"no thread":    {"", ok},
		"bad kind":     {peerThread, RequestHelpInput{Kind: "team", Namespace: "ns", Purpose: "p"}},
		"no purpose":   {peerThread, RequestHelpInput{Kind: "seat", Namespace: "ns", Templates: []string{"a"}}},
		"no namespace": {peerThread, RequestHelpInput{Kind: "seat", Templates: []string{"a"}, Purpose: "p"}},
	} {
		if res, _ := callRequestHelp(svc, ctx, c.thread, c.in); res == nil || !res.IsError {
			t.Errorf("%s: the call was made", name)
		}
	}
	if door.body.Scope != "" {
		t.Error("a refused call reached the door")
	}
}

func TestRequestHelpIsAnErrorWhenTheDoorAnswersNothingReadable(t *testing.T) {
	door := newHelpDoor(http.StatusBadGateway, `bad gateway`)
	defer door.srv.Close()
	ctx := withCredential(context.Background(), peerToken)
	res, _ := callRequestHelp(helpService(door), ctx, peerThread, RequestHelpInput{Kind: "seat", Namespace: "ns", Templates: []string{"a"}, Purpose: "p"})
	if res == nil || !res.IsError {
		t.Fatalf("result %+v", res)
	}
}

// A crew's token reaches request_help beside ask_crew, and is carried to its own namespace's door only.
func TestACrewsTokenReachesRequestHelp(t *testing.T) {
	door := newHelpDoor(http.StatusOK, `{"outcome":"Ready","requestId":"req-9"}`)
	defer door.srv.Close()
	srv := httptest.NewServer(NewHandlerWithAuth(helpService(door), sharedToken, clusterAuth(false)))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	token := crewToken("kubemoot-peers/ns")
	session := connectSession(ctx, t, srv.URL+"/mcp", token)
	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "request_help", Arguments: map[string]any{"kind": "seat", "namespace": "ns", "templates": []string{"a"}, "purpose": "p"},
		Meta: mcp.Meta{metaThreadID: peerThread, metaConversationID: peerConversation}})
	if err != nil || res.IsError || door.auth != "Bearer "+token {
		t.Fatalf("request_help: %v %+v, door saw %q", err, res, door.auth)
	}
}

// A pending answer carries its phase and id; a call with only the id reads the request again, makes none and needs
// no kind, purpose, thread or conversation.
func TestRequestHelpReadsARequestByItsIdAndReturnsItsPendingPhase(t *testing.T) {
	door := newHelpDoor(http.StatusOK, `{"outcome":"pending","phase":"NeedsApproval","requestId":"req-0000000a"}`)
	defer door.srv.Close()
	ctx := withCredential(context.Background(), peerToken)
	res, out := callRequestHelp(helpService(door), ctx, "", RequestHelpInput{Namespace: "ns", RequestID: " req-0000000a "})
	if res != nil || out.Outcome != "pending" || out.Phase != "NeedsApproval" || out.RequestID != "req-0000000a" {
		t.Fatalf("result %+v %+v", res, out)
	}
	if door.body.RequestID != "req-0000000a" || door.body.Scope != "" || door.auth != "Bearer "+peerToken {
		t.Errorf("the door saw %+v with %q", door.body, door.auth)
	}
	if res, _ := callRequestHelp(helpService(door), ctx, "", RequestHelpInput{RequestID: "req-0000000a"}); res == nil {
		t.Error("a read with no namespace was made")
	}
}
