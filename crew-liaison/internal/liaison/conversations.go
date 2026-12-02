package liaison

import (
	"context"
	"fmt"
	"sort"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ListConversationsInput narrows the list to one namespace and bounds it.
type ListConversationsInput struct {
	Namespace string `json:"namespace,omitempty" jsonschema:"only this namespace's conversations; default all you can ask"`
	Limit     *int   `json:"limit,omitempty" jsonschema:"at most this many from each namespace, newest first"`
}

// ListConversationsOutput is the caller's own conversations, newest first.
type ListConversationsOutput struct {
	Conversations []ConversationView `json:"conversations"`
	// Unavailable names the namespaces whose conversations could not be read, with why.
	Unavailable []string `json:"unavailable,omitempty"`
}

// ListConversations lists the caller's conversations. A namespace with a Moot is read from the
// Moot's door, once, across all its crews; a namespace with no Moot is read from each crew's own
// gateway. Each gateway lists only the caller's own conversations.
func (s *Service) ListConversations(
	ctx context.Context, _ *mcp.CallToolRequest, in ListConversationsInput,
) (*mcp.CallToolResult, ListConversationsOutput, error) {
	listing, err := s.crews.List(ctx, in.Namespace)
	if err != nil {
		return toolError(err.Error()), ListConversationsOutput{}, nil
	}
	limit := 0
	if in.Limit != nil {
		limit = *in.Limit
	}
	out := ListConversationsOutput{Conversations: []ConversationView{}, Unavailable: listing.Unavailable}
	for _, ns := range namespacesOf(listing.Crews, in.Namespace) {
		views, err := s.namespaceConversations(ctx, ns, limit)
		if err != nil {
			out.Unavailable = append(out.Unavailable, fmt.Sprintf("%s: %s", ns.name, err))
			continue
		}
		out.Conversations = append(out.Conversations, views...)
	}
	sort.SliceStable(out.Conversations, func(i, j int) bool {
		return out.Conversations[i].LastTurnAt > out.Conversations[j].LastTurnAt
	})
	return nil, out, nil
}

// askedNamespace is a namespace the caller may ask: through its Moot's door, or crew by crew.
type askedNamespace struct {
	name  string
	moot  bool
	crews []string
}

// namespacesOf groups the listed crews by namespace, optionally only one, in name order.
func namespacesOf(crews []Crew, only string) []askedNamespace {
	byName := map[string]*askedNamespace{}
	var order []string
	for _, c := range crews {
		if only != "" && c.Namespace != only {
			continue
		}
		ns, ok := byName[c.Namespace]
		if !ok {
			ns = &askedNamespace{name: c.Namespace, moot: c.Moot != ""}
			byName[c.Namespace] = ns
			order = append(order, c.Namespace)
		}
		ns.crews = append(ns.crews, c.Name)
	}
	sort.Strings(order)
	out := make([]askedNamespace, 0, len(order))
	for _, name := range order {
		out = append(out, *byName[name])
	}
	return out
}

func (s *Service) namespaceConversations(
	ctx context.Context, ns askedNamespace, limit int,
) ([]ConversationView, error) {
	if ns.moot {
		return s.gateway.MootConversations(ctx, ns.name, limit)
	}
	var out []ConversationView
	for _, crew := range ns.crews {
		views, err := s.gateway.CrewConversations(ctx, ns.name, crew, limit)
		if err != nil {
			return nil, err
		}
		out = append(out, views...)
	}
	return out, nil
}
