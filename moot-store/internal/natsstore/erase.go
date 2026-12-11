package natsstore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// EraseConversation removes the conversation and every fact only it produced,
// and drops its link from facts others produced too. It is idempotent: a retry
// finishes a half-done erasure.
func (s *Store) EraseConversation(ctx context.Context, id string) (store.EraseReport, error) {
	var rep store.EraseReport
	if err := store.ValidateID(id); err != nil {
		return rep, err
	}
	if err := s.eraseConversation(ctx, id, &rep); err != nil {
		return rep, err
	}
	return rep, s.AppendAudit(ctx, store.AuditEntry{Action: "erase.conversation", Objects: []string{id}})
}

func (s *Store) eraseConversation(ctx context.Context, id string, rep *store.EraseReport) error {
	if err := s.dropSources(ctx, "c."+tok(id), func(x store.SourceRecord) bool { return x.ConversationID == id },
		rep); err != nil {
		return err
	}
	r, _, err := getJSON[convRec](ctx, s.conv, convKey(id))
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.dropTurns(ctx, id); err != nil {
		return err
	}
	if err := purge(ctx, s.conv, ownKey(r.OwnerHash, id)); err != nil {
		return err
	}
	rep.Conversations++
	return purge(ctx, s.conv, convKey(id))
}

// ErasePrincipal removes the person's conversations, their person-scope facts
// and every fact only they produced, anywhere, and drops their link from facts
// others produced too. Audit keeps the keyed hash and is not touched.
func (s *Store) ErasePrincipal(ctx context.Context, principal string) (store.EraseReport, error) {
	var rep store.EraseReport
	if principal == "" || len(principal) > store.MaxRefBytes {
		return rep, store.ErrInvalid
	}
	h := s.cfg.Hash(principal)
	if err := s.eraseOwned(ctx, h, &rep); err != nil {
		return rep, err
	}
	if err := s.dropSources(ctx, "p."+h, func(x store.SourceRecord) bool { return x.PrincipalHash == h },
		&rep); err != nil {
		return rep, err
	}
	if err := s.erasePersonScope(ctx, h, &rep); err != nil {
		return rep, err
	}
	return rep, s.AppendAudit(ctx, store.AuditEntry{Principal: principal, Action: "erase.principal"})
}

func (s *Store) eraseOwned(ctx context.Context, ownerHash string, rep *store.EraseReport) error {
	keys, err := listKeys(ctx, s.conv, "own."+ownerHash+".>")
	if err != nil {
		return err
	}
	prefix := "own." + ownerHash + "."
	for _, k := range keys {
		r, _, err := getJSON[convRec](ctx, s.conv, "conv."+strings.TrimPrefix(k, prefix))
		if errors.Is(err, store.ErrNotFound) {
			if err := purge(ctx, s.conv, k); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if r.OwnerHash != ownerHash {
			continue
		}
		if err := s.eraseConversation(ctx, r.ID, rep); err != nil {
			return err
		}
	}
	return nil
}

// erasePersonScope removes what is left of the person's own scope: facts with no source.
func (s *Store) erasePersonScope(ctx context.Context, h string, rep *store.EraseReport) error {
	return s.eraseFacts(ctx, s.pfact, fscope{kind: store.ScopePerson, key: h}, rep)
}

// eraseFacts deletes every fact under the scope's key prefix, expired or not, and its index entries.
func (s *Store) eraseFacts(ctx context.Context, kv jetstream.KeyValue, fs fscope, rep *store.EraseReport) error {
	keys, err := listKeys(ctx, kv, fs.listFilter())
	if err != nil {
		return err
	}
	for _, k := range keys {
		r, _, err := getJSON[factRec](ctx, kv, k)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if err := s.recordForgotten(ctx, fs, r.ID); err != nil {
			return err
		}
		if err := s.removeFact(ctx, kv, fs, k, r); err != nil {
			return err
		}
		rep.Facts++
	}
	return nil
}

// EraseScope deletes every fact under the scope's prefix. A crew that has no bucket has no facts.
func (s *Store) EraseScope(ctx context.Context, ref store.ScopeRef) (store.EraseReport, error) {
	var rep store.EraseReport
	if err := store.ValidateScope(ref); err != nil {
		return rep, err
	}
	fs := s.scopeOf(ref)
	kv, err := s.existingBucket(ctx, fs)
	if err == nil {
		err = s.eraseFacts(ctx, kv, fs, &rep)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return rep, err
	}
	e := store.AuditEntry{Action: "erase.scope", Objects: []string{store.ScopeObject(ref)}}
	if ref.Scope == store.ScopePerson {
		e.Principal = ref.Ref
	}
	return rep, s.AppendAudit(ctx, e)
}

// dropSources walks the index entries under idxPrefix (c.<conversation> or
// p.<hash>), removes the matching sources from each fact and deletes a fact
// left with none.
func (s *Store) dropSources(ctx context.Context, idxPrefix string, match func(store.SourceRecord) bool,
	rep *store.EraseReport) error {
	keys, err := listKeys(ctx, s.index, idxPrefix+".>")
	if err != nil {
		return err
	}
	for _, ik := range keys {
		parts := strings.Split(ik, ".")
		if len(parts) != 4 {
			continue
		}
		if err := s.dropFromFact(ctx, ik, parts[2], parts[3], match, rep); err != nil {
			return err
		}
	}
	return nil
}

// dropFromFact removes the matching sources from one fact and deletes the fact
// when none is left. It decides on the revision it read and writes only if that
// revision is still current, so a source a concurrent write added is kept.
func (s *Store) dropFromFact(ctx context.Context, indexKey, scopeID, factTok string,
	match func(store.SourceRecord) bool, rep *store.EraseReport) error {
	fs, ok := scopeFromID(scopeID)
	if !ok {
		return purge(ctx, s.index, indexKey)
	}
	kv, err := s.bucket(ctx, fs)
	if err != nil {
		return err
	}
	key := fs.keyPrefix() + factTok
	for i := 0; i < maxCASAttempts; i++ {
		f, rev, err := getJSON[factRec](ctx, kv, key)
		if errors.Is(err, store.ErrNotFound) {
			done, err := s.dropStaleEntry(ctx, kv, key, indexKey, match)
			if err != nil || done {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		done, err := s.applyDrop(ctx, factAt{kv: kv, fs: fs, key: key, indexKey: indexKey}, f, rev, match, rep)
		if err != nil || done {
			return err
		}
	}
	return errContention
}

// factAt is where one fact lives: its bucket, scope and key, and the key of its index entry.
type factAt struct {
	kv       jetstream.KeyValue
	fs       fscope
	key      string
	indexKey string
}

// applyDrop makes one attempt at the decision dropFromFact reached; false means
// the revision moved and the caller reads again.
func (s *Store) applyDrop(ctx context.Context, at factAt, f factRec,
	rev uint64, match func(store.SourceRecord) bool, rep *store.EraseReport) (bool, error) {
	kv, fs, key, indexKey := at.kv, at.fs, at.key, at.indexKey
	var keep []store.SourceRecord
	for _, src := range f.Sources {
		if !match(src) {
			keep = append(keep, src)
		}
	}
	dropped := droppedSources(f.Sources, keep)
	switch {
	case len(keep) == 0:
		if err := kv.Purge(ctx, key, jetstream.LastRevision(rev)); err != nil {
			return false, conflictOr(err)
		}
		// The record goes in only once the purge won its compare-and-set: a lost race keeps the fact, and a
		// fact that was not erased must not be forgotten.
		if err := s.recordForgotten(ctx, fs, f.ID); err != nil {
			return false, err
		}
		rep.Facts++
		return true, s.delIndexKeepLive(ctx, kv, fs, key, indexKeys(f.Sources, fs, tok(f.ID)))
	case len(dropped) == 0:
		return s.dropStaleEntry(ctx, kv, key, indexKey, match)
	}
	f.Sources = keep
	b, err := json.Marshal(f)
	if err != nil {
		return false, err
	}
	if _, err := kv.Update(ctx, key, b, rev); err != nil {
		return false, conflictOr(err)
	}
	rep.SourcesDropped += len(dropped)
	return true, s.delIndexKeepLive(ctx, kv, fs, key, indexKeys(dropped, fs, tok(f.ID)))
}

// dropStaleEntry removes an index entry whose fact holds no matching source. A
// write may have added one since the fact was read, so it reads the fact again
// after the delete: false means a matching source is there and the caller goes
// through the fact again.
func (s *Store) dropStaleEntry(ctx context.Context, kv jetstream.KeyValue, key, indexKey string,
	match func(store.SourceRecord) bool) (bool, error) {
	if err := purge(ctx, s.index, indexKey); err != nil {
		return false, err
	}
	f, _, err := getJSON[factRec](ctx, kv, key)
	if errors.Is(err, store.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	for _, src := range f.Sources {
		if match(src) {
			// Keep the entry for the source the fact holds, so it does not depend on the retry budget.
			return false, s.putIndex(ctx, []string{indexKey})
		}
	}
	return true, nil
}

// conflictOr turns a lost compare-and-set into "try again" and anything else into an error.
func conflictOr(err error) error {
	if isConflict(err) {
		return nil
	}
	return wrap(err)
}
