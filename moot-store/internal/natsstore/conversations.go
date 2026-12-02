package natsstore

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

type convRec struct {
	ID        string    `json:"id"`
	OwnerHash string    `json:"owner"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"created"`
	UpdatedAt time.Time `json:"updated"`
	ExpiresAt time.Time `json:"expires"` // zero: never
}

type turnMsg struct {
	Role string    `json:"role"`
	Text string    `json:"text"`
	Crew string    `json:"crew,omitempty"`
	At   time.Time `json:"at"`
}

func convKey(id string) string                { return "conv." + tok(id) }
func ownKey(ownerHash, id string) string      { return "own." + ownerHash + "." + tok(id) }
func (s *Store) turnSubject(id string) string { return s.opt.Prefix + ".turns." + tok(id) }

func summary(r convRec) store.ConversationSummary {
	return store.ConversationSummary{ID: r.ID, Title: r.Title, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

// Claim makes owner the owner if the id is free or its owner record expired.
// The owner index entry is written first: a crash between the two writes leaves
// a stray index entry (Sweep removes it), never a conversation that erasure by
// person cannot find.
func (s *Store) Claim(ctx context.Context, id, owner, title string) (store.ClaimResult, error) {
	if err := store.ValidateClaim(id, owner, title); err != nil {
		return store.ClaimResult{}, err
	}
	oh := s.cfg.Hash(owner)
	if err := s.putOwnerIndex(ctx, oh, id); err != nil {
		return store.ClaimResult{}, err
	}
	for i := 0; i < maxCASAttempts; i++ {
		now := s.now()
		rec := convRec{ID: id, OwnerHash: oh, Title: title, CreatedAt: now, UpdatedAt: now,
			ExpiresAt: s.cfg.ConversationExpiry()}
		res, retry, err := s.tryClaim(ctx, rec)
		if err != nil || !retry {
			return res, err
		}
	}
	return store.ClaimResult{}, errContention
}

// tryClaim makes one attempt; retry is true when the race moved under it.
func (s *Store) tryClaim(ctx context.Context, rec convRec) (res store.ClaimResult, retry bool, err error) {
	b, err := json.Marshal(rec)
	if err != nil {
		return res, false, err
	}
	if _, err = s.conv.Create(ctx, convKey(rec.ID), b); err == nil {
		return store.ClaimResult{Won: true, Owned: true}, false, nil
	}
	if !errors.Is(err, jetstream.ErrKeyExists) {
		return res, false, wrap(err)
	}
	cur, rev, err := getJSON[convRec](ctx, s.conv, convKey(rec.ID))
	if errors.Is(err, store.ErrNotFound) {
		return res, true, nil
	}
	if err != nil {
		return res, false, err
	}
	if !expired(cur.ExpiresAt, rec.CreatedAt) {
		return s.lostClaim(ctx, rec, cur)
	}
	// An expired owner record does not block a new claim: replace it by compare-and-set.
	// The old turns go first, so the new owner can never read them, and a failure to
	// remove them leaves the old record in place and the claim refused.
	if err := s.dropTurns(ctx, cur.ID); err != nil {
		return res, false, err
	}
	if _, err := s.conv.Update(ctx, convKey(rec.ID), b, rev); err != nil {
		return res, true, nil
	}
	if cur.OwnerHash != rec.OwnerHash {
		_ = purge(ctx, s.conv, ownKey(cur.OwnerHash, cur.ID))
	}
	return store.ClaimResult{Won: true, Owned: true}, false, nil
}

// lostClaim answers a claimant that found a live record. A different owner's
// claim leaves no index entry behind.
func (s *Store) lostClaim(ctx context.Context, rec, cur convRec) (store.ClaimResult, bool, error) {
	if cur.OwnerHash == rec.OwnerHash {
		return store.ClaimResult{Owned: true}, false, nil
	}
	return store.ClaimResult{}, false, purge(ctx, s.conv, ownKey(rec.OwnerHash, rec.ID))
}

func (s *Store) putOwnerIndex(ctx context.Context, ownerHash, id string) error {
	_, err := s.conv.Put(ctx, ownKey(ownerHash, id), []byte("1"))
	return wrap(err)
}

func (s *Store) dropTurns(ctx context.Context, id string) error {
	return wrap(s.turns.Purge(ctx, jetstream.WithPurgeSubject(s.turnSubject(id))))
}

func (s *Store) owned(ctx context.Context, id, owner string) (convRec, error) {
	r, _, err := getJSON[convRec](ctx, s.conv, convKey(id))
	if err != nil {
		return r, err
	}
	if r.OwnerHash != s.cfg.Hash(owner) || expired(r.ExpiresAt, s.now()) {
		return r, store.ErrNotFound
	}
	return r, nil
}

// AppendTurn publishes the turn to the conversation's subject and slides the
// record's window.
func (s *Store) AppendTurn(ctx context.Context, id, owner string, t store.Turn) error {
	if err := store.ValidateID(id); err != nil {
		return err
	}
	if err := store.ValidateTurn(t); err != nil {
		return err
	}
	if _, err := s.owned(ctx, id, owner); err != nil {
		return err
	}
	now := s.now()
	b, err := json.Marshal(turnMsg{Role: t.Role, Text: t.Text, Crew: t.Crew, At: now})
	if err != nil {
		return err
	}
	if _, err := s.js.Publish(ctx, s.turnSubject(id), b); err != nil {
		return wrap(err)
	}
	return updateJSON(ctx, s.conv, convKey(id), func(r *convRec) bool {
		if now.After(r.UpdatedAt) {
			r.UpdatedAt = now
		}
		r.ExpiresAt = s.cfg.ConversationExpiry()
		return true
	})
}

// ListConversations reads the owner's index entries and sorts them here:
// KV has no ordering, no range and no limit.
func (s *Store) ListConversations(ctx context.Context, owner string,
	opts store.ListOptions) ([]store.ConversationSummary, error) {
	if owner == "" {
		return nil, nil
	}
	oh := s.cfg.Hash(owner)
	keys, err := listKeys(ctx, s.conv, "own."+oh+".>")
	if err != nil {
		return nil, err
	}
	now := s.now()
	var out []store.ConversationSummary
	for _, k := range keys {
		r, err := s.liveOwned(ctx, k, oh, now)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !r.UpdatedAt.Before(opts.Since) {
			out = append(out, summary(r))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	if n := store.ListLimit(opts.Limit); len(out) > n {
		out = out[:n]
	}
	return out, nil
}

// liveOwned resolves an owner index key to its record, if the record is live
// and the owner's. A stray index entry resolves to ErrNotFound.
func (s *Store) liveOwned(ctx context.Context, ownKeyName, ownerHash string, now time.Time) (convRec, error) {
	id := ownKeyName[len("own."+ownerHash+"."):]
	r, _, err := getJSON[convRec](ctx, s.conv, "conv."+id)
	if err != nil {
		return r, err
	}
	if r.OwnerHash != ownerHash || expired(r.ExpiresAt, now) {
		return r, store.ErrNotFound
	}
	return r, nil
}

// GetConversation reads the record and replays its subject.
func (s *Store) GetConversation(ctx context.Context, id, owner string) (store.Conversation, error) {
	if err := store.ValidateID(id); err != nil {
		return store.Conversation{}, err
	}
	r, err := s.owned(ctx, id, owner)
	if err != nil {
		return store.Conversation{}, err
	}
	msgs, err := readSubject(ctx, s.turns, s.turnSubject(id))
	if err != nil {
		return store.Conversation{}, err
	}
	c := store.Conversation{ConversationSummary: summary(r)}
	for _, m := range msgs {
		var tm turnMsg
		if err := json.Unmarshal(m.Data, &tm); err != nil {
			return c, err
		}
		c.Turns = append(c.Turns, store.Turn{Role: tm.Role, Text: tm.Text, Crew: tm.Crew, At: tm.At})
	}
	return c, nil
}
