package pgstore

import (
	"context"

	"github.com/kubemoot/kubemoot/moot-store/internal/pgstore/db"
	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// forgottenKey is the key of the forgotten record of a fact: the keyed hash of its scope and id. The
// Moot's scope_ref is stored as "-" and hashed as empty, as the other backend names it.
func (s *Store) forgottenKey(scope, ref, id string) string {
	if scope == string(store.ScopeMoot) {
		ref = ""
	}
	return store.ForgottenKey(s.cfg, store.Scope(scope), ref, id)
}

// recordForgotten leaves the forgotten record of an erased fact, in the transaction that erases it.
// It is idempotent.
func (s *Store) recordForgotten(ctx context.Context, q *db.Queries, scope, ref, id string) error {
	return q.InsertForgotten(ctx, db.InsertForgottenParams{Key: s.forgottenKey(scope, ref, id), At: s.now()})
}

// forgetAll leaves a record for each id erased from one scope.
func (s *Store) forgetAll(ctx context.Context, q *db.Queries, scope, ref string, ids []string) error {
	for _, id := range ids {
		if err := s.recordForgotten(ctx, q, scope, ref, id); err != nil {
			return err
		}
	}
	return nil
}

// Forgotten returns the ids, of those asked about, the scope has a forgotten record for.
func (s *Store) Forgotten(ctx context.Context, ref store.ScopeRef, ids []string) ([]string, error) {
	if err := store.ValidateScope(ref); err != nil {
		return nil, err
	}
	sc := s.scope(ref)
	keys := make([]string, len(ids))
	byKey := make(map[string]string, len(ids))
	for i, id := range ids {
		if err := store.ValidateID(id); err != nil {
			return nil, err
		}
		keys[i] = s.forgottenKey(sc.scope, sc.ref, id)
		byKey[keys[i]] = id
	}
	found, err := s.q.ForgottenKeys(ctx, keys)
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]string, 0, len(found))
	for _, k := range found {
		out = append(out, byKey[k])
	}
	return out, nil
}

// isForgotten reports whether the scope has a forgotten record for the id.
func (s *Store) isForgotten(ctx context.Context, q *db.Queries, sc dbScope, id string) (bool, error) {
	found, err := q.ForgottenKeys(ctx, []string{s.forgottenKey(sc.scope, sc.ref, id)})
	return len(found) > 0, err
}
