package liaison

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/askerzone"
	"github.com/kubemoot/kubemoot/operator/pkg/catransport"
	"github.com/kubemoot/kubemoot/operator/pkg/sse"
)

// Event is the part of a discussion gateway stream event the liaison acts on.
// Agent names, signals, and summaries are deliberately not decoded.
type Event struct {
	Type    string `json:"type"`
	Content string `json:"content,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Event types emitted by the discussion gateway that the liaison reacts to.
const (
	EventFinding   = "finding"
	EventSynthesis = "synthesis"
	EventError     = "error"
	EventDone      = "done"
)

// Gateway talks to a namespace's discussion gateway over its HTTP API: the Moot's door when the
// namespace has a Moot, a crew's own gateway when it has none.
type Gateway struct {
	client *http.Client
	// scheme is how the liaison reaches gateways: https verified against the CA bundle, or
	// plain http when the install serves no TLS.
	scheme string
	// doors says where a namespace's door is; nil means every crew has its own gateway.
	doors Doors
	// doorURL turns the address a Moot publishes into the base the liaison calls; inClusterDoor
	// unless a test points the gateway at a server of its own.
	doorURL func(address, namespace string) string
	// resolve, when set, gives the URL of a crew's discussion API directly; tests use it.
	resolve func(namespace, crew string) string
}

// NewGateway returns a client that reaches a crew's own gateway through its in-cluster Service,
// <crew>-discussion in the crew's namespace, over plain http. WithDoors points it at the Moot's
// door in a namespace that has one.
func NewGateway() *Gateway {
	return &Gateway{
		client: &http.Client{Timeout: 0}, // streams are long-lived; callers bound them with ctx
		scheme: schemeHTTP,
	}
}

// NewGatewayWithCA returns a client that reaches each gateway over https, verifying the
// certificate against the CA bundle in caFile, which it reads again when it changes. The call
// carries the caller's bearer token.
func NewGatewayWithCA(caFile string) (*Gateway, error) {
	transport, err := catransport.New(caFile)
	if err != nil {
		return nil, err
	}
	return &Gateway{client: &http.Client{Timeout: 0, Transport: transport}, scheme: schemeHTTPS}, nil
}

// NewGatewayAt returns a client whose crew gateway URLs come from resolve; tests use it.
func NewGatewayAt(resolve func(namespace, crew string) string) *Gateway {
	g := NewGateway()
	g.resolve = resolve
	return g
}

// WithDoors makes the gateway reach a namespace's Moot door, at the address the Moot publishes,
// and returns it. A namespace with no Moot still uses the crew's own gateway.
func (g *Gateway) WithDoors(doors Doors) *Gateway {
	g.doors = doors
	return g
}

// crewURL is the URL of one crew's discussion API: <door>/api/v1/discussions/<crew> at the Moot's
// door, or the crew's own gateway when the namespace has no Moot.
func (g *Gateway) crewURL(ctx context.Context, namespace, crew string) (string, error) {
	if g.resolve != nil {
		return g.resolve(namespace, crew), nil
	}
	door, err := g.doorOf(ctx, namespace)
	if err != nil {
		return "", err
	}
	if door == "" {
		return fmt.Sprintf("%s://%s-discussion.%s.svc/api/v1/discussions/%s", g.scheme, crew, namespace, crew), nil
	}
	return door + "/api/v1/discussions/" + crew, nil
}

// doorOf is the door of namespace's Moot, ready to append a route to, or "" when the namespace
// has no Moot.
func (g *Gateway) doorOf(ctx context.Context, namespace string) (string, error) {
	if g.doors == nil {
		return "", nil
	}
	address, err := g.doors.Address(ctx, namespace)
	if err != nil || address == "" {
		return "", err
	}
	if g.doorURL != nil {
		return g.doorURL(address, namespace), nil
	}
	return inClusterDoor(address, namespace, g.scheme), nil
}

// startFields is the body of a question: the message and, when it is a zone in the IANA database,
// the asker's time zone. One that is not is dropped, so the gateway never sees it.
func startFields(crew, question, timeZone string) map[string]string {
	fields := map[string]string{"message": question}
	if zone, ok := askerzone.Valid(timeZone); ok {
		fields["timeZone"] = zone
	} else if timeZone != "" {
		log.V(1).Info("Dropped a time zone that is not in the IANA database", "crew", crew)
	}
	return fields
}

// Start opens a discussion and returns its conversation id. timeZone is the asker's IANA zone;
// one that is not in the database is dropped, so the gateway never sees it.
func (g *Gateway) Start(ctx context.Context, namespace, crew, question, timeZone string) (string, error) {
	body, err := json.Marshal(startFields(crew, question, timeZone))
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	base, err := g.crewURL(ctx, namespace, crew)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if err := presentCredential(req, namespace, crew); err != nil {
		return "", err
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("crew %s/%s gateway unreachable: %w", namespace, crew, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("crew %s/%s gateway refused the question: %s %s",
			namespace, crew, resp.Status, strings.TrimSpace(string(msg)))
	}
	var out struct {
		ConversationID string `json:"conversationId"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.ConversationID == "" {
		return "", fmt.Errorf("crew %s/%s gateway returned no conversation id", namespace, crew)
	}
	return out.ConversationID, nil
}

// Follow reads the discussion's event stream and hands each event to onEvent until
// the stream ends, ctx is done, or onEvent returns false. The caller's token comes in
// credential (nil for none) and is taken from it to open the stream, so nothing in the
// follower holds it once the stream is open.
func (g *Gateway) Follow(
	ctx context.Context, namespace, crew, conversation string, credential *handoff, onEvent func(Event) bool,
) error {
	base, err := g.crewURL(ctx, namespace, crew)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/"+conversation+"/stream", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	if token := credential.take(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("crew %s/%s stream unreachable: %w", namespace, crew, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("crew %s/%s stream refused: %s", namespace, crew, resp.Status)
	}
	return readEvents(resp.Body, onEvent)
}

// readEvents decodes each data payload of the stream and hands it to onEvent.
func readEvents(r io.Reader, onEvent func(Event) bool) error {
	return sse.Data(r, func(data string) bool {
		var ev Event
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			return true // a malformed line is the gateway's problem, not the ticket's
		}
		return onEvent(ev)
	})
}

// presentCredential sends the credential for the crew's gateway, when the request's context
// has one: the caller's bearer token, or the assertion of a person the door signed in.
func presentCredential(req *http.Request, namespace, crew string) error {
	token, err := credentialFor(req.Context(), namespace, crew)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return nil
}

// NeedsAccounts reads the conversation's state and returns the connected accounts a tool call
// of its latest turn was refused for, which the crew's gateway puts on the turn. The call is
// made as the asking person, so the gateway's owner check applies.
func (g *Gateway) NeedsAccounts(ctx context.Context, namespace, crew, conversation string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	base, err := g.crewURL(ctx, namespace, crew)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/"+conversation+"/state", nil)
	if err != nil {
		return nil, err
	}
	if err := presentCredential(req, namespace, crew); err != nil {
		return nil, err
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("crew %s/%s gateway unreachable: %w", namespace, crew, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("crew %s/%s gateway refused the state: %s", namespace, crew, resp.Status)
	}
	var state struct {
		Turns []struct {
			ThreadID      string   `json:"threadId"`
			NeedsAccounts []string `json:"needsAccounts"`
		} `json:"turns"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&state); err != nil {
		return nil, fmt.Errorf("crew %s/%s gateway sent a state that cannot be read", namespace, crew)
	}
	for i := len(state.Turns) - 1; i >= 0; i-- {
		if state.Turns[i].ThreadID != "" {
			return state.Turns[i].NeedsAccounts, nil
		}
	}
	return nil, nil
}
