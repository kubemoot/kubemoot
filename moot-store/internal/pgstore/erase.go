package pgstore

import (
	"context"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/pgstore/db"
	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

type factRef struct{ scope, ref, id string }

// settle deletes facts left with no source and counts the rest as dropped.
func (s *Store) settle(ctx context.Context, q *db.Queries, dropped map[factRef]int, rep *store.EraseReport) error {
	for f, n := range dropped {
		left, err := q.CountSources(ctx, db.CountSourcesParams{Scope: f.scope, ScopeRef: f.ref, FactID: f.id})
		if err != nil {
			return err
		}
		if left > 0 {
			rep.SourcesDropped += n
			continue
		}
		if err := s.recordForgotten(ctx, q, f.scope, f.ref, f.id); err != nil {
			return err
		}
		if _, err := q.DeleteFact(ctx, db.DeleteFactParams{Scope: f.scope, ScopeRef: f.ref, ID: f.id}); err != nil {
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
	if err := s.settle(ctx, q, dropped, rep); err != nil {
		return err
	}
	n, err := q.DeleteConversation(ctx, id)
	rep.Conversations += int(n)
	return err
}

// EraseConversation removes the conversation and the facts only it produced, in one transaction.
func (s *Store) EraseConversation(ctx context.Context, id string) (store.EraseReport, error) {
	var rep store.EraseReport
	if err := store.ValidateID(id); err != nil {
		return rep, err
	}
	err := s.serializable(ctx, func(q *db.Queries) error {
		rep = store.EraseReport{}
		if err := s.eraseConversation(ctx, q, id, &rep); err != nil {
			return err
		}
		return s.appendAudit(ctx, q, store.AuditEntry{Action: "erase.conversation", Objects: []string{id}})
	})
	return rep, err
}

// ErasePrincipal removes everything derived from the person, in one transaction.
func (s *Store) ErasePrincipal(ctx context.Context, principal string) (store.EraseReport, error) {
	var rep store.EraseReport
	if principal == "" || len(principal) > store.MaxRefBytes {
		return rep, store.ErrInvalid
	}
	h := s.cfg.Hash(principal)
	err := s.serializable(ctx, func(q *db.Queries) error {
		rep = store.EraseReport{}
		owned, err := q.ConversationIDsByOwner(ctx, h)
		if err != nil {
			return err
		}
		for _, id := range owned {
			if err := s.eraseConversation(ctx, q, id, &rep); err != nil {
				return err
			}
		}
		if err := s.dropPrincipalSources(ctx, q, h, &rep); err != nil {
			return err
		}
		gone, err := q.DeleteScope(ctx, db.DeleteScopeParams{Scope: "person", ScopeRef: h})
		if err != nil {
			return err
		}
		if err := s.forgetAll(ctx, q, "person", h, gone); err != nil {
			return err
		}
		rep.Facts += len(gone)
		return s.appendAudit(ctx, q, store.AuditEntry{Principal: principal, Action: "erase.principal"})
	})
	return rep, err
}

func (s *Store) dropPrincipalSources(ctx context.Context, q *db.Queries, h string, rep *store.EraseReport) error {
	rows, err := q.DropSourcesByPrincipal(ctx, h)
	if err != nil {
		return err
	}
	dropped := map[factRef]int{}
	for _, r := range rows {
		dropped[factRef{r.Scope, r.ScopeRef, r.FactID}]++
	}
	return s.settle(ctx, q, dropped, rep)
}

// EraseScope deletes every fact of the scope, in one transaction; the sources go with them.
func (s *Store) EraseScope(ctx context.Context, ref store.ScopeRef) (store.EraseReport, error) {
	var rep store.EraseReport
	if err := store.ValidateScope(ref); err != nil {
		return rep, err
	}
	sc := s.scope(ref)
	err := s.serializable(ctx, func(q *db.Queries) error {
		rep = store.EraseReport{}
		gone, err := q.DeleteScope(ctx, db.DeleteScopeParams{Scope: sc.scope, ScopeRef: sc.ref})
		if err != nil {
			return err
		}
		if err := s.forgetAll(ctx, q, sc.scope, sc.ref, gone); err != nil {
			return err
		}
		rep.Facts = len(gone)
		e := store.AuditEntry{Action: "erase.scope", Objects: []string{store.ScopeObject(ref)}}
		if ref.Scope == store.ScopePerson {
			e.Principal = ref.Ref
		}
		return s.appendAudit(ctx, q, e)
	})
	return rep, err
}

// Sweep deletes what is past its retention. The database keeps its own
// indexes consistent, so nothing needs repair.
func (s *Store) Sweep(ctx context.Context) (store.SweepReport, error) {
	now := s.now()
	a, err := s.q.SweepConversations(ctx, &now)
	if err != nil {
		return store.SweepReport{}, wrap(err)
	}
	b, err := s.q.SweepFacts(ctx, &now)
	if err != nil {
		return store.SweepReport{}, wrap(err)
	}
	c, err := s.sweepPeopleOff(ctx, now)
	return store.SweepReport{Expired: int(a + b + c)}, wrap(err)
}

// sweepPeopleOff removes what a Moot that keeps no people data must not keep: a
// conversation idle past the hot window and every person's facts. It covers data
// written while people was on, which its retention has not yet run out.
func (s *Store) sweepPeopleOff(ctx context.Context, now time.Time) (int64, error) {
	if s.cfg.People {
		return 0, nil
	}
	a, err := s.q.SweepIdleConversations(ctx, now.Add(-store.HotWindow))
	if err != nil {
		return 0, err
	}
	b, err := s.q.SweepPersonScope(ctx)
	return a + b, err
}
