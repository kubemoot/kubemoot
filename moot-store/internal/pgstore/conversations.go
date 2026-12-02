package pgstore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/kubemoot/kubemoot/moot-store/internal/pgstore/db"
	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// Claim wins by inserting; the unique key decides the race.
func (s *Store) Claim(ctx context.Context, id, owner, title string) (store.ClaimResult, error) {
	if err := store.ValidateClaim(id, owner, title); err != nil {
		return store.ClaimResult{}, err
	}
	oh := s.cfg.Hash(owner)
	var res store.ClaimResult
	err := s.tx(ctx, func(q *db.Queries) error {
		now := s.now()
		if err := q.DeleteExpiredConversation(ctx, db.DeleteExpiredConversationParams{ID: id,
			ExpiresAt: &now}); err != nil {
			return err
		}
		n, err := q.InsertConversation(ctx, db.InsertConversationParams{
			ID: id, OwnerHash: oh, Title: title, CreatedAt: now, ExpiresAt: timePtr(s.cfg.ConversationExpiry()),
		})
		if err != nil {
			return err
		}
		if n == 1 {
			res = store.ClaimResult{Won: true, Owned: true}
			return nil
		}
		cur, err := q.ConversationOwnerHash(ctx, id)
		res = store.ClaimResult{Owned: cur == oh}
		return err
	})
	return res, err
}

// AppendTurn adds a turn and slides the conversation's retention window.
func (s *Store) AppendTurn(ctx context.Context, id, owner string, t store.Turn) error {
	if err := store.ValidateID(id); err != nil {
		return err
	}
	if err := store.ValidateTurn(t); err != nil {
		return err
	}
	return s.tx(ctx, func(q *db.Queries) error {
		now := s.now()
		n, err := q.TouchConversation(ctx, db.TouchConversationParams{
			ID: id, OwnerHash: s.cfg.Hash(owner), UpdatedAt: now, ExpiresAt: timePtr(s.cfg.ConversationExpiry()),
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return store.ErrNotFound
		}
		return q.InsertTurn(ctx, db.InsertTurnParams{ConversationID: id, Role: t.Role, Body: t.Text, Crew: t.Crew, At: now})
	})
}

// ListConversations returns the owner's live conversations, newest first.
func (s *Store) ListConversations(ctx context.Context, owner string,
	opts store.ListOptions) ([]store.ConversationSummary, error) {
	if owner == "" {
		return nil, nil
	}
	now := s.now()
	rows, err := s.q.ListLiveConversations(ctx, db.ListLiveConversationsParams{
		OwnerHash: s.cfg.Hash(owner), UpdatedAt: opts.Since, ExpiresAt: &now, Limit: int32(store.ListLimit(opts.Limit)),
	})
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]store.ConversationSummary, len(rows))
	for i, r := range rows {
		out[i] = store.ConversationSummary{ID: r.ID, Title: r.Title, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	}
	return out, nil
}

// GetConversation reads one conversation; a non-owner gets ErrNotFound.
func (s *Store) GetConversation(ctx context.Context, id, owner string) (store.Conversation, error) {
	if err := store.ValidateID(id); err != nil {
		return store.Conversation{}, err
	}
	now := s.now()
	r, err := s.q.GetLiveConversation(ctx, db.GetLiveConversationParams{ID: id, ExpiresAt: &now})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && r.OwnerHash != s.cfg.Hash(owner)) {
		return store.Conversation{}, store.ErrNotFound
	}
	if err != nil {
		return store.Conversation{}, wrap(err)
	}
	turns, err := s.q.ListTurns(ctx, id)
	if err != nil {
		return store.Conversation{}, wrap(err)
	}
	c := store.Conversation{ConversationSummary: store.ConversationSummary{
		ID: r.ID, Title: r.Title, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}}
	for _, t := range turns {
		c.Turns = append(c.Turns, store.Turn{Role: t.Role, Text: t.Body, Crew: t.Crew, At: t.At})
	}
	return c, nil
}
