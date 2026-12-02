package contract

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// RunPinned checks that a Moot's embedding dimension is pinned at creation:
// opening the same data again with another dimension is refused, and with the
// same dimension is accepted. open opens the backend's one data set with cfg.
func RunPinned(t *testing.T, open func(cfg store.Config) (store.Store, error)) {
	cfg := store.Config{HashKey: []byte("contract-test-key-0123456789"), VectorDim: Dim}
	first, err := open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	again, err := open(cfg)
	if err != nil {
		t.Fatalf("the same dimension must open: %v", err)
	}
	defer func() { _ = again.Close() }()
	cfg.VectorDim = Dim + 1
	if s, err := open(cfg); !errors.Is(err, store.ErrDimensionPinned) {
		if s != nil {
			_ = s.Close()
		}
		t.Fatalf("another dimension must be refused as pinned, got %v", err)
	}
	if caps := first.Capabilities(); caps.VectorDim != Dim {
		t.Fatalf("capabilities declare the pinned dimension: %+v", caps)
	}
}

// RunPeopleTurnedOff checks what happens when the installer turns people data off
// after it was on: the next sweep removes the conversations idle past the hot window
// and every person's facts, which their longer retention had not yet run out.
func RunPeopleTurnedOff(t *testing.T, open func(cfg store.Config) (store.Store, error)) {
	clk := &Clock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	cfg := store.Config{People: true, ConversationRetention: 30 * 24 * time.Hour, PersonFactRetention: 30 * 24 * time.Hour,
		HashKey: []byte("contract-test-key-0123456789"), VectorDim: Dim, Now: clk.Now}
	on, err := open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	seedPeopleData(t, on)
	_ = on.Close()
	clk.Advance(25 * time.Hour)
	cfg.People = false
	off, err := open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = off.Close() }()
	rep, err := off.Sweep(context.Background())
	if err != nil || rep.Expired < 2 {
		t.Fatalf("the sweep must remove the idle conversation and the person fact: %+v %v", rep, err)
	}
	checkPeopleGone(t, off)
}

func seedPeopleData(t *testing.T, s store.Store) {
	ctx := context.Background()
	if _, err := s.Claim(ctx, "c1", alice, "t"); err != nil {
		t.Fatal(err)
	}
	for ref, f := range map[store.ScopeRef]store.Fact{
		personRef(alice): bare("p", "alice prefers terse answers"),
		moot:             bare("m", "the registry mirror is slow"),
	} {
		if _, err := s.Write(ctx, ref, f); err != nil {
			t.Fatal(err)
		}
	}
}

func checkPeopleGone(t *testing.T, s store.Store) {
	ctx := context.Background()
	if _, err := s.GetConversation(ctx, "c1", alice); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the conversation must be gone: %v", err)
	}
	if hits, err := s.Recall(ctx, personRef(alice), store.RecallQuery{Text: "terse"}); err != nil || len(hits) != 0 {
		t.Fatalf("the person's facts must be gone: %+v %v", hits, err)
	}
	if hits, err := s.Recall(ctx, moot, store.RecallQuery{Text: "registry"}); err != nil || len(hits) != 1 {
		t.Fatalf("the project's facts stay: %+v %v", hits, err)
	}
}
