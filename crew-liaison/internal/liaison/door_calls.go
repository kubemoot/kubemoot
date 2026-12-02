package liaison

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

const (
	doorCallTimeout = 5 * time.Second
	maxDoorReply    = 1 << 20
)

// doorCrewList is the door's answer to GET /api/v1/crews.
type doorCrewList struct {
	Crews []struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		Ready       bool   `json:"ready"`
	} `json:"crews"`
}

// MootCrews lists the crews of namespace's Moot that the caller may ask, from the Moot's door.
// The door lists a crew only when an ask of it would be allowed, so the answer shows no more than
// the caller may use.
func (g *Gateway) MootCrews(ctx context.Context, namespace string) ([]Crew, error) {
	var list doorCrewList
	if err := g.getMoot(ctx, namespace, "/api/v1/crews", nil, &list); err != nil {
		return nil, err
	}
	out := make([]Crew, 0, len(list.Crews))
	for _, c := range list.Crews {
		out = append(out, Crew{
			Name: c.Name, Namespace: namespace, Moot: mootName, Description: c.Description, Ready: c.Ready,
		})
	}
	return out, nil
}

// ConversationView is one of the caller's conversations: when it began, how many turns it has,
// and which crews answered them.
type ConversationView struct {
	Namespace      string   `json:"namespace"`
	ConversationID string   `json:"conversationId"`
	Question       string   `json:"question,omitempty"`
	StartedAt      string   `json:"startedAt"`
	LastTurnAt     string   `json:"lastTurnAt"`
	Turns          int64    `json:"turns"`
	Crews          []string `json:"crews,omitempty"`
}

// MootConversations lists the caller's conversations in namespace's Moot, newest first, across
// its crews. A conversation belongs to the Moot, so it appears once with every crew that answered.
func (g *Gateway) MootConversations(ctx context.Context, namespace string, limit int) ([]ConversationView, error) {
	var list bus.ConversationList
	if err := g.getMoot(ctx, namespace, "/api/v1/conversations", limitQuery(limit), &list); err != nil {
		return nil, err
	}
	return viewsOf(namespace, "", list.Conversations), nil
}

// CrewConversations lists the caller's conversations with one crew that has its own gateway
// (a namespace with no Moot), newest first.
func (g *Gateway) CrewConversations(
	ctx context.Context, namespace, crew string, limit int,
) ([]ConversationView, error) {
	base, err := g.crewURL(ctx, namespace, crew)
	if err != nil {
		return nil, err
	}
	token, err := credentialFor(ctx, namespace, crew)
	if err != nil {
		return nil, err
	}
	var list bus.ConversationList
	what := fmt.Sprintf("crew %s/%s", namespace, crew)
	if err := g.getJSON(ctx, base, limitQuery(limit), token, &list, what); err != nil {
		return nil, err
	}
	return viewsOf(namespace, crew, list.Conversations), nil
}

func viewsOf(namespace, crew string, in []bus.ConversationSummary) []ConversationView {
	out := make([]ConversationView, 0, len(in))
	for _, c := range in {
		crews := c.Crews
		if len(crews) == 0 && crew != "" {
			crews = []string{crew}
		}
		out = append(out, ConversationView{
			Namespace: namespace, ConversationID: c.ConversationID, Question: c.Question,
			StartedAt: c.StartedAt, LastTurnAt: c.LastTurnAt, Turns: c.Turns, Crews: crews,
		})
	}
	return out
}

func limitQuery(limit int) url.Values {
	if limit < 1 {
		return nil
	}
	return url.Values{"limit": {strconv.Itoa(limit)}}
}

// getMoot reads a route of the namespace's door that names no crew, presenting the caller as the
// door's own audience. A namespace with no Moot has no such route and is an error.
func (g *Gateway) getMoot(ctx context.Context, namespace, route string, query url.Values, into any) error {
	door, err := g.doorOf(ctx, namespace)
	if err != nil {
		return err
	}
	if door == "" {
		return fmt.Errorf("namespace %s has no Moot", namespace)
	}
	token, err := credentialForMoot(ctx, namespace)
	if err != nil {
		return err
	}
	return g.getJSON(ctx, door+route, query, token, into, "the door of namespace "+namespace)
}

// getJSON reads one JSON answer with the bearer token, when there is one. A failure names what was
// asked: the door of a namespace, or a crew's gateway.
func (g *Gateway) getJSON(
	ctx context.Context, endpoint string, query url.Values, token string, into any, what string,
) error {
	if err := g.readJSON(ctx, endpoint, query, token, into); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

func (g *Gateway) readJSON(ctx context.Context, endpoint string, query url.Values, token string, into any) error {
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	ctx, cancel := context.WithTimeout(ctx, doorCallTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("unreachable: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return fmt.Errorf("refused: %s %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxDoorReply)).Decode(into); err != nil {
		return fmt.Errorf("sent an answer that cannot be read: %w", err)
	}
	return nil
}
