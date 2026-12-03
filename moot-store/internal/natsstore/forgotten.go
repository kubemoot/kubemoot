package natsstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// forgottenPrefix starts the key of a forgotten record in the meta bucket, which lives as long as the
// Moot, has no expiry, and is read by no recall, list or export.
const forgottenPrefix = "forgot."

// forgottenRec is the whole of a forgotten record: when the erasure happened. The key is the keyed hash
// of the scope and the identifier; nothing of the fact is kept.
type forgottenRec struct {
	At time.Time `json:"at"`
}

func (s *Store) forgottenKey(fs fscope, id string) string {
	return forgottenPrefix + store.ForgottenKey(s.cfg, fs.kind, fs.key, id)
}

// recordForgotten leaves the forgotten record of an erased fact. It is idempotent and goes in before the
// fact is removed, so a crash leaves a record for a fact a retry then removes, never a fact erased with
// no record.
func (s *Store) recordForgotten(ctx context.Context, fs fscope, id string) error {
	b, err := json.Marshal(forgottenRec{At: s.now()})
	if err != nil {
		return err
	}
	if _, err := s.meta.Create(ctx, s.forgottenKey(fs, id), b); err != nil && !errors.Is(err, jetstream.ErrKeyExists) {
		return wrap(err)
	}
	return nil
}

func (s *Store) isForgotten(ctx context.Context, fs fscope, id string) (bool, error) {
	_, err := s.meta.Get(ctx, s.forgottenKey(fs, id))
	if errors.Is(err, jetstream.ErrKeyNotFound) {
		return false, nil
	}
	return err == nil, wrap(err)
}

// Forgotten returns the ids, of those asked about, the scope has a forgotten record for.
func (s *Store) Forgotten(ctx context.Context, ref store.ScopeRef, ids []string) ([]string, error) {
	if err := store.ValidateScope(ref); err != nil {
		return nil, err
	}
	fs := s.scopeOf(ref)
	out := []string{}
	for _, id := range ids {
		if err := store.ValidateID(id); err != nil {
			return nil, err
		}
		gone, err := s.isForgotten(ctx, fs, id)
		if err != nil {
			return nil, err
		}
		if gone {
			out = append(out, id)
		}
	}
	return out, nil
}
