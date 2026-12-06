package natsstore

import (
	"context"
	"errors"
	"testing"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

func raceStore(t *testing.T) *Store {
	t.Helper()
	cfg := store.Config{People: true, HashKey: []byte("race-test-key-0123456789"), VectorDim: 3}
	s, err := New(context.Background(), testConn(t), Options{Prefix: "race"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func indexExists(t *testing.T, s *Store, key string) bool {
	t.Helper()
	keys, err := listKeys(context.Background(), s.index, ">")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if k == key {
			return true
		}
	}
	return false
}

// A source a write added after the erasure read the fact is not left without its index
// entry: the stale-entry delete reads the fact again and reports the match.
func TestStaleEntryDeleteSeesASourceAddedAfterTheRead(t *testing.T) {
	s := raceStore(t)
	ctx := context.Background()
	moot := store.ScopeRef{Scope: store.ScopeMoot}
	f := store.Fact{ID: "f", Text: "t", Source: store.Source{ConversationID: "c1"}}
	if _, err := s.Write(ctx, moot, f); err != nil {
		t.Fatal(err)
	}
	fs := s.scopeOf(moot)
	kv, err := s.bucket(ctx, fs)
	if err != nil {
		t.Fatal(err)
	}
	key := fs.factKey("f")
	idx := "c." + tok("c1") + "." + fs.id() + "." + tok("f")
	if !indexExists(t, s, idx) {
		t.Fatalf("no index entry %s", idx)
	}
	matchC1 := func(x store.SourceRecord) bool { return x.ConversationID == "c1" }
	done, err := s.dropStaleEntry(ctx, kv, key, idx, matchC1)
	if err != nil || done {
		t.Fatalf("a fact that holds the source was called stale: done=%v err=%v", done, err)
	}
	matchOther := func(x store.SourceRecord) bool { return x.ConversationID == "c2" }
	if !indexExists(t, s, idx) {
		t.Fatal("the entry of a source the fact holds was left deleted")
	}
	if done, err = s.dropStaleEntry(ctx, kv, key, idx, matchOther); err != nil || !done {
		t.Fatalf("a fact without the source was kept: done=%v err=%v", done, err)
	}
	if indexExists(t, s, idx) {
		t.Fatal("a stale entry was left")
	}
}

// An index entry whose fact is gone is removed; one whose fact holds a matching source is
// followed through to the drop, and nothing is left of either.
func TestDropFromFactClearsAnOrphanAndDropsAHeldSource(t *testing.T) {
	s := raceStore(t)
	ctx := context.Background()
	moot := store.ScopeRef{Scope: store.ScopeMoot}
	fs := s.scopeOf(moot)
	match := func(x store.SourceRecord) bool { return x.ConversationID == "c1" }
	orphan := "c." + tok("c1") + "." + fs.id() + "." + tok("ghost")
	if _, err := s.index.Put(ctx, orphan, []byte("1")); err != nil {
		t.Fatal(err)
	}
	var rep store.EraseReport
	if err := s.dropFromFact(ctx, orphan, fs.id(), tok("ghost"), match, &rep); err != nil || indexExists(t, s, orphan) {
		t.Fatalf("orphan entry: err=%v", err)
	}
	if _, err := s.Write(ctx, moot, store.Fact{ID: "f", Text: "t", Source: store.Source{ConversationID: "c1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write(ctx, moot, store.Fact{ID: "f", Text: "t", Source: store.Source{ConversationID: "c2"}}); err != nil {
		t.Fatal(err)
	}
	idx := "c." + tok("c1") + "." + fs.id() + "." + tok("f")
	if err := s.dropFromFact(ctx, idx, fs.id(), tok("f"), match, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.SourcesDropped != 1 || indexExists(t, s, idx) {
		t.Fatalf("report %+v, entry left: %v", rep, indexExists(t, s, idx))
	}
	if !indexExists(t, s, "c."+tok("c2")+"."+fs.id()+"."+tok("f")) {
		t.Fatal("the entry of the remaining source is gone")
	}
}

// Deleting the entries of a dropped source puts back the entries of the sources the fact holds.
func TestDelIndexKeepLiveRestoresTheEntriesOfLiveSources(t *testing.T) {
	s := raceStore(t)
	ctx := context.Background()
	moot := store.ScopeRef{Scope: store.ScopeMoot}
	if _, err := s.Write(ctx, moot, store.Fact{ID: "f", Text: "t", Source: store.Source{ConversationID: "c1"}}); err != nil {
		t.Fatal(err)
	}
	fs := s.scopeOf(moot)
	kv, err := s.bucket(ctx, fs)
	if err != nil {
		t.Fatal(err)
	}
	live := indexKeys([]store.SourceRecord{{ConversationID: "c1"}}, fs, tok("f"))
	if err := s.delIndexKeepLive(ctx, kv, fs, fs.factKey("f"), live); err != nil {
		t.Fatal(err)
	}
	if !indexExists(t, s, live[0]) {
		t.Fatal("the entry of a live source was left deleted")
	}
	other := indexKeys([]store.SourceRecord{{ConversationID: "c9"}}, fs, tok("f"))
	if _, err := s.index.Put(ctx, other[0], []byte("1")); err != nil {
		t.Fatal(err)
	}
	if err := s.delIndexKeepLive(ctx, kv, fs, fs.factKey("f"), other); err != nil || indexExists(t, s, other[0]) {
		t.Fatalf("the entry of a dropped source stayed: %v", err)
	}
	if err := s.delIndexKeepLive(ctx, kv, fs, fs.factKey("gone"), live); err != nil || indexExists(t, s, live[0]) {
		t.Fatalf("a fact that is gone keeps its entries: %v", err)
	}
}

// A write refused by its mode after its index entries went in takes them back: a missing fact leaves none, and
// a live fact keeps the entries its own sources need.
func TestARefusedModeWriteLeavesNoOrphanIndexEntry(t *testing.T) {
	s := raceStore(t)
	ctx := context.Background()
	moot := store.ScopeRef{Scope: store.ScopeMoot}
	fs := s.scopeOf(moot)
	kv, err := s.bucket(ctx, fs)
	if err != nil {
		t.Fatal(err)
	}
	src := store.SourceRecord{ConversationID: "loser"}
	entry := indexKeys([]store.SourceRecord{src}, fs, tok("ghost"))[0]
	if err := s.putIndex(ctx, []string{entry}); err != nil {
		t.Fatal(err)
	}
	if err := s.abandonWrite(ctx, kv, fs, "ghost", src, store.ErrNotFound); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the refusal is returned: %v", err)
	}
	if indexExists(t, s, entry) {
		t.Fatal("an edit that found no fact left its index entry behind")
	}
	// A fact that is there, from the same conversation, keeps its own entry when an add of it is refused.
	if _, err := s.Write(ctx, moot, store.Fact{ID: "live", Text: "t", Source: store.Source{ConversationID: "same"}}); err != nil {
		t.Fatal(err)
	}
	same := store.SourceRecord{ConversationID: "same"}
	own := indexKeys([]store.SourceRecord{same}, fs, tok("live"))[0]
	if err := s.abandonWrite(ctx, kv, fs, "live", same, store.ErrExists); !errors.Is(err, store.ErrExists) {
		t.Fatal(err)
	}
	if !indexExists(t, s, own) {
		t.Fatal("the refusal removed the index entry the live fact needs")
	}
	other := errors.New("unrelated")
	if err := s.abandonWrite(ctx, kv, fs, "live", same, other); err != other {
		t.Fatalf("another error passes through untouched: %v", err)
	}
}
