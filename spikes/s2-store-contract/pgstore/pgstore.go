// Package pgstore implements the Moot store contract on PostgreSQL with
// pgvector. Queries are plain SQL in queries.sql, compiled by sqlc into typed
// Go (package db); the schema is versioned by golang-migrate.
package pgstore

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/puddle/v2"
	pgvector "github.com/pgvector/pgvector-go"
	pgxvec "github.com/pgvector/pgvector-go/pgx"

	"github.com/kubemoot/kubemoot/spikes/s2-store-contract/pgstore/db"
	"github.com/kubemoot/kubemoot/spikes/s2-store-contract/store"
)

// Store is the PostgreSQL implementation.
type Store struct {
	cfg  store.Config
	pool *pgxpool.Pool
	q    *db.Queries
}

// New migrates the database and opens the pool.
func New(ctx context.Context, dsn string, cfg store.Config) (*Store, error) {
	if err := Migrate(dsn); err != nil {
		return nil, err
	}
	pc, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	pc.AfterConnect = func(ctx context.Context, c *pgx.Conn) error { return pgxvec.RegisterTypes(ctx, c) }
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, err
	}
	return &Store{cfg: cfg, pool: pool, q: db.New(pool)}, nil
}

// Capabilities declares vector recall.
func (s *Store) Capabilities() store.Capabilities { return store.Capabilities{SemanticRecall: true} }

// Close closes the pool.
func (s *Store) Close() error { s.pool.Close(); return nil }

func (s *Store) now() time.Time { return s.cfg.Clock() }

func (s *Store) hash(p string) string { return store.HashPrincipal(s.cfg.HashKey, p) }

func wrap(err error) error {
	if err == nil {
		return nil
	}
	var ne net.Error
	var ce *pgconn.ConnectError
	if errors.Is(err, puddle.ErrClosedPool) || errors.As(err, &ne) || errors.As(err, &ce) ||
		errors.Is(err, context.DeadlineExceeded) {
		return errors.Join(store.ErrUnavailable, err)
	}
	return err
}

func (s *Store) tx(ctx context.Context, fn func(q *db.Queries) error) error {
	return wrap(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return fn(s.q.WithTx(tx)) }))
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (s *Store) convExpiry() *time.Time {
	r := s.cfg.EffectiveConversationRetention()
	if r == 0 {
		return nil
	}
	return timePtr(s.now().Add(r))
}

// ---- conversations ----

// Claim wins by inserting; the unique key decides the race.
func (s *Store) Claim(ctx context.Context, id, owner, title string) (store.ClaimResult, error) {
	var res store.ClaimResult
	err := s.tx(ctx, func(q *db.Queries) error {
		now := s.now()
		if err := q.DeleteExpiredConversation(ctx, db.DeleteExpiredConversationParams{ID: id, ExpiresAt: &now}); err != nil {
			return err
		}
		n, err := q.InsertConversation(ctx, db.InsertConversationParams{
			ID: id, Owner: owner, Title: title, CreatedAt: now, ExpiresAt: s.convExpiry(),
		})
		if err != nil {
			return err
		}
		if n == 1 {
			res = store.ClaimResult{Owner: owner, Won: true}
			return nil
		}
		cur, err := q.ConversationOwner(ctx, id)
		res = store.ClaimResult{Owner: cur}
		return err
	})
	return res, err
}

func (s *Store) AppendTurn(ctx context.Context, id, owner string, t store.Turn) error {
	return s.tx(ctx, func(q *db.Queries) error {
		now := s.now()
		n, err := q.TouchConversation(ctx, db.TouchConversationParams{ID: id, Owner: owner, UpdatedAt: now, ExpiresAt: s.convExpiry()})
		if err != nil {
			return err
		}
		if n == 0 {
			return store.ErrNotFound
		}
		return q.InsertTurn(ctx, db.InsertTurnParams{ConversationID: id, Role: t.Role, Body: t.Text, At: now})
	})
}

func (s *Store) ListConversations(ctx context.Context, owner string, opts store.ListOptions) ([]store.ConversationSummary, error) {
	now := s.now()
	lim := opts.Limit
	if lim <= 0 {
		lim = 50
	}
	rows, err := s.q.ListLiveConversations(ctx, db.ListLiveConversationsParams{
		Owner: owner, UpdatedAt: opts.Since, ExpiresAt: &now, Limit: int32(lim),
	})
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]store.ConversationSummary, len(rows))
	for i, r := range rows {
		out[i] = store.ConversationSummary{ID: r.ID, Owner: r.Owner, Title: r.Title, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	}
	return out, nil
}

func (s *Store) GetConversation(ctx context.Context, id, owner string) (store.Conversation, error) {
	now := s.now()
	r, err := s.q.GetLiveConversation(ctx, db.GetLiveConversationParams{ID: id, ExpiresAt: &now})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && r.Owner != owner) {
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
		ID: r.ID, Owner: r.Owner, Title: r.Title, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}}
	for _, t := range turns {
		c.Turns = append(c.Turns, store.Turn{Role: t.Role, Text: t.Body, At: t.At})
	}
	return c, nil
}

// ---- memory ----

func (s *Store) scope(ref store.ScopeRef) (string, string) {
	switch ref.Scope {
	case store.ScopeCrew:
		return "crew", ref.Ref
	case store.ScopePerson:
		return "person", s.hash(ref.Ref)
	}
	return "moot", "-"
}

func (s *Store) factExpiry(ref store.ScopeRef) *time.Time {
	if ref.Scope == store.ScopePerson && s.cfg.PersonFactRetention > 0 {
		return timePtr(s.now().Add(s.cfg.PersonFactRetention))
	}
	return nil
}

func (s *Store) Write(ctx context.Context, ref store.ScopeRef, f store.Fact) (store.Receipt, error) {
	if rc, err := store.CheckWrite(s.cfg, ref, f); rc != nil || err != nil {
		if rc != nil {
			return *rc, nil
		}
		return store.Receipt{}, err
	}
	sc, sr := s.scope(ref)
	var vec *pgvector.Vector
	if f.Vector != nil {
		v := pgvector.NewVector(f.Vector)
		vec = &v
	}
	receipt := store.Receipt{Status: store.Accepted}
	err := s.tx(ctx, func(q *db.Queries) error {
		now := s.now()
		if err := q.DeleteExpiredFact(ctx, db.DeleteExpiredFactParams{Scope: sc, ScopeRef: sr, ID: f.ID, ExpiresAt: &now}); err != nil {
			return err
		}
		n, err := q.InsertFact(ctx, db.InsertFactParams{
			Scope: sc, ScopeRef: sr, ID: f.ID, Body: f.Text, Embedding: vec, CreatedAt: now, ExpiresAt: s.factExpiry(ref),
		})
		if err != nil {
			return err
		}
		if n == 0 {
			receipt.Status = store.Merged
			if err := q.TouchFact(ctx, db.TouchFactParams{Scope: sc, ScopeRef: sr, ID: f.ID, UpdatedAt: now}); err != nil {
				return err
			}
		}
		if f.Source == (store.Source{}) {
			return nil
		}
		return q.InsertSource(ctx, db.InsertSourceParams{
			Scope: sc, ScopeRef: sr, FactID: f.ID, ConversationID: f.Source.ConversationID, PrincipalHash: s.hash(f.Source.Principal),
		})
	})
	return receipt, err
}

type recalled struct {
	ID             string
	Body           string
	CreatedAt, Upd time.Time
	Score          float64
}

func (s *Store) rows(ctx context.Context, sc, sr string, q store.RecallQuery, k int) ([]recalled, error) {
	now := s.now()
	if len(q.Vector) > 0 {
		v := pgvector.NewVector(q.Vector)
		rs, err := s.q.RecallByVector(ctx, db.RecallByVectorParams{Scope: sc, ScopeRef: sr, Embedding: &v, ExpiresAt: &now, Limit: int32(k)})
		out := make([]recalled, len(rs))
		for i, r := range rs {
			out[i] = recalled{r.ID, r.Body, r.CreatedAt, r.UpdatedAt, r.Score}
		}
		return out, err
	}
	words := store.Words(q.Text)
	if len(words) == 0 {
		return nil, nil
	}
	ts := words[0]
	for _, w := range words[1:] {
		ts += " | " + w
	}
	rs, err := s.q.RecallByWords(ctx, db.RecallByWordsParams{Scope: sc, ScopeRef: sr, ToTsquery: ts, ExpiresAt: &now, Limit: int32(k)})
	out := make([]recalled, len(rs))
	for i, r := range rs {
		out[i] = recalled{r.ID, r.Body, r.CreatedAt, r.UpdatedAt, r.Score}
	}
	return out, err
}

// Recall ranks by cosine similarity of the supplied vector. Without a vector
// it falls back to word match.
func (s *Store) Recall(ctx context.Context, ref store.ScopeRef, q store.RecallQuery) ([]store.Hit, error) {
	k := q.K
	if k <= 0 {
		k = 5
	}
	sc, sr := s.scope(ref)
	rs, err := s.rows(ctx, sc, sr, q, k)
	if err != nil {
		return nil, wrap(err)
	}
	ids := make([]string, len(rs))
	for i, r := range rs {
		ids[i] = r.ID
	}
	srcs, err := s.q.SourcesOf(ctx, db.SourcesOfParams{Scope: sc, ScopeRef: sr, Column3: ids})
	if err != nil {
		return nil, wrap(err)
	}
	byFact := map[string][]store.SourceRecord{}
	for _, x := range srcs {
		byFact[x.FactID] = append(byFact[x.FactID], store.SourceRecord{ConversationID: x.ConversationID, PrincipalHash: x.PrincipalHash})
	}
	hits := make([]store.Hit, len(rs))
	for i, r := range rs {
		hits[i] = store.Hit{Score: r.Score, Fact: store.StoredFact{
			ID: r.ID, Text: r.Body, Scope: ref.Scope, Sources: byFact[r.ID], CreatedAt: r.CreatedAt, UpdatedAt: r.Upd,
		}}
	}
	return hits, nil
}

// PromoteCrew is three set-based statements in one transaction.
func (s *Store) PromoteCrew(ctx context.Context, crew string) (int, error) {
	var n int64
	err := s.tx(ctx, func(q *db.Queries) error {
		var err error
		if n, err = q.CountScope(ctx, db.CountScopeParams{Scope: "crew", ScopeRef: crew}); err != nil {
			return err
		}
		if err = q.PromoteFacts(ctx, crew); err != nil {
			return err
		}
		if err = q.PromoteSources(ctx, crew); err != nil {
			return err
		}
		_, err = q.DeleteScope(ctx, db.DeleteScopeParams{Scope: "crew", ScopeRef: crew})
		return err
	})
	return int(n), err
}

// ---- records ----

func (s *Store) AppendAudit(ctx context.Context, e store.AuditEntry) error {
	return wrap(s.appendAudit(ctx, s.q, e))
}

func (s *Store) appendAudit(ctx context.Context, q *db.Queries, e store.AuditEntry) error {
	objs := e.Objects
	if objs == nil {
		objs = []string{}
	}
	return q.InsertAudit(ctx, db.InsertAuditParams{At: s.now(), PrincipalHash: s.hash(e.Principal), Action: e.Action, Objects: objs})
}

func text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

func limit(n int) int32 {
	if n <= 0 {
		return 50
	}
	return int32(n)
}

func (s *Store) ListAudit(ctx context.Context, q store.AuditQuery) ([]store.AuditRecord, error) {
	p := db.ListAuditParams{Action: text(q.Action), Since: q.Since, Max: limit(q.Limit)}
	if q.Principal != "" {
		p.PrincipalHash = text(s.hash(q.Principal))
	}
	rows, err := s.q.ListAudit(ctx, p)
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]store.AuditRecord, len(rows))
	for i, r := range rows {
		out[i] = store.AuditRecord{At: r.At, PrincipalHash: r.PrincipalHash, Action: r.Action, Objects: r.Objects}
	}
	return out, nil
}

func (s *Store) AppendFitness(ctx context.Context, f store.FitnessScore) (bool, error) {
	if f.At.IsZero() {
		f.At = s.now()
	}
	n, err := s.q.InsertFitness(ctx, db.InsertFitnessParams{RunID: f.RunID, Scenario: f.Scenario, Crew: f.Crew, Suite: f.Suite, Score: f.Score, At: f.At})
	return n == 1, wrap(err)
}

func (s *Store) FitnessHistory(ctx context.Context, q store.FitnessQuery) ([]store.FitnessScore, error) {
	rows, err := s.q.ListFitness(ctx, db.ListFitnessParams{Crew: q.Crew, Scenario: text(q.Scenario), Since: q.Since, Max: limit(q.Limit)})
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]store.FitnessScore, len(rows))
	for i, r := range rows {
		out[i] = store.FitnessScore{RunID: r.RunID, Crew: r.Crew, Suite: r.Suite, Scenario: r.Scenario, Score: r.Score, At: r.At}
	}
	return out, nil
}

// ---- erasure ----

type factRef struct{ scope, ref, id string }

// settle deletes facts left with no source and counts the rest as dropped.
func settle(ctx context.Context, q *db.Queries, dropped map[factRef]int, rep *store.EraseReport) error {
	for f, n := range dropped {
		left, err := q.CountSources(ctx, db.CountSourcesParams{Scope: f.scope, ScopeRef: f.ref, FactID: f.id})
		if err != nil {
			return err
		}
		if left > 0 {
			rep.SourcesDropped += n
			continue
		}
		if err := q.DeleteFact(ctx, db.DeleteFactParams{Scope: f.scope, ScopeRef: f.ref, ID: f.id}); err != nil {
			return err
		}
		rep.Facts++
	}
	return nil
}

func (s *Store) eraseConversation(ctx context.Context, q *db.Queries, id string, rep *store.EraseReport) error {
	rows, err := q.DropSourcesByConversation(ctx, id)
	if err != nil {
		return err
	}
	dropped := map[factRef]int{}
	for _, r := range rows {
		dropped[factRef{r.Scope, r.ScopeRef, r.FactID}]++
	}
	if err := settle(ctx, q, dropped, rep); err != nil {
		return err
	}
	n, err := q.DeleteConversation(ctx, id)
	rep.Conversations += int(n)
	return err
}

func (s *Store) EraseConversation(ctx context.Context, id string) (store.EraseReport, error) {
	var rep store.EraseReport
	err := s.tx(ctx, func(q *db.Queries) error {
		if err := s.eraseConversation(ctx, q, id, &rep); err != nil {
			return err
		}
		return s.appendAudit(ctx, q, store.AuditEntry{Action: "erase.conversation", Objects: []string{id}})
	})
	return rep, err
}

func (s *Store) ErasePrincipal(ctx context.Context, principal string) (store.EraseReport, error) {
	var rep store.EraseReport
	h := s.hash(principal)
	err := s.tx(ctx, func(q *db.Queries) error {
		owned, err := q.ConversationIDsByOwner(ctx, principal)
		if err != nil {
			return err
		}
		for _, id := range owned {
			if err := s.eraseConversation(ctx, q, id, &rep); err != nil {
				return err
			}
		}
		rows, err := q.DropSourcesByPrincipal(ctx, h)
		if err != nil {
			return err
		}
		dropped := map[factRef]int{}
		for _, r := range rows {
			dropped[factRef{r.Scope, r.ScopeRef, r.FactID}]++
		}
		if err := settle(ctx, q, dropped, &rep); err != nil {
			return err
		}
		n, err := q.DeleteScope(ctx, db.DeleteScopeParams{Scope: "person", ScopeRef: h})
		if err != nil {
			return err
		}
		rep.Facts += int(n)
		return s.appendAudit(ctx, q, store.AuditEntry{Principal: principal, Action: "erase.principal"})
	})
	return rep, err
}

// Sweep deletes what is past its retention.
func (s *Store) Sweep(ctx context.Context) (int, error) {
	now := s.now()
	a, err := s.q.SweepConversations(ctx, &now)
	if err != nil {
		return 0, wrap(err)
	}
	b, err := s.q.SweepPersonFacts(ctx, &now)
	return int(a + b), wrap(err)
}
