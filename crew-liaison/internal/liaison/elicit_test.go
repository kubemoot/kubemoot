package liaison

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// hmacSealer is a StateSealer that signs, not encrypts, which is enough to tell a value from
// another purpose or a changed one.
type hmacSealer struct{ key []byte }

func (h hmacSealer) mac(purpose, payload string) string {
	m := hmac.New(sha256.New, h.key)
	m.Write([]byte(purpose + "\x00" + payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (h hmacSealer) Seal(purpose string, v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return payload + "." + h.mac(purpose, payload), nil
}

func (h hmacSealer) Open(purpose, blob string, v any) error {
	payload, sig, ok := strings.Cut(blob, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(h.mac(purpose, payload))) {
		return errors.New("bad")
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

const (
	revision2026 = "2026-07-28"
	toolAsk      = "ask"
	kindElicit   = "elicitation"
)

// callerWith is a tool request on revision 2026-07-28 with the client's capabilities and the
// state it echoes back, if any.
func callerWith(caps map[string]any, state string) *mcp.CallToolRequest {
	meta := mcp.Meta{mcp.MetaKeyProtocolVersion: revision2026, mcp.MetaKeyClientCapabilities: caps}
	return &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: toolAsk, Meta: meta, RequestState: state}}
}

var urlCaps = map[string]any{kindElicit: map[string]any{"form": map[string]any{}, "url": map[string]any{}}}

func elicitService(t *testing.T, f *fakeGateway, stub *stubAccounts) *Service {
	t.Helper()
	return newTestService(t, f, 2).WithAccounts(stub).WithStateSealer(hmacSealer{key: []byte("k")})
}

func otherPersonCtx(t *testing.T) context.Context {
	t.Helper()
	signer, _ := hopKeyPair(t)
	return withAsserter(context.Background(), signer, &identity.Identity{Issuer: identity.IssuerKubernetes, Subject: "oidc:bob"})
}

func askAs(svc *Service, req *mcp.CallToolRequest, ctx context.Context) (*mcp.CallToolResult, AskOutput) {
	res, out, _ := svc.Ask(ctx, req, AskInput{Crew: testCrew, Question: testQuestion, WaitSeconds: sec(5)})
	return res, out
}

func TestAClientThatCanOpenLinksIsSentToTheConnectPage(t *testing.T) {
	f := newFakeGateway(synthesisEvents()...)
	defer f.srv.Close()
	svc := elicitService(t, f, &stubAccounts{pending: []ConnectionView{exampleLibrary}})
	res, _ := askAs(svc, callerWith(urlCaps, ""), doorCtx(t))
	if res == nil || len(res.Content) != 0 || res.RequestState == "" || len(res.InputRequests) != 1 {
		t.Fatalf("result: %+v", res)
	}
	checkElicit(t, res)
	if f.started() != 0 {
		t.Error("nothing starts before the connection exists")
	}
}

func checkElicit(t *testing.T, res *mcp.CallToolResult) {
	t.Helper()
	elicit, ok := res.InputRequests["connect_"+acctLibrary].(*mcp.ElicitParams)
	if !ok || elicit.Mode != "url" || elicit.URL != exampleLibrary.ConnectURL || elicit.ElicitationID == "" ||
		!strings.Contains(elicit.Message, "Example Library") {
		t.Fatalf("elicitation: %+v", res.InputRequests)
	}
}

func TestOtherClientsKeepTheLinkInTheResult(t *testing.T) {
	cases := map[string]struct {
		req    *mcp.CallToolRequest
		sealer bool
	}{
		"no capabilities":   {callerWith(map[string]any{}, ""), true},
		"form only":         {callerWith(map[string]any{kindElicit: map[string]any{"form": map[string]any{}}}, ""), true},
		"an older revision": {&mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "ask"}}, true},
		"no request":        {nil, true},
		"no state sealer":   {callerWith(urlCaps, ""), false},
	}
	for name, c := range cases {
		f := newFakeGateway(synthesisEvents()...)
		svc := newTestService(t, f, 2).WithAccounts(&stubAccounts{pending: []ConnectionView{exampleLibrary}})
		if c.sealer {
			svc.WithStateSealer(hmacSealer{key: []byte("k")})
		}
		res, out := askAs(svc, c.req, doorCtx(t))
		f.srv.Close()
		if res == nil || len(res.InputRequests) != 0 || out.State != StateNeedsConnection {
			t.Errorf("%s: %+v %+v", name, res, out)
			continue
		}
		checkLinkLine(t, res)
	}
}

// issuedState is the requestState a first ask returned.
func issuedState(t *testing.T, svc *Service) string {
	t.Helper()
	res, _ := askAs(svc, callerWith(urlCaps, ""), doorCtx(t))
	if res == nil || res.RequestState == "" {
		t.Fatalf("no state issued: %+v", res)
	}
	return res.RequestState
}

func TestTheRetryProceedsOnceTheAccountIsConnected(t *testing.T) {
	f := newFakeGateway(synthesisEvents()...)
	defer f.srv.Close()
	stub := &stubAccounts{pending: []ConnectionView{exampleLibrary}}
	svc := elicitService(t, f, stub)
	state := issuedState(t, svc)

	stub.pending = nil
	res, out := askAs(svc, callerWith(urlCaps, state), doorCtx(t))
	if res != nil || out.State != StateAnswered {
		t.Fatalf("the retry: %+v %+v", res, out)
	}
}

func TestTheRetryAsksAgainWhileTheAccountIsStillMissing(t *testing.T) {
	f := newFakeGateway(synthesisEvents()...)
	defer f.srv.Close()
	svc := elicitService(t, f, &stubAccounts{pending: []ConnectionView{exampleLibrary}})
	state := issuedState(t, svc)
	res, _ := askAs(svc, callerWith(urlCaps, state), doorCtx(t))
	if res == nil || len(res.InputRequests) != 1 || res.RequestState == "" || res.RequestState == state {
		t.Fatalf("a fresh round: %+v", res)
	}
}

func TestAStateThatIsNotThisCallsIsRefusedAndStartsNothing(t *testing.T) {
	f := newFakeGateway(synthesisEvents()...)
	defer f.srv.Close()
	clock := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	stub := &stubAccounts{pending: []ConnectionView{exampleLibrary}}
	svc := elicitService(t, f, stub)
	svc.now = func() time.Time { return clock }
	state := issuedState(t, svc)
	stub.pending = nil

	for name, c := range map[string]struct {
		state    string
		question string
		advance  time.Duration
		ctx      context.Context
	}{
		"another question": {state, "a different question", 0, doorCtx(t)},
		"expired":          {state, testQuestion, stateLife + time.Second, doorCtx(t)},
		"tampered":         {state[:len(state)-3] + "AAA", testQuestion, 0, doorCtx(t)},
		"garbage":          {"not a state", testQuestion, 0, doorCtx(t)},
		"another person":   {state, testQuestion, 0, otherPersonCtx(t)},
	} {
		svc.now = func() time.Time { return clock.Add(c.advance) }
		res, _, _ := svc.Ask(c.ctx, callerWith(urlCaps, c.state), AskInput{Crew: testCrew, Question: c.question, WaitSeconds: sec(0)})
		if res == nil || !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "ask again") {
			t.Errorf("%s: %+v", name, res)
		}
	}
	if f.started() != 0 {
		t.Errorf("a refused retry started %d discussions", f.started())
	}
}

// wireServer serves the door's MCP handler for a person who must connect one account.
func wireServer(t *testing.T) *httptest.Server {
	t.Helper()
	f := newFakeGateway(synthesisEvents()...)
	t.Cleanup(f.srv.Close)
	svc := elicitService(t, f, &stubAccounts{pending: []ConnectionView{exampleLibrary}})
	handler := newMCPHandler(NewMCPServer(svc))
	signed := doorCtx(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(signed))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// wireResult is the part of a tools/call answer the connect flow decides.
type wireResult struct {
	Error  json.RawMessage `json:"error"`
	Result struct {
		ResultType    string                     `json:"resultType"`
		InputRequests map[string]json.RawMessage `json:"inputRequests"`
		RequestState  string                     `json:"requestState"`
		IsError       bool                       `json:"isError"`
		Content       []struct {
			Text string `json:"text"`
		} `json:"content"`
	} `json:"result"`
}

// wireCall posts one JSON-RPC call to srv under the given protocol revision. meta is the
// params object.
func wireCall(t *testing.T, srv *httptest.Server, revision, method, params string) wireResult {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":` + params + `}`
	req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", revision)
	req.Header.Set("Mcp-Method", method)
	if method == "tools/call" {
		req.Header.Set("Mcp-Name", toolAsk)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var got wireResult
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	if got.Error != nil {
		t.Fatalf("the call failed: %s", raw)
	}
	return got
}

func askParams(meta string) string {
	p := `{"name":"ask","arguments":{"crew":"` + testCrew + `","question":"` + testQuestion + `"}`
	if meta != "" {
		p += `,"_meta":` + meta
	}
	return p + `}`
}

// TestTheWireAnswerIsInputRequired pins what a 2026-07-28 client receives.
func TestTheWireAnswerIsInputRequired(t *testing.T) {
	srv := wireServer(t)
	meta := `{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientCapabilities":{"elicitation":{"url":{}}}}`
	r := wireCall(t, srv, revision2026, "tools/call", askParams(meta)).Result
	if r.ResultType != "input_required" || len(r.InputRequests) != 1 || r.RequestState == "" || len(r.Content) != 0 ||
		!strings.Contains(string(r.InputRequests["connect_"+acctLibrary]), `"mode":"url"`) {
		t.Fatalf("wire answer: %+v", r)
	}
}

// TestAClientWithoutElicitationGetsTheSignInLinkInTheResult pins what every other client
// receives over the wire: an ordinary result whose text is the connect link, never an error,
// an input request or a state. It covers a client on revision 2025-11-25 that declared url
// elicitation at initialize (the stateless door never sees it), a 2026-07-28 client that
// declared form mode only, and one that declared nothing.
func TestAClientWithoutElicitationGetsTheSignInLinkInTheResult(t *testing.T) {
	const older = "2025-11-25"
	cases := map[string]struct {
		revision, meta string
		initialize     bool
	}{
		"older client that declared url at initialize": {older, "", true},
		"2026 client with form mode only": {revision2026, `{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
			`"io.modelcontextprotocol/clientCapabilities":{"elicitation":{"form":{}}}}`, false},
		"2026 client with no capabilities": {revision2026, `{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
			`"io.modelcontextprotocol/clientCapabilities":{}}`, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			srv := wireServer(t)
			if c.initialize {
				wireCall(t, srv, older, "initialize", `{"protocolVersion":"`+older+`",`+
					`"capabilities":{"elicitation":{"form":{},"url":{}}},"clientInfo":{"name":"c","version":"0"}}`)
			}
			r := wireCall(t, srv, c.revision, "tools/call", askParams(c.meta)).Result
			if r.ResultType == "input_required" || len(r.InputRequests) != 0 || r.RequestState != "" || r.IsError {
				t.Fatalf("this client must not be elicited: %+v", r)
			}
			if len(r.Content) == 0 ||
				!strings.Contains(r.Content[0].Text, "connect your Example Library account: "+exampleLibrary.ConnectURL) ||
				!strings.Contains(r.Content[0].Text, "ask again") {
				t.Fatalf("the sign-in link must be in the result: %+v", r)
			}
		})
	}
}

func TestTheReconnectWordingIsOneAcrossTheLineTheMidwayLineAndTheElicitation(t *testing.T) {
	again := ConnectionView{Account: acctLibrary, DisplayName: exampleName, State: "needs_reconnect", ConnectURL: exampleLibrary.ConnectURL}
	for name, got := range map[string]string{
		"line":     connectLine([]ConnectionView{again}),
		"midway":   midwayLine([]ConnectionView{again}),
		kindElicit: elicitMessage(again),
	} {
		if !strings.Contains(strings.ToLower(got), "connect again") {
			t.Errorf("%s does not say connect again: %q", name, got)
		}
	}
	for name, got := range map[string]string{
		"line":     connectLine([]ConnectionView{exampleLibrary}),
		"midway":   midwayLine([]ConnectionView{exampleLibrary}),
		kindElicit: elicitMessage(exampleLibrary),
	} {
		if strings.Contains(strings.ToLower(got), "again account") || strings.Contains(strings.ToLower(got), "connect again") {
			t.Errorf("%s says again for a first connection: %q", name, got)
		}
	}
	if !strings.HasPrefix(connectLine([]ConnectionView{exampleLibrary}), "To use this crew, connect your") ||
		!strings.HasPrefix(midwayLine([]ConnectionView{exampleLibrary}), "The crew could not use") {
		t.Error("each sentence keeps its own opening")
	}
}
