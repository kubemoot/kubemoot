package liaison

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

var log = logf.Log.WithName("liaison")

// Waits are capped below the tool-call timeout of common MCP clients (Claude Code
// times a call out at sixty seconds by default), so a call always returns its ticket.
// The follower's own deadline is generous: discussions are minutes long on real
// hardware.
const (
	maxWait        = 45 * time.Second
	defaultWait    = maxWait
	followDeadline = 30 * time.Minute
)

// The hint every pending result carries: the YDY ("Ya Done Yet?") pattern in one line.
const hintPending = "The crew is still deliberating; discussions take one to several minutes. " +
	"Call get_answer with this ticket; each call waits up to 45 seconds " +
	"and returns the answer as soon as it exists. " +
	"Keep calling until status is \"answered\" or \"failed\". " +
	"Do not ask again; if you must, pass this ticket in ask's ticket argument to rejoin it."

// Service implements the liaison's tools over a crew lister, a gateway client, and a
// ticket store. It fronts every crew the lister returns.
type Service struct {
	crews    Lister
	gateway  *Gateway
	tickets  *Store
	exporter *Exporter
	accounts Accounts
	ready    func() bool
	title    string
	sealer   StateSealer
	inflight chan struct{}
	now      func() time.Time
}

// NewService wires the tools. maxInflight bounds concurrent discussions, because every
// question spends GPU time.
func NewService(crews Lister, gateway *Gateway, tickets *Store, maxInflight int) *Service {
	if maxInflight < 1 {
		maxInflight = 1
	}
	return &Service{
		crews:    crews,
		gateway:  gateway,
		tickets:  tickets,
		inflight: make(chan struct{}, maxInflight),
		now:      time.Now,
	}
}

// WithExporter lets the service export conversations through exporter, and returns it.
func (s *Service) WithExporter(exporter *Exporter) *Service {
	s.exporter = exporter
	return s
}

// WithDisplayName sets the name a chat app shows for this install's door (the MCP server's
// title), and returns the service. Empty keeps the default.
func (s *Service) WithDisplayName(name string) *Service {
	s.title = strings.TrimSpace(name)
	return s
}

// WithReady sets the check the readiness route makes besides answering: a liaison whose state
// connection is down is not ready, so no traffic is sent to a replica that cannot keep what a request
// needs. Nil, the default, is always ready.
func (s *Service) WithReady(ready func() bool) *Service {
	s.ready = ready
	return s
}

// isReady reports whether the service can serve now.
func (s *Service) isReady() bool { return s.ready == nil || s.ready() }

// displayName is the configured title, or the default.
func (s *Service) displayName() string {
	if s.title == "" {
		return DefaultDisplayName
	}
	return s.title
}

// ListCrewsInput has no fields; the tool takes no arguments.
type ListCrewsInput struct{}

// ListCrewsOutput names the crews a client may ask.
type ListCrewsOutput struct {
	Crews []Crew `json:"crews"`
	// Unavailable names the namespaces whose Moot could not be asked for its crews; their crews
	// are missing from the list, not known to be absent.
	Unavailable []string `json:"unavailable,omitempty"`
}

// Names of the input properties whose descriptions inputSchema sets.
const (
	argNamespace   = "namespace"
	argWaitSeconds = "waitSeconds"
	argTicket      = "ticket"
	argTimeZone    = "timeZone"
)

// Argument descriptions too long for a struct tag line; inputSchema sets them on
// the emitted schema.
const (
	namespaceDesc = "namespace of the crew, needed only when the name is not unique"
	askTicketDesc = "on a retry, the ticket an earlier ask returned for this same question; " +
		"it rejoins that discussion instead of starting another"
	askTimeZoneDesc = "the asker's IANA time zone, such as America/New_York; the crew answers with the " +
		"asker's date in it. Without one, or with a name that is not an IANA zone, the crew uses its default zone"
	askWaitDesc = "seconds to wait for the answer before returning the ticket; default and maximum 45, " +
		"0 returns the ticket at once"
	getAnswerWaitDesc = "seconds to wait for the answer before reporting pending; default and maximum 45, " +
		"0 reports the current state at once"
)

// AskInput is a question for one crew. Namespace, WaitSeconds and Ticket take their
// descriptions from askInputSchema.
type AskInput struct {
	Crew        string `json:"crew" jsonschema:"name of the crew to ask; see list_crews"`
	Namespace   string `json:"namespace,omitempty"`
	Question    string `json:"question" jsonschema:"the question, in full; the crew has no memory of earlier questions"`
	WaitSeconds *int   `json:"waitSeconds,omitempty"`
	Ticket      string `json:"ticket,omitempty"`
	TimeZone    string `json:"timeZone,omitempty"`
}

// AskOutput is a ticket, and the answer when it arrived within the wait.
type AskOutput struct {
	TicketView
	Hint string `json:"hint,omitempty"`
	// Connections lists the accounts to connect when the status is needs_connection.
	Connections []ConnectionView `json:"connections,omitempty"`
}

// GetAnswerInput names a ticket from ask. WaitSeconds takes its description from
// getAnswerInputSchema.
type GetAnswerInput struct {
	Ticket      string `json:"ticket" jsonschema:"the ticket returned by ask"`
	WaitSeconds *int   `json:"waitSeconds,omitempty"`
}

// askInputSchema is the ask tool's input schema.
func askInputSchema() *jsonschema.Schema {
	return inputSchema[AskInput](map[string]string{
		argNamespace: namespaceDesc, argWaitSeconds: askWaitDesc, argTicket: askTicketDesc, argTimeZone: askTimeZoneDesc,
	})
}

// getAnswerInputSchema is the get_answer tool's input schema.
func getAnswerInputSchema() *jsonschema.Schema {
	return inputSchema[GetAnswerInput](map[string]string{argWaitSeconds: getAnswerWaitDesc})
}

// inputSchema infers T's JSON schema and sets the description of each named
// property. It panics on a type the schema cannot be inferred for, or on a name
// that is not a property, both programming errors caught at server start.
func inputSchema[T any](descriptions map[string]string) *jsonschema.Schema {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		panic(fmt.Sprintf("input schema: %v", err))
	}
	for name, description := range descriptions {
		prop, ok := schema.Properties[name]
		if !ok {
			panic(fmt.Sprintf("input schema: no property %q", name))
		}
		prop.Description = description
	}
	return schema
}

// GetAnswerOutput is the ticket's current state, with the answer once it exists.
type GetAnswerOutput struct {
	TicketView
	Hint string `json:"hint,omitempty"`
	// Connections lists the accounts to connect when the crew's tool calls were refused for them,
	// each with a link the liaison made; the crew's answer is unchanged.
	Connections []ConnectionView `json:"connections,omitempty"`
}

// ListCrews returns the crews the caller may ask, each with its Moot and namespace.
func (s *Service) ListCrews(
	ctx context.Context, _ *mcp.CallToolRequest, _ ListCrewsInput,
) (*mcp.CallToolResult, ListCrewsOutput, error) {
	listing, err := s.crews.List(ctx, "")
	if err != nil {
		return toolError(err.Error()), ListCrewsOutput{}, nil
	}
	return nil, ListCrewsOutput(listing), nil
}

// Ask starts a discussion (or rejoins the caller's own pending one, named by ticket) and waits
// up to the requested time for the answer before returning the ticket.
func (s *Service) Ask(
	ctx context.Context, req *mcp.CallToolRequest, in AskInput,
) (*mcp.CallToolResult, AskOutput, error) {
	question := strings.TrimSpace(in.Question)
	if question == "" {
		return toolError("question is required"), AskOutput{}, nil
	}
	crew, err := s.findCrew(ctx, in.Crew, in.Namespace)
	if err != nil {
		return toolError(err.Error()), AskOutput{}, nil
	}
	if in.Ticket == "" {
		if res, out := s.preflight(ctx, req, crew, question); res != nil {
			return res, out, nil
		}
	}
	ticket, err := s.startOrRejoin(ctx, crew, question, in.Ticket, in.TimeZone)
	if err != nil {
		return toolError(err.Error()), AskOutput{}, nil
	}
	s.wait(ctx, ticket, waitFor(in.WaitSeconds))
	out := AskOutput{TicketView: ticket.Snapshot(), Hint: hintFor(ticket)}
	if views := s.midway(ctx, ticket); len(views) > 0 {
		out.Connections = views
		return withLinks(out, views), out, nil
	}
	return nil, out, nil
}

// GetAnswer reports a ticket's state, waiting up to the requested time for it to
// settle: the YDY call, as a long poll.
func (s *Service) GetAnswer(
	ctx context.Context, _ *mcp.CallToolRequest, in GetAnswerInput,
) (*mcp.CallToolResult, GetAnswerOutput, error) {
	ticket, ok := s.tickets.Get(strings.TrimSpace(in.Ticket))
	if !ok || !ticket.OwnedBy(ownerOf(ctx)) {
		return toolError("unknown or expired ticket; ask again"), GetAnswerOutput{}, nil
	}
	s.renew(ctx, ticket)
	s.wait(ctx, ticket, waitFor(in.WaitSeconds))
	out := GetAnswerOutput{TicketView: ticket.Snapshot(), Hint: hintFor(ticket)}
	if views := s.midway(ctx, ticket); len(views) > 0 {
		out.Connections = views
		return withLinks(out, views), out, nil
	}
	return nil, out, nil
}

// startOrRejoin reuses the caller's pending ticket when it presents its id with the same
// question, else starts a discussion. A question without a ticket id always starts one.
func (s *Service) startOrRejoin(ctx context.Context, crew Crew, question, ticketID, timeZone string) (*Ticket, error) {
	if ticketID != "" {
		id := strings.TrimSpace(ticketID)
		if ticket, ok := s.tickets.Rejoin(id, crew.Name, crew.Namespace, question, ownerOf(ctx)); ok {
			return ticket, nil
		}
	}
	return s.start(ctx, crew, question, timeZone)
}

// start takes an in-flight slot, opens the discussion, and follows it in the background.
func (s *Service) start(ctx context.Context, crew Crew, question, timeZone string) (*Ticket, error) {
	// One credential, decided once, for the question and the stream: a ticket uses one trust
	// decision, and a person who cannot be asserted fails here, before a slot or a discussion.
	token, err := credentialFor(ctx, crew.Namespace, crew.Name)
	if err != nil {
		return nil, err
	}
	ctx = withPinnedCredential(ctx, identity.HopAudience(crew.Namespace, crew.Name), token)
	select {
	case s.inflight <- struct{}{}:
	default:
		return nil, fmt.Errorf(
			"the liaison is at its limit of %d discussions in flight; try again in a minute", cap(s.inflight))
	}
	conversation, err := s.gateway.Start(ctx, crew.Namespace, crew.Name, question, timeZone)
	if err != nil {
		<-s.inflight
		return nil, err
	}
	ticket := s.tickets.Create(crew.Name, crew.Namespace, conversation, question, ownerOf(ctx))
	s.recordStartCredential(ctx, ticket)
	go s.follow(ticket, newHandoff(token))
	return ticket, nil
}

// follow consumes the discussion stream until the synthesis, then frees the slot.
func (s *Service) follow(ticket *Ticket, credential *handoff) {
	defer func() { <-s.inflight }()
	ctx, cancel := context.WithTimeout(context.Background(), followDeadline)
	defer cancel()
	err := s.gateway.Follow(ctx, ticket.Namespace, ticket.Crew, ticket.Conversation, credential, func(ev Event) bool {
		return s.apply(ticket, ev)
	})
	if err != nil {
		log.Error(err, "discussion stream ended", "ticket", ticket.ID, "crew", ticket.Crew)
		ticket.Fail("the discussion stream ended before a synthesis: "+err.Error(), s.now())
		return
	}
	// Fail is a no-op once the ticket is settled, so a stream that already delivered
	// its synthesis (or its error) is left as it is.
	ticket.Fail("the discussion ended without a synthesis", s.now())
}

// apply folds one stream event into the ticket; false stops the follower.
func (s *Service) apply(ticket *Ticket, ev Event) bool {
	switch ev.Type {
	case EventFinding:
		ticket.Contribution(s.now())
	case EventSynthesis:
		ticket.Answer(ev.Content, s.now())
		return false
	case EventError:
		ticket.Fail(ev.Error, s.now())
		return false
	case EventDone:
		return false
	}
	return true
}

// waitFor turns the optional request field into a bounded duration.
func waitFor(seconds *int) time.Duration {
	if seconds == nil {
		return defaultWait
	}
	d := time.Duration(*seconds) * time.Second
	if d < 0 {
		return 0
	}
	if d > maxWait {
		return maxWait
	}
	return d
}

// wait blocks until the ticket settles, the wait elapses, or the client goes away.
func (s *Service) wait(ctx context.Context, ticket *Ticket, d time.Duration) {
	if d <= 0 {
		return
	}
	select {
	case <-ticket.Done():
	case <-time.After(d):
	case <-ctx.Done():
	}
}

func hintFor(ticket *Ticket) string {
	if ticket.Snapshot().State == StatePending {
		return hintPending
	}
	return ""
}

// toolError is a tool-level failure the model can read and act on, not a protocol error.
func toolError(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
	}
}
