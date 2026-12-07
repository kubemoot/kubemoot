// Package natsstore implements the Moot store contract on NATS JetStream: KV
// buckets for records and indexes, streams for turns, audit and fitness. It is
// the default store and the only one deployed in 0.98.
//
// KV offers lookup by key and nothing else, so this store keeps its own
// secondary indexes, scans for recall and list, and keeps retention soft (a
// record carries its own expiry, reads hide expired records and Sweep removes
// them). It is a try-out store: fine at small size, linear above it. Every
// multi-key write puts the index entries before the record, so a crash leaves
// a stray index entry (harmless, repaired by Sweep) and never a record that
// erasure cannot find.
//
// Durable data is per crew where it is crew scoped: each crew has its own fact
// bucket and fitness stream, named <prefix>_<kind>_<crew>, so the layout
// matches the per-crew confinement of the namespace's NATS account. A crew
// name is a DNS label and never holds an underscore, so a name cannot collide
// with another kind.
package natsstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

// DefaultPrefix names this store's buckets and streams.
const DefaultPrefix = bus.MootStorePrefix

// Options are the deployment choices of the NATS store.
type Options struct {
	// Prefix isolates one store's buckets, streams and subjects from another's
	// in the same account. Empty means DefaultPrefix, the one the operator makes assets for
	// and grants (a store in Bind mode has no other).
	Prefix string
	// Memory selects memory storage (tests). Default is file storage.
	Memory bool
	// Replicas is the JetStream replica count; zero means one.
	Replicas int
	// Bind makes the store bind its streams and buckets and never create one: the operator made them (an account's
	// store user holds no right to create) and a missing one is an error. The crews come from the meta bucket's
	// "crew.<name>" keys the operator writes, since the user may list no bucket.
	Bind bool
}

// Store is the NATS implementation.
type Store struct {
	cfg    store.Config
	nc     *nats.Conn
	js     jetstream.JetStream
	opt    Options
	conv   jetstream.KeyValue // conv.<id>: record; own.<owner>.<id>: owner index
	mfact  jetstream.KeyValue // Moot facts
	pfact  jetstream.KeyValue // person facts, <hash>.f.<id>
	tfact  jetstream.KeyValue // trial facts, <token>.f.<id>
	index  jetstream.KeyValue // provenance index: c.<conversation>.<scope>.<id>, p.<hash>.<scope>.<id>
	meta   jetstream.KeyValue // pinned embedding dimension
	guards jetstream.KeyValue // fitness idempotency
	turns  jetstream.Stream
	audit  jetstream.Stream

	mu   sync.Mutex
	crew map[string]jetstream.KeyValue
	fit  map[string]jetstream.Stream
}

// New opens the store on an existing connection and pins the Moot's embedding
// dimension (store.ErrDimensionPinned when it was pinned to another value).
func New(ctx context.Context, nc *nats.Conn, opt Options, cfg store.Config) (*Store, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	js, err := jetstream.New(nc)
	if err != nil {
		return nil, wrap(err)
	}
	if opt.Prefix == "" {
		opt.Prefix = DefaultPrefix
	}
	s := &Store{cfg: cfg.WithDefaults(), nc: nc, js: js, opt: opt,
		crew: map[string]jetstream.KeyValue{}, fit: map[string]jetstream.Stream{}}
	if err := s.open(ctx); err != nil {
		return nil, err
	}
	return s, s.pinDimension(ctx)
}

func (s *Store) storage() jetstream.StorageType {
	if s.opt.Memory {
		return jetstream.MemoryStorage
	}
	return jetstream.FileStorage
}

func (s *Store) replicas() int {
	if s.opt.Replicas > 0 {
		return s.opt.Replicas
	}
	return 1
}

func (s *Store) bucketName(kind string, crew ...string) string {
	return bus.MootStoreName(s.opt.Prefix, kind, crew...)
}

func (s *Store) createKV(ctx context.Context, name string) (jetstream.KeyValue, error) {
	if s.opt.Bind {
		kv, err := s.js.KeyValue(ctx, name)
		return kv, wrap(err)
	}
	kv, err := s.js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{
		Bucket: name, Storage: s.storage(), Replicas: s.replicas(),
	})
	return kv, wrap(err)
}

func (s *Store) createStream(ctx context.Context, name, subject string, appendOnly bool) (jetstream.Stream, error) {
	if s.opt.Bind {
		st, err := s.js.Stream(ctx, name)
		return st, wrap(err)
	}
	st, err := s.js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name: name, Subjects: []string{subject}, Storage: s.storage(), Replicas: s.replicas(),
		DenyDelete: appendOnly, DenyPurge: appendOnly,
	})
	return st, wrap(err)
}

func (s *Store) open(ctx context.Context) error {
	buckets := []struct {
		dst  *jetstream.KeyValue
		kind string
	}{
		{&s.conv, "conv"}, {&s.mfact, "mfact"}, {&s.pfact, "pfact"}, {&s.tfact, "tfact"},
		{&s.index, "index"}, {&s.meta, "meta"}, {&s.guards, "guard"},
	}
	for _, b := range buckets {
		kv, err := s.createKV(ctx, s.bucketName(b.kind))
		if err != nil {
			return err
		}
		*b.dst = kv
	}
	var err error
	if s.turns, err = s.createStream(ctx, s.opt.Prefix+"_turns", s.opt.Prefix+".turns.>", false); err != nil {
		return err
	}
	// Append-only by stream configuration: the contract has no way to change audit.
	s.audit, err = s.createStream(ctx, s.opt.Prefix+"_audit", s.opt.Prefix+".audit.>", true)
	return err
}

const metaDimKey = "vector_dim"

func (s *Store) pinDimension(ctx context.Context) error {
	want := []byte(strconv.Itoa(s.cfg.VectorDim))
	if _, err := s.meta.Create(ctx, metaDimKey, want); err == nil {
		return nil
	} else if !errors.Is(err, jetstream.ErrKeyExists) {
		return wrap(err)
	}
	e, err := s.meta.Get(ctx, metaDimKey)
	if err != nil {
		return wrap(err)
	}
	if string(e.Value()) != string(want) {
		return store.ErrDimensionPinned
	}
	return nil
}

// crewFacts is the crew's own fact bucket, created on first use.
func (s *Store) crewFacts(ctx context.Context, crew string) (jetstream.KeyValue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if kv, ok := s.crew[crew]; ok {
		return kv, nil
	}
	kv, err := s.createKV(ctx, s.bucketName("cfact", crew))
	if err != nil {
		return nil, err
	}
	s.crew[crew] = kv
	return kv, nil
}

// crewFitness is the crew's own fitness stream, created on first use.
func (s *Store) crewFitness(ctx context.Context, crew string) (jetstream.Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.fit[crew]; ok {
		return st, nil
	}
	st, err := s.createStream(ctx, s.bucketName("fit", crew), s.opt.Prefix+".fit."+crew+".>", false)
	if err != nil {
		return nil, err
	}
	s.fit[crew] = st
	return st, nil
}

// crewNames lists the crews that have a fact bucket, from the account.
func (s *Store) crewNames(ctx context.Context) ([]string, error) {
	if s.opt.Bind {
		keys, err := listKeys(ctx, s.meta, strings.TrimSuffix(bus.MootStoreCrewKeyPrefix, ".")+".*")
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(keys))
		for _, k := range keys {
			out = append(out, strings.TrimPrefix(k, bus.MootStoreCrewKeyPrefix))
		}
		return out, nil
	}
	prefix := s.bucketName("cfact") + "_"
	var out []string
	names := s.js.KeyValueStoreNames(ctx)
	for n := range names.Name() {
		if crew, ok := strings.CutPrefix(n, prefix); ok {
			out = append(out, crew)
		}
	}
	return out, wrap(names.Error())
}

func (s *Store) now() time.Time { return s.cfg.Clock() }

// Capabilities declares word-overlap recall.
func (s *Store) Capabilities() store.Capabilities {
	return store.Capabilities{SemanticRecall: false, VectorDim: s.cfg.VectorDim, People: s.cfg.People}
}

// Close closes the connection.
func (s *Store) Close() error { s.nc.Close(); return nil }

func tok(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:16])
}

func wrap(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, nats.ErrConnectionClosed) || errors.Is(err, nats.ErrTimeout) || errors.Is(err,
		nats.ErrNoResponders) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, jetstream.ErrJetStreamNotEnabled) ||
		errors.Is(err, nats.ErrDisconnected) || errors.Is(err, nats.ErrConnectionDraining) {
		return errors.Join(store.ErrUnavailable, err)
	}
	return err
}

func expired(t, now time.Time) bool { return !t.IsZero() && !t.After(now) }

// isConflict reports a lost compare-and-set race.
func isConflict(err error) bool {
	return errors.Is(err, jetstream.ErrKeyExists) || strings.Contains(err.Error(), "wrong last sequence")
}

func getJSON[T any](ctx context.Context, kv jetstream.KeyValue, key string) (v T, rev uint64, err error) {
	e, err := kv.Get(ctx, key)
	if err != nil {
		if errors.Is(err, jetstream.ErrKeyNotFound) || errors.Is(err, jetstream.ErrKeyDeleted) {
			return v, 0, store.ErrNotFound
		}
		return v, 0, wrap(err)
	}
	if err := json.Unmarshal(e.Value(), &v); err != nil {
		return v, 0, err
	}
	return v, e.Revision(), nil
}

// maxCASAttempts bounds a compare-and-set retry loop.
const maxCASAttempts = 20

var errContention = errors.New("natsstore: update contention")

// updateJSON does a compare-and-set read-modify-write on an existing key. fn
// returns false to leave the record as it is.
func updateJSON[T any](ctx context.Context, kv jetstream.KeyValue, key string, fn func(*T) bool) error {
	for i := 0; i < maxCASAttempts; i++ {
		v, rev, err := getJSON[T](ctx, kv, key)
		if err != nil {
			return err
		}
		if !fn(&v) {
			return nil
		}
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		if _, err = kv.Update(ctx, key, b, rev); err == nil {
			return nil
		} else if !isConflict(err) {
			return wrap(err)
		}
	}
	return errContention
}

func listKeys(ctx context.Context, kv jetstream.KeyValue, filter string) ([]string, error) {
	l, err := kv.ListKeysFiltered(ctx, filter)
	if err != nil {
		return nil, wrap(err)
	}
	var keys []string
	for k := range l.Keys() {
		keys = append(keys, k)
	}
	// Stop reports an already finished listing as an error; the keys are all in.
	_ = l.Stop()
	return keys, nil
}

// purge removes a key and tolerates it being gone.
func purge(ctx context.Context, kv jetstream.KeyValue, key string) error {
	if err := kv.Purge(ctx, key); err != nil && !errors.Is(err, jetstream.ErrKeyNotFound) {
		return wrap(err)
	}
	return nil
}

// readSubject returns every message of a stream matching filter, oldest first.
func readSubject(ctx context.Context, st jetstream.Stream, filter string) ([]*jetstream.RawStreamMsg, error) {
	cons, err := st.CreateConsumer(ctx, jetstream.ConsumerConfig{
		FilterSubject: filter, AckPolicy: jetstream.AckNonePolicy, InactiveThreshold: 30 * time.Second,
	})
	if err != nil {
		return nil, wrap(err)
	}
	info, err := cons.Info(ctx)
	if err != nil {
		return nil, wrap(err)
	}
	var out []*jetstream.RawStreamMsg
	if info.NumPending == 0 {
		return out, nil
	}
	batch, err := cons.Fetch(int(info.NumPending), jetstream.FetchMaxWait(5*time.Second))
	if err != nil {
		return nil, wrap(err)
	}
	for m := range batch.Messages() {
		out = append(out, &jetstream.RawStreamMsg{Subject: m.Subject(), Data: m.Data()})
	}
	return out, wrap(batch.Error())
}

// Ping reports whether the connection to NATS is up. It is the readiness
// check, not part of the data contract.
func (s *Store) Ping(_ context.Context) error {
	if s.nc.Status() != nats.CONNECTED {
		return store.ErrUnavailable
	}
	return nil
}
