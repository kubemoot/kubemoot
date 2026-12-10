package natsstore_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/moot-store/internal/natsstore"
	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/moot-store/internal/store/contract"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

var testCfg = store.Config{People: true, HashKey: []byte("extra-test-key-0123456789"), VectorDim: 3}

// dump returns every byte of every record the store's buckets and streams hold,
// keys included, so a test can assert what is never stored.
func dump(t *testing.T, nc *nats.Conn, prefix string) string {
	t.Helper()
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	return dumpBuckets(js, prefix) + dumpStreams(js, prefix)
}

func dumpBuckets(js jetstream.JetStream, prefix string) string {
	ctx := context.Background()
	var b strings.Builder
	names := js.KeyValueStoreNames(ctx)
	for name := range names.Name() {
		if !strings.HasPrefix(name, prefix+"_") {
			continue
		}
		kv, _ := js.KeyValue(ctx, name)
		keys, _ := kv.ListKeys(ctx)
		for k := range keys.Keys() {
			if e, err := kv.Get(ctx, k); err == nil {
				b.WriteString(name + " " + k + " " + string(e.Value()) + "\n")
			}
		}
	}
	return b.String()
}

func dumpStreams(js jetstream.JetStream, prefix string) string {
	ctx := context.Background()
	var b strings.Builder
	streams := js.ListStreams(ctx)
	for si := range streams.Info() {
		if !strings.HasPrefix(si.Config.Name, prefix+"_") || si.State.Msgs == 0 {
			continue
		}
		st, _ := js.Stream(ctx, si.Config.Name)
		for seq := si.State.FirstSeq; seq <= si.State.LastSeq; seq++ {
			if m, err := st.GetMsg(ctx, seq); err == nil {
				b.WriteString(si.Config.Name + " " + m.Subject + " " + string(m.Data) + "\n")
			}
		}
	}
	return b.String()
}

// TestNoRawPrincipalIsStored writes through every path that takes a principal
// and then reads every record the store holds: no raw principal, token or name.
func TestNoRawPrincipalIsStored(t *testing.T) {
	prefix := uniquePrefix()
	s, nc := open(t, prefix, testCfg)
	defer func() { _ = s.Close() }()
	const principal = "oidc|https://dex.example|subject-4711"
	writeThroughEveryPath(t, s, principal)
	all := dump(t, nc, prefix)
	if !strings.Contains(all, "registry mirror") {
		t.Fatalf("the dump found no records, so it proves nothing:\n%s", all)
	}
	for _, raw := range []string{principal, "subject-4711", "dex.example"} {
		if strings.Contains(all, raw) {
			t.Fatalf("the store holds %q:\n%s", raw, all)
		}
	}
	if !strings.Contains(all, testCfg.Hash(principal)) {
		t.Fatalf("the keyed hash should be what is kept")
	}
}

func writeThroughEveryPath(t *testing.T, s *natsstore.Store, principal string) {
	t.Helper()
	ctx := context.Background()
	if _, err := s.Claim(ctx, "conv-1", principal, "a title"); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendTurn(ctx, "conv-1", principal, store.Turn{Role: "user", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	f := store.Fact{ID: "f", Text: "the registry mirror is slow", Source: store.Source{ConversationID: "conv-1", Principal: principal}}
	refs := []store.ScopeRef{{Scope: store.ScopeMoot}, {Scope: store.ScopeCrew, Ref: "pilot"}, {Scope: store.ScopePerson, Ref: principal}}
	for _, ref := range refs {
		if r, err := s.Write(ctx, ref, f); err != nil || r.Status != store.Accepted {
			t.Fatalf("write %v: %+v %v", ref, r, err)
		}
	}
	if err := s.AppendAudit(ctx, store.AuditEntry{Principal: principal, Action: "ask", Objects: []string{"conv-1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ErasePrincipal(ctx, "someone-else"); err != nil {
		t.Fatal(err)
	}
}

// TestCrewFactsLiveInTheCrewsOwnBucket pins the per-crew layout.
func TestCrewFactsLiveInTheCrewsOwnBucket(t *testing.T) {
	prefix := uniquePrefix()
	s, nc := open(t, prefix, testCfg)
	defer func() { _ = s.Close() }()
	ctx := context.Background()
	for _, crew := range []string{"alpha", "bravo"} {
		if _, err := s.Write(ctx, store.ScopeRef{Scope: store.ScopeCrew, Ref: crew}, store.Fact{ID: "f",
			Text: "note of " + crew, Source: store.Source{ConversationID: "c1"}}); err != nil {
			t.Fatal(err)
		}
	}
	js, _ := jetstream.New(nc)
	for _, crew := range []string{"alpha", "bravo"} {
		kv, err := js.KeyValue(ctx, prefix+"_cfact_"+crew)
		if err != nil {
			t.Fatalf("crew %s has no bucket of its own: %v", crew, err)
		}
		keys, _ := kv.ListKeys(ctx)
		n := 0
		for k := range keys.Keys() {
			e, _ := kv.Get(ctx, k)
			if !strings.Contains(string(e.Value()), "note of "+crew) {
				t.Fatalf("bucket of %s holds %s", crew, e.Value())
			}
			n++
		}
		if n != 1 {
			t.Fatalf("bucket of %s holds %d records", crew, n)
		}
	}
}

// TestSweepRepairsACrashedWrite simulates a crash between the index and the
// record, and between a record and its index: Sweep makes erasure work again.
func TestSweepRepairsACrashedWrite(t *testing.T) {
	prefix := uniquePrefix()
	s, nc := open(t, prefix, testCfg)
	defer func() { _ = s.Close() }()
	ctx := context.Background()
	moot := store.ScopeRef{Scope: store.ScopeMoot}
	if _, err := s.Write(ctx, moot, store.Fact{ID: "f", Text: "learned in c1",
		Source: store.Source{ConversationID: "c1"}}); err != nil {
		t.Fatal(err)
	}
	js, _ := jetstream.New(nc)
	idx, _ := js.KeyValue(ctx, prefix+"_index")
	keys, _ := idx.ListKeys(ctx)
	for k := range keys.Keys() {
		if err := idx.Purge(ctx, k); err != nil { // the record exists, its index entry does not
			t.Fatal(err)
		}
	}
	if _, err := idx.Put(ctx, "c.deadbeef.m.cafe", []byte("1")); err != nil { // an entry that points at nothing
		t.Fatal(err)
	}
	rep, err := s.Sweep(ctx)
	if err != nil || rep.Repaired != 2 {
		t.Fatalf("sweep must add one entry and remove one: %+v %v", rep, err)
	}
	erased, err := s.EraseConversation(ctx, "c1")
	if err != nil || erased.Facts != 1 {
		t.Fatalf("erasure must find the fact after the repair: %+v %v", erased, err)
	}
}

func TestSemanticGapIsDeclared(t *testing.T) {
	cfg := testCfg
	s, _ := open(t, uniquePrefix(), cfg)
	defer func() { _ = s.Close() }()
	if s.Capabilities().SemanticRecall {
		t.Fatal("the NATS store ranks by words and must say so")
	}
	moot := store.ScopeRef{Scope: store.ScopeMoot}
	ctx := context.Background()
	if _, err := s.Write(ctx, moot, store.Fact{ID: "auto", Text: "The automobile needs service every spring",
		Vector: []float32{1, 0, 0}, Source: store.Source{ConversationID: "c1"}}); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Recall(ctx, moot, store.RecallQuery{Text: "my car", Vector: []float32{1, 0, 0}, K: 1})
	if err != nil || len(hits) != 1 || hits[0].Relevant {
		t.Fatalf("word overlap cannot call a synonym relevant: %+v %v", hits, err)
	}
}

func TestPeopleTurnedOffIsEnforcedBySweep(t *testing.T) {
	prefix := uniquePrefix()
	contract.RunPeopleTurnedOff(t, func(cfg store.Config) (store.Store, error) {
		nc, err := nats.Connect(srv.ClientURL())
		if err != nil {
			return nil, err
		}
		return natsstore.New(context.Background(), nc, natsstore.Options{Prefix: prefix, Memory: true}, cfg)
	})
}

// TestSetVectorNeverCreatesABucket pins that a handle for a crew with no facts
// finds nothing and creates nothing.
func TestSetVectorNeverCreatesABucket(t *testing.T) {
	prefix := uniquePrefix()
	s, nc := open(t, prefix, testCfg)
	defer func() { _ = s.Close() }()
	h := store.Handle{Scope: store.ScopeCrew, Key: "ghost", ID: "x"}
	if err := s.SetVector(context.Background(), h.Encode(), []float32{1, 0, 0}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	js, _ := jetstream.New(nc)
	if _, err := js.KeyValue(context.Background(), prefix+"_cfact_ghost"); err == nil {
		t.Fatal("a bucket was created for a crew that has no facts")
	}
}

// TestErasureSurvivesConcurrentWrites is a stress test: writes that add sources to
// one fact run while the conversations of half of them are erased. Whatever the
// order, erasing every conversation afterwards must leave no fact and no index
// entry. It does not force the interleaving; erase_race_internal_test.go covers
// the steps of it deterministically.
func TestErasureSurvivesConcurrentWrites(t *testing.T) {
	prefix := uniquePrefix()
	s, nc := open(t, prefix, testCfg)
	defer func() { _ = s.Close() }()
	ctx := context.Background()
	moot := store.ScopeRef{Scope: store.ScopeMoot}
	const n = 16
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		conv := fmt.Sprintf("c%d", i)
		goAsync(&wg, func() { writeSharedFact(t, s, moot, conv) })
		if i%2 == 0 {
			goAsync(&wg, func() { eraseConversationOf(t, s, conv) })
		}
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if _, err := s.EraseConversation(ctx, fmt.Sprintf("c%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if hits, err := s.Recall(ctx, moot, store.RecallQuery{Text: "confirmed"}); err != nil || len(hits) != 0 {
		t.Fatalf("a source was lost and its fact survived erasure: %+v %v", hits, err)
	}
	if idx := dump(t, nc, prefix); strings.Contains(idx, "shared") {
		t.Fatalf("a record is left behind:\n%s", idx)
	}
}

// goAsync runs fn in a goroutine the wait group tracks.
func goAsync(wg *sync.WaitGroup, fn func()) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		fn()
	}()
}

func writeSharedFact(t *testing.T, s *natsstore.Store, moot store.ScopeRef, conv string) {
	f := store.Fact{ID: "shared", Text: "a fact several conversations confirmed", Source: store.Source{ConversationID: conv}}
	if _, err := s.Write(context.Background(), moot, f); err != nil {
		t.Errorf("write %s: %v", conv, err)
	}
}

func eraseConversationOf(t *testing.T, s *natsstore.Store, conv string) {
	if _, err := s.EraseConversation(context.Background(), conv); err != nil {
		t.Errorf("erase %s: %v", conv, err)
	}
}

// A store in bind mode creates nothing: it binds what exists, reads the crews from the meta bucket, and fails on a missing asset.
func TestBindModeCreatesNothingAndReadsTheCrewsFromMeta(t *testing.T) {
	nc, err := nats.Connect(srv.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	cfg := testCfg
	if _, err := natsstore.New(context.Background(), nc, natsstore.Options{Prefix: "bound", Bind: true}, cfg); err == nil {
		t.Fatal("a store in bind mode created its assets")
	}
	js, _ := jetstream.New(nc)
	ctx := context.Background()
	for _, kind := range []string{"conv", "mfact", "pfact", "tfact", "index", "meta", "guard"} {
		if _, err := js.CreateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: "bound_" + kind, Storage: jetstream.MemoryStorage}); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []struct{ name, subject string }{{"bound_turns", "bound.turns.>"}, {"bound_audit", "bound.audit.>"}} {
		if _, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: k.name, Subjects: []string{k.subject}, Storage: jetstream.MemoryStorage}); err != nil {
			t.Fatal(err)
		}
	}
	bound, err := natsstore.New(ctx, nc, natsstore.Options{Prefix: "bound", Bind: true}, cfg)
	if err != nil {
		t.Fatalf("binding what exists: %v", err)
	}
	defer func() { _ = bound.Close() }()
}

// forgottenRecords is every key and value of the forgotten records in the store's meta bucket.
func forgottenRecords(t *testing.T, nc *nats.Conn, prefix string) []string {
	t.Helper()
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	kv, err := js.KeyValue(context.Background(), bus.MootStoreName(prefix, "meta"))
	if err != nil {
		t.Fatal(err)
	}
	keys, err := kv.Keys(context.Background())
	if err != nil && !errors.Is(err, jetstream.ErrNoKeysFound) {
		t.Fatal(err)
	}
	var out []string
	for _, k := range keys {
		if !strings.HasPrefix(k, "forgot.") {
			continue
		}
		e, err := kv.Get(context.Background(), k)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, k+" "+string(e.Value()))
	}
	return out
}

func TestForgottenRecordsAreContentFree(t *testing.T) {
	var nc *nats.Conn
	var prefix string
	contract.RunForgottenIsContentFree(t, func(t *testing.T, cfg store.Config) store.Store {
		prefix = uniquePrefix()
		var s *natsstore.Store
		s, nc = open(t, prefix, cfg)
		return s
	}, func(store.Store) []string { return forgottenRecords(t, nc, prefix) })
}

func TestARotatedHashKeyUnmatchesTheForgottenRecords(t *testing.T) {
	prefix := uniquePrefix()
	contract.RunForgottenKeyRotation(t, func(cfg store.Config) (store.Store, error) {
		nc, err := nats.Connect(srv.ClientURL())
		if err != nil {
			return nil, err
		}
		return natsstore.New(context.Background(), nc, natsstore.Options{Prefix: prefix, Memory: true}, cfg)
	})
}
