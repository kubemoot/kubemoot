package natsstore

import (
	"context"
	"encoding/json"
	"errors"
	"sort"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// AppendAudit publishes a content-free entry to the append-only audit stream.
func (s *Store) AppendAudit(ctx context.Context, e store.AuditEntry) error {
	if e.Action == "" || len(e.Action) > store.MaxAttrKeyBytes {
		return store.ErrInvalid
	}
	h := s.cfg.Hash(e.Principal)
	b, err := json.Marshal(store.AuditRecord{At: s.now(), PrincipalHash: h, Action: e.Action, Objects: e.Objects})
	if err != nil {
		return err
	}
	if h == "" {
		h = "_"
	}
	_, err = s.js.Publish(ctx, s.opt.Prefix+".audit."+h+"."+tok(e.Action), b)
	return wrap(err)
}

// ListAudit reads the audit subject filtered by principal and action, newest first.
func (s *Store) ListAudit(ctx context.Context, q store.AuditQuery) ([]store.AuditRecord, error) {
	ph, ac := "*", "*"
	if q.Principal != "" {
		ph = s.cfg.Hash(q.Principal)
	}
	if q.Action != "" {
		ac = tok(q.Action)
	}
	msgs, err := readSubject(ctx, s.audit, s.opt.Prefix+".audit."+ph+"."+ac)
	if err != nil {
		return nil, err
	}
	var out []store.AuditRecord
	for i := len(msgs) - 1; i >= 0; i-- { // newest first
		var r store.AuditRecord
		if err := json.Unmarshal(msgs[i].Data, &r); err != nil {
			return nil, err
		}
		if !r.At.Before(q.Since) {
			out = append(out, r)
		}
	}
	return limit(out, q.Limit), nil
}

func limit[T any](in []T, n int) []T {
	if n = store.ListLimit(n); len(in) > n {
		return in[:n]
	}
	return in
}

func validFitness(f store.FitnessScore) error {
	if !store.ValidCrew(f.Crew) || f.RunID == "" || f.Scenario == "" || len(f.RunID) > store.MaxIDBytes ||
		len(f.Scenario) > store.MaxIDBytes || len(f.Suite) > store.MaxIDBytes {
		return store.ErrInvalid
	}
	return nil
}

// AppendFitness appends to the crew's own stream, once per (crew, run, scenario).
func (s *Store) AppendFitness(ctx context.Context, f store.FitnessScore) (bool, error) {
	if err := validFitness(f); err != nil {
		return false, err
	}
	if f.At.IsZero() {
		f.At = s.now()
	}
	if _, err := s.crewFitness(ctx, f.Crew); err != nil {
		return false, err
	}
	if _, err := s.guards.Create(ctx, "fit."+f.Crew+"."+tok(f.RunID)+"."+tok(f.Scenario), []byte("1")); err != nil {
		if errors.Is(err, jetstream.ErrKeyExists) {
			return false, nil
		}
		return false, wrap(err)
	}
	b, err := json.Marshal(f)
	if err != nil {
		return false, err
	}
	if _, err := s.js.Publish(ctx, s.opt.Prefix+".fit."+f.Crew+"."+tok(f.Scenario), b); err != nil {
		return false, wrap(err)
	}
	return true, nil
}

// FitnessHistory replays the crew's stream, newest first.
func (s *Store) FitnessHistory(ctx context.Context, q store.FitnessQuery) ([]store.FitnessScore, error) {
	if !store.ValidCrew(q.Crew) {
		return nil, store.ErrInvalid
	}
	st, err := s.crewFitness(ctx, q.Crew)
	if err != nil {
		return nil, err
	}
	sc := "*"
	if q.Scenario != "" {
		sc = tok(q.Scenario)
	}
	msgs, err := readSubject(ctx, st, s.opt.Prefix+".fit."+q.Crew+"."+sc)
	if err != nil {
		return nil, err
	}
	var out []store.FitnessScore
	for _, m := range msgs {
		var r store.FitnessScore
		if err := json.Unmarshal(m.Data, &r); err != nil {
			return nil, err
		}
		if !r.At.Before(q.Since) {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return limit(out, q.Limit), nil
}
