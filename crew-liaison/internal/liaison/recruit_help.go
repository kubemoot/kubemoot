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

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

const (
	// recruitAskRoute is the door's route for a crew's request for help.
	recruitAskRoute = "/api/v1/recruitments/request"
	// recruitWaitSafetyNet bounds the wait for a final state; the door's own safety net ends first.
	recruitWaitSafetyNet = 20 * time.Minute

	kindSeat   = "seat"
	kindCrew   = "subcrew"
	scopeAgent = "agent"
	scopeCrew  = "crew"
)

// RequestHelpInput is what a crew's agent gives the request_help tool.
type RequestHelpInput struct {
	Kind       string   `json:"kind" jsonschema:"seat to bring agents to your crew's table, or subcrew for an independent crew that knows nothing of your discussion"`
	Namespace  string   `json:"namespace" jsonschema:"the namespace your crew is in"`
	Templates  []string `json:"templates,omitempty" jsonschema:"for a seat, one to four template agents to copy, by name"`
	Definition string   `json:"definition,omitempty" jsonschema:"for a subcrew, the crew definition to form it from, by name"`
	Purpose    string   `json:"purpose" jsonschema:"one sentence on what the help is for; not the question and not the brief"`
	Memory     string   `json:"memory,omitempty" jsonschema:"for a subcrew, moot (the default) or crew-only"`
}

// RequestHelpOutput is the final state of the request: Ready, Refused or Failed, with the reason.
type RequestHelpOutput struct {
	Outcome   string   `json:"outcome"`
	RequestID string   `json:"requestId,omitempty"`
	Reason    string   `json:"reason,omitempty"`
	Crew      string   `json:"crew,omitempty"`
	Agents    []string `json:"agents,omitempty"`
	Hint      string   `json:"hint,omitempty"`
}

// Hints for each end of a request.
const (
	hintHelpSeat = "The seat is at your crew's table. Ask it a question that names its domain, and weigh what it says as evidence."
	hintHelpCrew = "The sub-crew is Ready and knows nothing of your discussion. Ask it with ask_crew, giving it only what it needs, " +
		"and weigh its answer as evidence."
	hintHelpNone = "No help came. Answer with what the table has, and say what the help could not add."
)

// RequestHelp asks for help from outside the caller's crew through the Moot's door. The door verifies the token,
// takes the crew from it and the person from the conversation, and publishes the request; the operator admits
// it. The call returns when the request reaches a final state.
func (s *Service) RequestHelp(
	ctx context.Context, req *mcp.CallToolRequest, in RequestHelpInput,
) (*mcp.CallToolResult, RequestHelpOutput, error) {
	thread, conversation := metaString(req, metaThreadID), metaString(req, metaConversationID)
	scope, refusal := helpScope(in, thread, conversation)
	switch {
	case refusal != "":
		return toolError(refusal), RequestHelpOutput{}, nil
	case !sameMoot(ctx, in.Namespace):
		return toolError("a crew may ask for help only in its own namespace"), RequestHelpOutput{}, nil
	case s.gateway == nil:
		return toolError("requests for help are not set up here"), RequestHelpOutput{}, nil
	}
	answer, err := s.gateway.RequestHelp(ctx, in.Namespace, bus.RecruitAskRequest{
		Scope: scope, Templates: in.Templates, Definition: strings.TrimSpace(in.Definition),
		Purpose: strings.TrimSpace(in.Purpose), Memory: in.Memory, ThreadID: thread, ConversationID: conversation})
	if err != nil {
		return toolError(err.Error()), RequestHelpOutput{}, nil
	}
	out := RequestHelpOutput{Outcome: answer.Outcome, RequestID: answer.RequestID, Reason: answer.Reason,
		Crew: answer.Crew, Agents: answer.Agents, Hint: hintHelpNone}
	if answer.Outcome == "Ready" {
		out.Hint = hintHelpSeat
		if scope == scopeCrew {
			out.Hint = hintHelpCrew
		}
	}
	return nil, out, nil
}

// helpScope is the request's scope on the bus, or why the call cannot be made.
func helpScope(in RequestHelpInput, thread, conversation string) (string, string) {
	switch {
	case strings.TrimSpace(in.Purpose) == "":
		return "", "purpose is required"
	case strings.TrimSpace(in.Namespace) == "":
		return "", "namespace is required"
	case thread == "":
		return "", "this call has no thread: " + onlyInsideHelp
	case conversation == "":
		return "", "this call has no conversation: " + onlyInsideHelp
	}
	switch in.Kind {
	case kindSeat:
		return scopeAgent, ""
	case kindCrew:
		return scopeCrew, ""
	}
	return "", "kind is seat or subcrew"
}

// onlyInsideHelp ends the refusal of a call made outside a crew's discussion.
const onlyInsideHelp = "request_help works only from inside a crew's discussion"

// RequestHelp posts the request to the door of the namespace's Moot with the caller's own token and waits for its
// final state. The door answers 200 with the state, and 403 with a refusal of the same shape; any other answer is an error.
func (g *Gateway) RequestHelp(ctx context.Context, namespace string, body bus.RecruitAskRequest) (bus.RecruitAskResponse, error) {
	var out bus.RecruitAskResponse
	door, err := g.doorOf(ctx, namespace)
	if err != nil {
		return out, err
	}
	token := credentialFrom(ctx)
	if token == "" {
		return out, fmt.Errorf("the call carries no credential of the calling crew")
	}
	data, err := json.Marshal(body)
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, recruitWaitSafetyNet)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, door+recruitAskRoute, bytes.NewReader(data))
	if err != nil {
		return out, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.client.Do(req)
	if err != nil {
		return out, fmt.Errorf("the door of namespace %s is unreachable: %w", namespace, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxDoorReply))
	if err := json.Unmarshal(raw, &out); err != nil || out.Outcome == "" {
		return bus.RecruitAskResponse{}, fmt.Errorf("the door of namespace %s answered %s: %s", namespace, resp.Status, strings.TrimSpace(string(raw)))
	}
	return out, nil
}
