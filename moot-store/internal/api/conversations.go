package api

import (
	"context"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// conversations registers the gateway's operations. Owners are opaque strings
// the gateway derives from a verified principal; the store keeps only a keyed
// hash of them.
func (h *Handler) conversations() {
	s := h.store
	register(h, endpoint[claimRequest, claimResponse]{
		path: "/v1/conversations/claim", authorize: anyOf[claimRequest](opConversation),
		call: func(ctx context.Context, r *claimRequest) (*claimResponse, error) {
			res, err := s.Claim(ctx, r.ID, r.Owner, r.Title)
			return &claimResponse{Won: res.Won, Owned: res.Owned}, err
		},
	})
	register(h, endpoint[turnRequest, emptyResponse]{
		path: "/v1/conversations/turns", authorize: anyOf[turnRequest](opConversation),
		call: func(ctx context.Context, r *turnRequest) (*emptyResponse, error) {
			return &emptyResponse{}, s.AppendTurn(ctx, r.ID, r.Owner, store.Turn{Role: r.Role, Text: r.Text, Crew: r.Crew})
		},
	})
	register(h, endpoint[listConversationsRequest, listConversationsResponse]{
		path: "/v1/conversations/list", authorize: anyOf[listConversationsRequest](opConversation),
		call: func(ctx context.Context, r *listConversationsRequest) (*listConversationsResponse, error) {
			rows, err := s.ListConversations(ctx, r.Owner, store.ListOptions{Since: r.Since, Limit: r.Limit})
			out := &listConversationsResponse{Conversations: make([]conversationJSON, len(rows))}
			for i, c := range rows {
				out.Conversations[i] = conversationOut(store.Conversation{ConversationSummary: c})
			}
			return out, err
		},
	})
	register(h, endpoint[getConversationRequest, conversationJSON]{
		path: "/v1/conversations/get", authorize: anyOf[getConversationRequest](opConversation),
		call: func(ctx context.Context, r *getConversationRequest) (*conversationJSON, error) {
			c, err := s.GetConversation(ctx, r.ID, r.Owner)
			out := conversationOut(c)
			return &out, err
		},
	})
}

func conversationOut(c store.Conversation) conversationJSON {
	out := conversationJSON{ID: c.ID, Title: c.Title, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt}
	for _, t := range c.Turns {
		out.Turns = append(out.Turns, turnJSON{Role: t.Role, Text: t.Text, Crew: t.Crew, At: t.At})
	}
	return out
}
