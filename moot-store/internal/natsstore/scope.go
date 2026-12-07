package natsstore

import (
	"context"
	"errors"
	"strings"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// fscope is a memory scope as this store keys it: key is the crew name for a
// crew, the keyed hash of the principal for a person and a token of the
// reference for a trial, empty for the Moot.
type fscope struct {
	kind store.Scope
	key  string
}

func (s *Store) scopeOf(ref store.ScopeRef) fscope {
	if ref.Scope == store.ScopePerson {
		return fscope{kind: store.ScopePerson, key: s.cfg.Hash(ref.Ref)}
	}
	if ref.Scope == store.ScopeTrial {
		return fscope{kind: store.ScopeTrial, key: tok(ref.Ref)}
	}
	return fscope{kind: ref.Scope, key: ref.Ref}
}

// id is the scope as one index token: m, c-<crew>, p-<hash> or t-<token>.
func (f fscope) id() string {
	switch f.kind {
	case store.ScopeCrew:
		return "c-" + f.key
	case store.ScopePerson:
		return "p-" + f.key
	case store.ScopeTrial:
		return "t-" + f.key
	}
	return "m"
}

// scopeFromID reverses id.
func scopeFromID(id string) (fscope, bool) {
	if id == "m" {
		return fscope{kind: store.ScopeMoot}, true
	}
	kind, key, ok := strings.Cut(id, "-")
	if !ok || key == "" {
		return fscope{}, false
	}
	switch kind {
	case "c":
		return fscope{kind: store.ScopeCrew, key: key}, true
	case "p":
		return fscope{kind: store.ScopePerson, key: key}, true
	case "t":
		return fscope{kind: store.ScopeTrial, key: key}, true
	}
	return fscope{}, false
}

// keyPrefix is what precedes a fact token in this scope's bucket.
func (f fscope) keyPrefix() string {
	if f.kind == store.ScopePerson || f.kind == store.ScopeTrial {
		return f.key + ".f."
	}
	return "f."
}

func (f fscope) factKey(id string) string { return f.keyPrefix() + tok(id) }

func (f fscope) listFilter() string { return f.keyPrefix() + "*" }

func (s *Store) bucket(ctx context.Context, f fscope) (jetstream.KeyValue, error) {
	switch f.kind {
	case store.ScopeCrew:
		return s.crewFacts(ctx, f.key)
	case store.ScopePerson:
		return s.pfact, nil
	case store.ScopeTrial:
		return s.tfact, nil
	}
	return s.mfact, nil
}

// indexKeys are the provenance index entries of one fact: one per
// conversation and one per principal it came from.
func indexKeys(sources []store.SourceRecord, f fscope, factTok string) []string {
	var out []string
	for _, src := range sources {
		if src.ConversationID != "" {
			out = append(out, "c."+tok(src.ConversationID)+"."+f.id()+"."+factTok)
		}
		if src.PrincipalHash != "" {
			out = append(out, "p."+src.PrincipalHash+"."+f.id()+"."+factTok)
		}
	}
	return out
}

func (s *Store) putIndex(ctx context.Context, keys []string) error {
	for _, k := range keys {
		if _, err := s.index.Put(ctx, k, []byte("1")); err != nil {
			return wrap(err)
		}
	}
	return nil
}

func (s *Store) delIndex(ctx context.Context, keys []string) error {
	for _, k := range keys {
		if err := purge(ctx, s.index, k); err != nil {
			return err
		}
	}
	return nil
}

// delIndexKeepLive removes index entries of sources a fact lost, then reads the
// fact again and puts back the entries of every source it holds. A write puts
// its entries in before the fact and again after it, so a write that landed
// between the decision and the delete would otherwise leave a source whose
// entry is gone, and a later erasure would not find it.
func (s *Store) delIndexKeepLive(ctx context.Context, kv jetstream.KeyValue, fs fscope, factKey string,
	keys []string) error {
	if err := s.delIndex(ctx, keys); err != nil {
		return err
	}
	f, _, err := getJSON[factRec](ctx, kv, factKey)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.putIndex(ctx, indexKeys(f.Sources, fs, tok(f.ID)))
}

// existingBucket is bucket for a request that must not create one: a crew that
// has no bucket has no facts.
func (s *Store) existingBucket(ctx context.Context, f fscope) (jetstream.KeyValue, error) {
	if f.kind != store.ScopeCrew {
		return s.bucket(ctx, f)
	}
	s.mu.Lock()
	kv, ok := s.crew[f.key]
	s.mu.Unlock()
	if ok {
		return kv, nil
	}
	kv, err := s.js.KeyValue(ctx, s.bucketName("cfact", f.key))
	if errors.Is(err, jetstream.ErrBucketNotFound) {
		return nil, store.ErrNotFound
	}
	return kv, wrap(err)
}
