package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	pgvector "github.com/pgvector/pgvector-go"

	"github.com/kubemoot/kubemoot/moot-store/internal/pgstore/db"
	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// mootRef is the scope_ref of the Moot's one scope.
const mootRef = "-"

type dbScope struct{ scope, ref string }

func (s *Store) scope(ref store.ScopeRef) dbScope {
	switch ref.Scope {
	case store.ScopeCrew:
		return dbScope{"crew", ref.Ref}
	case store.ScopePerson:
		return dbScope{"person", s.cfg.Hash(ref.Ref)}
	case store.ScopeTrial:
		return dbScope{"trial", ref.Ref}
	}
	return dbScope{"moot", mootRef}
}

func vectorOf(v []float32) *pgvector.Vector {
	if v == nil {
		return nil
	}
	pv := pgvector.NewVector(v)
	return &pv
}

func attrsJSON(a map[string]string) ([]byte, error) {
	if len(a) == 0 {
		return []byte("{}"), nil
	}
	return json.Marshal(a)
}

func attrsOf(b []byte) map[string]string {
	var m map[string]string
	if len(b) == 0 || json.Unmarshal(b, &m) != nil || len(m) == 0 {
		return nil
	}
	return m
}

// Write applies the data rule, then creates, merges or replaces the fact.
func (s *Store) Write(ctx context.Context, ref store.ScopeRef, f store.Fact) (store.Receipt, error) {
	if rc, done, err := store.Guard(s.cfg, ref, f); done {
		return rc, err
	}
	attrs, err := attrsJSON(f.Attributes)
	if err != nil {
		return store.Receipt{}, err
	}
	sc := s.scope(ref)
	var status store.ReceiptStatus
	err = s.tx(ctx, func(q *db.Queries) error {
		var err error
		status, err = s.writeIn(ctx, q, sc, ref.Scope, f, attrs)
		return err
	})
	if status == store.Rejected {
		return store.RefuseForgotten(), err
	}
	return store.Receipt{Status: status}, err
}

// writeIn is the transaction body of Write: refuse a forgotten id, else upsert, evict past the limit and
// record the source.
func (s *Store) writeIn(ctx context.Context, q *db.Queries, sc dbScope, scope store.Scope, f store.Fact,
	attrs []byte) (store.ReceiptStatus, error) {
	gone, err := s.forgottenFor(ctx, q, sc, f)
	if err != nil {
		return "", err
	}
	if gone {
		return store.Rejected, nil
	}
	status, err := s.upsert(ctx, q, sc, scope, f, attrs)
	if err != nil {
		return status, err
	}
	if status == store.Accepted {
		if err := s.evict(ctx, q, sc, scope); err != nil {
			return status, err
		}
	}
	return status, s.recordSource(ctx, q, sc, f)
}

// forgottenFor is whether the write is refused because the scope forgot the id. An edit is not: a forgotten
// fact is not there to edit, and the edit says so.
func (s *Store) forgottenFor(ctx context.Context, q *db.Queries, sc dbScope, f store.Fact) (bool, error) {
	if f.Mode == store.WriteEdit {
		return false, nil
	}
	return s.isForgotten(ctx, q, sc, f.ID)
}

func (s *Store) upsert(ctx context.Context, q *db.Queries, sc dbScope, scope store.Scope, f store.Fact,
	attrs []byte) (store.ReceiptStatus, error) {
	now := s.now()
	expires := timePtr(s.cfg.FactExpiry(scope))
	if err := q.DeleteExpiredFact(ctx, db.DeleteExpiredFactParams{Scope: sc.scope, ScopeRef: sc.ref, ID: f.ID,
		ExpiresAt: &now}); err != nil {
		return "", err
	}
	if f.Mode == store.WriteEdit {
		// An edit never inserts: it changes the live fact under its row lock, or there is none.
		return s.resolve(ctx, q, sc, f, attrs, now, expires)
	}
	n, err := q.InsertFact(ctx, db.InsertFactParams{
		Scope: sc.scope, ScopeRef: sc.ref, ID: f.ID, Body: f.Text, Search: store.SearchText(f.Text, f.Attributes),
		Attrs: attrs, Embedding: vectorOf(f.Vector), CreatedAt: now, ExpiresAt: expires,
	})
	if err != nil {
		return "", err
	}
	if n == 1 {
		return store.Accepted, nil
	}
	if f.Mode == store.WriteAdd {
		// The insert found the id taken (the expired one is gone above): the check and the write were one statement.
		return "", store.ErrExists
	}
	return s.resolve(ctx, q, sc, f, attrs, now, expires)
}

// resolve merges or replaces the fact that is there, under its row lock.
func (s *Store) resolve(ctx context.Context, q *db.Queries, sc dbScope, f store.Fact, attrs []byte, now time.Time,
	expires *time.Time) (store.ReceiptStatus, error) {
	body, err := q.LockFactBody(ctx, db.LockFactBodyParams{Scope: sc.scope, ScopeRef: sc.ref, ID: f.ID})
	if errors.Is(err, pgx.ErrNoRows) && f.Mode == store.WriteEdit {
		return "", store.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if body == f.Text {
		return store.Merged, q.MergeFact(ctx, db.MergeFactParams{
			Scope: sc.scope, ScopeRef: sc.ref, ID: f.ID, Attrs: attrs, Search: store.SearchText(f.Text, f.Attributes),
			Embedding: vectorOf(f.Vector), UpdatedAt: now, ExpiresAt: expires,
		})
	}
	if err := q.DeleteSources(ctx, db.DeleteSourcesParams{Scope: sc.scope, ScopeRef: sc.ref, FactID: f.ID}); err != nil {
		return "", err
	}
	return store.Replaced, q.ReplaceFact(ctx, db.ReplaceFactParams{
		Scope: sc.scope, ScopeRef: sc.ref, ID: f.ID, Body: f.Text, Search: store.SearchText(f.Text, f.Attributes),
		Attrs: attrs, Embedding: vectorOf(f.Vector), UpdatedAt: now, ExpiresAt: expires,
	})
}

func (s *Store) evict(ctx context.Context, q *db.Queries, sc dbScope, scope store.Scope) error {
	now := s.now()
	_, err := q.EvictLeastRecentlyUsed(ctx, db.EvictLeastRecentlyUsedParams{
		Scope: sc.scope, ScopeRef: sc.ref, ExpiresAt: &now, Offset: int32(s.cfg.ScopeCap(scope)),
	})
	return err
}

func (s *Store) recordSource(ctx context.Context, q *db.Queries, sc dbScope, f store.Fact) error {
	if f.Source == (store.Source{}) {
		return nil
	}
	return q.InsertSource(ctx, db.InsertSourceParams{
		Scope: sc.scope, ScopeRef: sc.ref, FactID: f.ID,
		ConversationID: f.Source.ConversationID, PrincipalHash: s.cfg.Hash(f.Source.Principal),
	})
}

// DeleteFact removes one fact by id from one scope; its sources go with it.
func (s *Store) DeleteFact(ctx context.Context, ref store.ScopeRef, id string) (bool, error) {
	if err := store.ValidateScope(ref); err != nil {
		return false, err
	}
	if err := store.ValidateID(id); err != nil {
		return false, err
	}
	sc := s.scope(ref)
	var removed bool
	err := s.tx(ctx, func(q *db.Queries) error {
		tag, err := q.DeleteFact(ctx, db.DeleteFactParams{Scope: sc.scope, ScopeRef: sc.ref, ID: id})
		if err != nil || tag == 0 {
			return err
		}
		removed = true
		return s.recordForgotten(ctx, q, sc.scope, sc.ref, id)
	})
	return removed, err
}

// PromoteCrew is set-based statements in one transaction. A fact the Moot
// already holds keeps its text and gains the sources.
func (s *Store) PromoteCrew(ctx context.Context, crew string) (int, error) {
	if !store.ValidCrew(crew) {
		return 0, store.ErrInvalid
	}
	var n int64
	err := s.serializable(ctx, func(q *db.Queries) error {
		now := s.now()
		var err error
		if err = q.DropExpiredPromotionTargets(ctx, db.DropExpiredPromotionTargetsParams{Crew: crew, Now: &now}); err != nil {
			return err
		}
		if n, err = q.CountScope(ctx, db.CountScopeParams{Crew: crew, Now: &now}); err != nil {
			return err
		}
		if err = q.PromoteFacts(ctx, db.PromoteFactsParams{Crew: crew,
			NewExpires: timePtr(s.cfg.FactExpiry(store.ScopeMoot)), Now: &now}); err != nil {
			return err
		}
		if err = q.PromoteSources(ctx, db.PromoteSourcesParams{Crew: crew, Now: &now}); err != nil {
			return err
		}
		_, err = q.DeleteScope(ctx, db.DeleteScopeParams{Scope: "crew", ScopeRef: crew})
		return err
	})
	return int(n), err
}

// Export returns the scope's live facts, oldest first, without sources or vectors.
func (s *Store) Export(ctx context.Context, ref store.ScopeRef) ([]store.StoredFact, error) {
	if err := store.ValidateScope(ref); err != nil {
		return nil, err
	}
	sc := s.scope(ref)
	rows, err := s.recent(ctx, sc, s.cfg.ScopeCap(ref.Scope))
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]store.StoredFact, len(rows))
	for i, r := range rows {
		out[i] = store.StoredFact{ID: r.id, Text: r.body, Attributes: attrsOf(r.attrs), Scope: ref.Scope,
			CreatedAt: r.created, UpdatedAt: r.updated, UsedAt: r.use, ExpiresAt: expiryOf(r.expires)}
	}
	store.SortExport(out)
	return out, nil
}

// Unembedded lists live facts that have no vector, oldest first.
func (s *Store) Unembedded(ctx context.Context, limit int) ([]store.Pending, error) {
	now := s.now()
	rows, err := s.q.Unembedded(ctx, db.UnembeddedParams{ExpiresAt: &now, Limit: int32(store.ListLimit(limit))})
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]store.Pending, len(rows))
	for i, r := range rows {
		key := r.ScopeRef
		if r.Scope == "moot" {
			key = ""
		}
		out[i] = store.Pending{Handle: store.Handle{Scope: store.Scope(r.Scope), Key: key, ID: r.ID}.Encode(), Text: r.Body}
	}
	return out, nil
}

// SetVector gives a fact its vector.
func (s *Store) SetVector(ctx context.Context, handle string, v []float32) error {
	h, err := store.ParseHandle(handle)
	if err != nil {
		return err
	}
	if len(v) != s.cfg.VectorDim {
		return store.ErrBadVector
	}
	ref := h.Key
	if h.Scope == store.ScopeMoot {
		ref = mootRef
	}
	now := s.now()
	n, err := s.q.SetVector(ctx, db.SetVectorParams{Scope: string(h.Scope), ScopeRef: ref, ID: h.ID,
		Embedding: vectorOf(v), ExpiresAt: &now})
	if err != nil {
		return wrap(err)
	}
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// expiryOf is the time a fact expires, zero when it never does.
func expiryOf(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}
