package liaison

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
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
	// peerConversation is the conversation of the turn the tool call is made in.
	peerConversation = "conv-7"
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
		req.Params.SetMeta(map[string]any{metaThreadID: thread, metaConversationID: peerConversation})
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
	if res != nil || out.Outcome != "accepted" || out.RequestID != "r1" || out.Hint != wantHintPeerAccepted {
		t.Fatalf("result %+v %+v", res, out)
	}
	if door.auth != "Bearer "+peerToken || door.body.ThreadID != peerThread || door.body.ConversationID != peerConversation || door.body.Callee != "b" || door.body.Question != "why?" {
		t.Fatalf("the door saw %q %+v", door.auth, door.body)
	}
}

// A refusal is an answer the model reads, not an error of the tool.
func TestAskCrewReturnsTheDoorsRefusalAsAnAnswer(t *testing.T) {
	door := newPeerDoor(http.StatusForbidden, `{"outcome":"refused","reason":"not listed"}`)
	defer door.srv.Close()
	ctx := withCredential(context.Background(), peerToken)
	res, out := callAskCrew(peerService(door), ctx, peerThread, AskCrewInput{Crew: "b", Namespace: "ns", Question: "q"})
	if res != nil || out.Outcome != "refused" || out.Reason != "not listed" || out.Hint != wantHintPeerRefused {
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

// crewToken is a token as a crew's agents present it: not signed here, since the door verifies it.
func crewToken(aud ...string) string {
	enc := func(v string) string { return base64.RawURLEncoding.EncodeToString([]byte(v)) }
	list, _ := json.Marshal(aud)
	return enc(`{"alg":"none"}`) + "." + enc(fmt.Sprintf(`{"aud":%s}`, list)) + ".sig"
}

func TestPeerNamespaceOfReadsOnlyThePeerAudience(t *testing.T) {
	for name, c := range map[string]struct{ token, want string }{
		"a crew's token":                   {crewToken("kubemoot-peers/ns"), "ns"},
		"among other audiences":            {crewToken("https://kubernetes.default.svc", "kubemoot-peers/moot-a"), "moot-a"},
		"another audience":                 {crewToken("https://kubernetes.default.svc"), ""},
		"a namespace that is no DNS label": {crewToken("kubemoot-peers/evil.example.com:80/x"), ""},
		"an upper case namespace":          {crewToken("kubemoot-peers/Ns"), ""},
		"a long namespace":                 {crewToken("kubemoot-peers/" + strings.Repeat("a", 64)), ""},
		"an empty namespace":               {crewToken("kubemoot-peers/"), ""},
		"a person's opaque token":          {"opaque-token", ""},
		"not base64":                       {"a.%%%.c", ""},
		"a payload that is no JSON":        {"a." + base64.RawURLEncoding.EncodeToString([]byte("nope")) + ".c", ""},
	} {
		if got := peerNamespaceOf(c.token); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// Across the token check and the liaison: a crew's token is not verified by the liaison, reaches ask_crew,
// is carried to the door of the namespace its audience names, and reaches no other tool.
func TestACrewsTokenReachesAskCrewAndNothingElse(t *testing.T) {
	door := newPeerDoor(http.StatusAccepted, `{"outcome":"accepted","requestId":"r9"}`)
	defer door.srv.Close()
	svc := peerService(door)
	srv := httptest.NewServer(NewHandlerWithAuth(svc, sharedToken, clusterAuth(false)))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	token := crewToken("kubemoot-peers/ns")
	session := connectSession(ctx, t, srv.URL+"/mcp", token)

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "ask_crew", Arguments: map[string]any{"crew": "b", "namespace": "ns", "question": "why"},
		Meta: mcp.Meta{metaThreadID: peerThread, metaConversationID: peerConversation}})
	if err != nil || res.IsError {
		t.Fatalf("ask_crew: %v %+v", err, res)
	}
	if door.auth != "Bearer "+token || door.body.ThreadID != peerThread || door.body.ConversationID != peerConversation {
		t.Fatalf("the door saw %q %+v", door.auth, door.body)
	}
	other, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_crews", Arguments: map[string]any{}})
	if err != nil || !other.IsError {
		t.Fatalf("a crew's token reached another tool: %v %+v", err, other)
	}
	wrong, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "ask_crew", Arguments: map[string]any{"crew": "b", "namespace": "elsewhere", "question": "why"},
		Meta: mcp.Meta{metaThreadID: peerThread, metaConversationID: peerConversation}})
	if err != nil || !wrong.IsError {
		t.Fatalf("a crew's token was carried to another namespace's door: %v %+v", err, wrong)
	}
}
