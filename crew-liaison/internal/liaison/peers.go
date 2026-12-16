package liaison

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

const (
	// peerAskRoute is the door's route for a call between crews.
	peerAskRoute = "/api/v1/peers/ask"
	// metaThreadID is the key a crew's agent runtime sends the thread of the turn under, in the tool call's
	// _meta. The thread is never taken from the arguments, which the model writes.
	metaThreadID = "threadId"
	// metaConversationID is the conversation of the turn, set the same way. The door refuses a thread that is not in it.
	metaConversationID = "conversationId"
)

// AskCrewInput is what a crew's agent gives the ask_crew tool.
type AskCrewInput struct {
	Crew      string `json:"crew" jsonschema:"the crew to ask; one your crew may call"`
	Namespace string `json:"namespace" jsonschema:"the namespace both crews are in"`
	Question  string `json:"question" jsonschema:"the question in full; that crew has no memory of earlier ones"`
}

// AskCrewOutput is the door's answer to the call: whether it was admitted. The crew's own answer, or why
// there is none, arrives as a peer_answer message in your thread.
type AskCrewOutput struct {
	Outcome   string `json:"outcome"`
	RequestID string `json:"requestId,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Hint      string `json:"hint,omitempty"`
}

// Hints for a call the door admitted and for one it did not.
const (
	hintPeerAccepted = "The call is made. The answer arrives as a peer_answer message in your thread: weigh it as " +
		"evidence from another crew, and say what you could not verify."
	hintPeerRefused = "The call was not made. Answer with what you have, and say what the other crew could not add."
)

// AskCrew calls another crew of the caller's Moot through the Moot's door. The call carries the presented
// token of the calling crew's agents, which the door verifies for itself: this tool decides nothing about
// who may call whom.
func (s *Service) AskCrew(
	ctx context.Context, req *mcp.CallToolRequest, in AskCrewInput,
) (*mcp.CallToolResult, AskCrewOutput, error) {
	question := strings.TrimSpace(in.Question)
	thread := metaString(req, metaThreadID)
	conversation := metaString(req, metaConversationID)
	switch {
	case question == "":
		return toolError("question is required"), AskCrewOutput{}, nil
	case strings.TrimSpace(in.Crew) == "" || strings.TrimSpace(in.Namespace) == "":
		return toolError("crew and namespace are required"), AskCrewOutput{}, nil
	case thread == "":
		return toolError("this call has no thread: " + onlyInsideDiscussion), AskCrewOutput{}, nil
	case conversation == "":
		return toolError("this call has no conversation: " + onlyInsideDiscussion), AskCrewOutput{}, nil
	case !sameMoot(ctx, in.Namespace):
		return toolError("a crew may call only crews of its own namespace"), AskCrewOutput{}, nil
	case s.gateway == nil:
		return toolError("calls between crews are not set up here"), AskCrewOutput{}, nil
	}
	answer, err := s.gateway.PeerAsk(ctx, in.Namespace, bus.PeerAskRequest{
		Callee: strings.TrimSpace(in.Crew), Question: question, ThreadID: thread, ConversationID: conversation})
	if err != nil {
		return toolError(err.Error()), AskCrewOutput{}, nil
	}
	out := AskCrewOutput{Outcome: string(answer.Outcome), RequestID: answer.RequestID, Reason: answer.Reason}
	if answer.Outcome == bus.PeerAskResponseOutcomeAccepted {
		out.Hint = hintPeerAccepted
		return nil, out, nil
	}
	out.Hint = hintPeerRefused
	return nil, out, nil
}

// onlyInsideDiscussion ends the refusal of a call made outside a crew's discussion.
const onlyInsideDiscussion = "ask_crew works only from inside a crew's discussion"

// metaString reads a string from the tool call's _meta.
func metaString(req *mcp.CallToolRequest, key string) string {
	if req == nil || req.Params == nil {
		return ""
	}
	v, _ := req.Params.GetMeta()[key].(string)
	return strings.TrimSpace(v)
}

// PeerAsk posts the call to the door of the namespace's Moot with the caller's own token. The door answers
// 202 for a call it made and 403 or 503 with the same body for one it did not; any other answer is an error.
func (g *Gateway) PeerAsk(ctx context.Context, namespace string, body bus.PeerAskRequest) (bus.PeerAskResponse, error) {
	var out bus.PeerAskResponse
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
	ctx, cancel := context.WithTimeout(ctx, doorCallTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, door+peerAskRoute, bytes.NewReader(data))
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
		return bus.PeerAskResponse{}, fmt.Errorf("the door of namespace %s answered %s", namespace, resp.Status)
	}
	return out, nil
}

// sameMoot is whether the call may go to the namespace: a crew's call carries a token bound to one namespace's door,
// and goes there only. A caller that is not a crew (a person's own client) is not limited here.
func sameMoot(ctx context.Context, namespace string) bool {
	ns := peerNamespaceFrom(ctx)
	return ns == "" || ns == strings.TrimSpace(namespace)
}
