package natsstore

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// Sweep removes expired conversations and facts, then repairs the indexes. KV
// has no TTL per record, so the store scans.
func (s *Store) Sweep(ctx context.Context) (store.SweepReport, error) {
	var rep store.SweepReport
	var err error
	if rep.Expired, err = s.sweepConversations(ctx); err != nil {
		return rep, err
	}
	n, err := s.sweepFacts(ctx)
	rep.Expired += n
	if err != nil {
		return rep, err
	}
	if rep.Repaired, err = s.repair(ctx); err != nil {
		return rep, err
	}
	return rep, nil
}

func (s *Store) sweepConversations(ctx context.Context) (int, error) {
	keys, err := listKeys(ctx, s.conv, "conv.*")
	if err != nil {
		return 0, err
	}
	now, n := s.now(), 0
	for _, k := range keys {
		r, _, err := getJSON[convRec](ctx, s.conv, k)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return n, err
		}
		if !expired(r.ExpiresAt, now) && !s.pastHotWindow(r.UpdatedAt, now) {
			continue
		}
		if err := s.removeConversation(ctx, r); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// pastHotWindow is true for a conversation idle longer than the hot window when
// the Moot keeps no people data. It covers data written while people was on and
// kept past the window by a retention that people being turned off has not run out.
func (s *Store) pastHotWindow(updated, now time.Time) bool {
	return !s.cfg.People && !updated.Add(store.HotWindow).After(now)
}

// peopleTurnedOff is true for a person's facts when the Moot keeps no people data.
func (s *Store) peopleTurnedOff(fs fscope) bool {
	return !s.cfg.People && fs.kind == store.ScopePerson
}

func (s *Store) removeConversation(ctx context.Context, r convRec) error {
	if err := s.dropTurns(ctx, r.ID); err != nil {
		return err
	}
	if err := purge(ctx, s.conv, ownKey(r.OwnerHash, r.ID)); err != nil {
		return err
	}
	return purge(ctx, s.conv, convKey(r.ID))
}

func (s *Store) sweepFacts(ctx context.Context) (int, error) {
	n := 0
	err := s.eachBucket(ctx, func(kv jetstream.KeyValue, fs fscope, keys []string) error {
		for _, k := range keys {
			r, _, err := getJSON[factRec](ctx, kv, k)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if !expired(r.Expires, s.now()) && !s.peopleTurnedOff(fs) {
				continue
			}
			if err := s.removeFact(ctx, kv, fs, k, r); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

// repair makes the indexes agree with the records: it adds the entries a
// crashed write did not finish and removes the entries that point at nothing.
func (s *Store) repair(ctx context.Context) (int, error) {
	added, err := s.repairMissing(ctx)
	if err != nil {
		return added, err
	}
	removed, err := s.repairStray(ctx)
	if err != nil {
		return added + removed, err
	}
	owners, err := s.repairOwners(ctx)
	return added + removed + owners, err
}

// repairMissing puts back the index entries of every live fact.
func (s *Store) repairMissing(ctx context.Context) (int, error) {
	n := 0
	err := s.eachBucket(ctx, func(kv jetstream.KeyValue, fs fscope, keys []string) error {
		for _, k := range keys {
			r, _, err := getJSON[factRec](ctx, kv, k)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			added, err := s.ensureIndex(ctx, indexKeys(r.Sources, fs, tok(r.ID)))
			n += added
			if err != nil {
				return err
			}
		}
		return nil
	})
	return n, err
}

func (s *Store) ensureIndex(ctx context.Context, keys []string) (int, error) {
	added := 0
	for _, k := range keys {
		_, err := s.index.Create(ctx, k, []byte("1"))
		switch {
		case err == nil:
			added++
		case !errors.Is(err, jetstream.ErrKeyExists):
			return added, wrap(err)
		}
	}
	return added, nil
}

// repairStray removes index entries whose fact is gone or no longer lists the source.
func (s *Store) repairStray(ctx context.Context) (int, error) {
	keys, err := listKeys(ctx, s.index, ">")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, ik := range keys {
		stray, err := s.strayEntry(ctx, ik)
		if err != nil {
			return n, err
		}
		if stray {
			if err := purge(ctx, s.index, ik); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// strayEntry reports whether the index entry has no live fact that lists its source.
func (s *Store) strayEntry(ctx context.Context, ik string) (bool, error) {
	parts := strings.Split(ik, ".")
	if len(parts) != 4 {
		return true, nil
	}
	fs, ok := scopeFromID(parts[2])
	if !ok {
		return true, nil
	}
	kv, err := s.bucket(ctx, fs)
	if err != nil {
		return false, err
	}
	r, _, err := getJSON[factRec](ctx, kv, fs.keyPrefix()+parts[3])
	if errors.Is(err, store.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	for _, want := range indexKeys(r.Sources, fs, parts[3]) {
		if want == ik {
			return false, nil
		}
	}
	return true, nil
}

// repairOwners makes the owner index agree with the conversation records.
func (s *Store) repairOwners(ctx context.Context) (int, error) {
	added, err := s.addMissingOwnerEntries(ctx)
	if err != nil {
		return added, err
	}
	removed, err := s.removeStrayOwnerEntries(ctx)
	return added + removed, err
}

func (s *Store) addMissingOwnerEntries(ctx context.Context) (int, error) {
	recs, err := listKeys(ctx, s.conv, "conv.*")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, k := range recs {
		r, _, err := getJSON[convRec](ctx, s.conv, k)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return n, err
		}
		_, err = s.conv.Create(ctx, ownKey(r.OwnerHash, r.ID), []byte("1"))
		switch {
		case err == nil:
			n++
		case !errors.Is(err, jetstream.ErrKeyExists):
			return n, wrap(err)
		}
	}
	return n, nil
}

func (s *Store) removeStrayOwnerEntries(ctx context.Context) (int, error) {
	owns, err := listKeys(ctx, s.conv, "own.*.*")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, k := range owns {
		parts := strings.Split(k, ".")
		r, _, err := getJSON[convRec](ctx, s.conv, "conv."+parts[2])
		if err == nil && r.OwnerHash == parts[1] {
			continue
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return n, err
		}
		if err := purge(ctx, s.conv, k); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
