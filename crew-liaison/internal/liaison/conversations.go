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

// ListConversations lists the caller's conversations. Each namespace is read from its Moot's door,
// once, across all its crews. The door lists only the caller's own conversations.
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

// askedNamespace is a namespace the caller may ask, through its Moot's door.
type askedNamespace struct {
	name  string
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
			ns = &askedNamespace{name: c.Namespace}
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
	return s.gateway.MootConversations(ctx, ns.name, limit)
}
