package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/kubemoot/kubemoot/moot-store/internal/pgstore/db"
	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// AppendAudit adds a content-free entry; a database trigger refuses any update or delete.
func (s *Store) AppendAudit(ctx context.Context, e store.AuditEntry) error {
	if e.Action == "" || len(e.Action) > store.MaxAttrKeyBytes {
		return store.ErrInvalid
	}
	return wrap(s.appendAudit(ctx, s.q, e))
}

func (s *Store) appendAudit(ctx context.Context, q *db.Queries, e store.AuditEntry) error {
	objs := e.Objects
	if objs == nil {
		objs = []string{}
	}
	return q.InsertAudit(ctx, db.InsertAuditParams{At: s.now(), PrincipalHash: s.cfg.Hash(e.Principal),
		Action: e.Action, Objects: objs})
}

func text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

// ListAudit returns entries newest first.
func (s *Store) ListAudit(ctx context.Context, q store.AuditQuery) ([]store.AuditRecord, error) {
	p := db.ListAuditParams{Action: text(q.Action), Since: q.Since, Max: int32(store.ListLimit(q.Limit))}
	if q.Principal != "" {
		p.PrincipalHash = text(s.cfg.Hash(q.Principal))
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

func validFitness(f store.FitnessScore) error {
	if !store.ValidCrew(f.Crew) || f.RunID == "" || f.Scenario == "" || len(f.RunID) > store.MaxIDBytes ||
		len(f.Scenario) > store.MaxIDBytes || len(f.Suite) > store.MaxIDBytes {
		return store.ErrInvalid
	}
	return nil
}

// AppendFitness is idempotent on (crew, run, scenario).
func (s *Store) AppendFitness(ctx context.Context, f store.FitnessScore) (bool, error) {
	if err := validFitness(f); err != nil {
		return false, err
	}
	if f.At.IsZero() {
		f.At = s.now()
	}
	n, err := s.q.InsertFitness(ctx, db.InsertFitnessParams{Crew: f.Crew, RunID: f.RunID, Scenario: f.Scenario,
		Suite: f.Suite, Score: f.Score, At: f.At})
	return n == 1, wrap(err)
}

// FitnessHistory returns a crew's rows newest first.
func (s *Store) FitnessHistory(ctx context.Context, q store.FitnessQuery) ([]store.FitnessScore, error) {
	if !store.ValidCrew(q.Crew) {
		return nil, store.ErrInvalid
	}
	rows, err := s.q.ListFitness(ctx, db.ListFitnessParams{Crew: q.Crew, Scenario: text(q.Scenario), Since: q.Since,
		Max: int32(store.ListLimit(q.Limit))})
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]store.FitnessScore, len(rows))
	for i, r := range rows {
		out[i] = store.FitnessScore{RunID: r.RunID, Crew: r.Crew, Suite: r.Suite, Scenario: r.Scenario, Score: r.Score,
			At: r.At}
	}
	return out, nil
}
