package liaison

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

const (
	peerToken  = "agents-token"
	peerThread = "thread-7"
)

// peerDoor imitates the Moot's door for POST /api/v1/peers/ask: it keeps the last body and the credential,
// and answers with the status and body it is given.
type peerDoor struct {
	srv    *httptest.Server
	status int
	reply  string
	body   bus.PeerAskRequest
	auth   string
}

func newPeerDoor(status int, reply string) *peerDoor {
	d := &peerDoor{status: status, reply: reply}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+peerAskRoute, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &d.body)
		d.auth = r.Header.Get("Authorization")
		w.WriteHeader(d.status)
		_, _ = w.Write([]byte(d.reply))
	})
	d.srv = httptest.NewServer(mux)
	return d
}

func peerService(door *peerDoor) *Service {
	g := doorGateway(fixedDoors{"ns": door.srv.URL})
	return NewService(staticLister{}, g, NewStore(time.Hour), 1)
}

func callAskCrew(svc *Service, ctx context.Context, thread string, in AskCrewInput) (*mcp.CallToolResult, AskCrewOutput) {
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}
	if thread != "" {
		req.Params.SetMeta(map[string]any{metaThreadID: thread})
	}
	res, out, _ := svc.AskCrew(ctx, req, in)
	return res, out
}

// The call carries the thread from the tool's _meta and the credential the caller presented, and the
// door's answer is the tool's.
func TestAskCrewForwardsTheThreadFromMetaAndTheCallersToken(t *testing.T) {
	door := newPeerDoor(http.StatusAccepted, `{"outcome":"accepted","requestId":"r1"}`)
	defer door.srv.Close()
	ctx := withCredential(context.Background(), peerToken)
	res, out := callAskCrew(peerService(door), ctx, peerThread, AskCrewInput{Crew: "b", Namespace: "ns", Question: " why? "})
	if res != nil || out.Outcome != "accepted" || out.RequestID != "r1" || out.Hint != hintPeerAccepted {
		t.Fatalf("result %+v %+v", res, out)
	}
	if door.auth != "Bearer "+peerToken || door.body.ThreadID != peerThread || door.body.Callee != "b" || door.body.Question != "why?" {
		t.Fatalf("the door saw %q %+v", door.auth, door.body)
	}
}

// A refusal is an answer the model reads, not an error of the tool.
func TestAskCrewReturnsTheDoorsRefusalAsAnAnswer(t *testing.T) {
	door := newPeerDoor(http.StatusForbidden, `{"outcome":"refused","reason":"not listed"}`)
	defer door.srv.Close()
	ctx := withCredential(context.Background(), peerToken)
	res, out := callAskCrew(peerService(door), ctx, peerThread, AskCrewInput{Crew: "b", Namespace: "ns", Question: "q"})
	if res != nil || out.Outcome != "refused" || out.Reason != "not listed" || out.Hint != hintPeerRefused {
		t.Fatalf("result %+v %+v", res, out)
	}
}

func TestAskCrewRefusesWhatCannotBeACall(t *testing.T) {
	door := newPeerDoor(http.StatusAccepted, `{"outcome":"accepted"}`)
	defer door.srv.Close()
	svc := peerService(door)
	with := withCredential(context.Background(), peerToken)
	cases := map[string]struct {
		ctx    context.Context
		thread string
		in     AskCrewInput
		want   string
	}{
		"no question":    {with, peerThread, AskCrewInput{Crew: "b", Namespace: "ns"}, "question is required"},
		"no crew":        {with, peerThread, AskCrewInput{Namespace: "ns", Question: "q"}, "required"},
		"no thread":      {with, "", AskCrewInput{Crew: "b", Namespace: "ns", Question: "q"}, "no thread"},
		"no credential":  {context.Background(), peerThread, AskCrewInput{Crew: "b", Namespace: "ns", Question: "q"}, "credential"},
		"no such moot":   {with, peerThread, AskCrewInput{Crew: "b", Namespace: "gone", Question: "q"}, ""},
		"thread in args": {with, "", AskCrewInput{Crew: "b", Namespace: "ns", Question: "q thread " + peerThread}, "no thread"},
	}
	for name, c := range cases {
		res, _ := callAskCrew(svc, c.ctx, c.thread, c.in)
		if res == nil || !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, c.want) {
			t.Errorf("%s: %+v", name, res)
		}
	}
	if door.auth != "" {
		t.Fatal("a call that could not be made reached the door")
	}
}

func TestAskCrewReportsADoorThatAnswersNothingReadable(t *testing.T) {
	door := newPeerDoor(http.StatusBadGateway, `<html>`)
	defer door.srv.Close()
	ctx := withCredential(context.Background(), peerToken)
	res, _ := callAskCrew(peerService(door), ctx, peerThread, AskCrewInput{Crew: "b", Namespace: "ns", Question: "q"})
	if res == nil || !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "502") {
		t.Fatalf("%+v", res)
	}
}
