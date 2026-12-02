package contract

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

func claimRace(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	const n = 25
	res := make([]store.ClaimResult, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r, err := h.s.Claim(h.ctx, "conv-race", fmt.Sprintf("user-%d", i), "t")
			if err != nil {
				t.Errorf("claim %d: %v", i, err)
			}
			res[i] = r
		}(i)
	}
	wg.Wait()
	winners := 0
	for i, r := range res {
		if r.Won {
			winners++
		}
		if r.Owned != r.Won {
			t.Fatalf("claimant %d: owned=%v won=%v (distinct owners, so only the winner owns)", i, r.Owned, r.Won)
		}
	}
	if winners != 1 {
		t.Fatalf("want exactly one winner, got %d", winners)
	}
}

func appendGet(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.claim("c1", alice)
	h.must(h.s.AppendTurn(h.ctx, "c1", alice, store.Turn{Role: roleUser, Text: "hello"}))
	h.clk.Advance(time.Second)
	h.must(h.s.AppendTurn(h.ctx, "c1", alice, store.Turn{Role: "crew", Text: "hi there", Crew: pilot}))
	c, err := h.s.GetConversation(h.ctx, "c1", alice)
	h.must(err)
	if c.Title != "c1" || len(c.Turns) != 2 || c.Turns[0].Text != "hello" || c.Turns[1].Text != "hi there" ||
		c.Turns[1].Crew != pilot {
		t.Fatalf("unexpected conversation %+v", c)
	}
	if !c.Turns[0].At.Before(c.Turns[1].At) {
		t.Fatalf("turn times not ordered: %v %v", c.Turns[0].At, c.Turns[1].At)
	}
	onlyTheOwner(h)
	awkwardIDs(h)
}

// onlyTheOwner pins that every operation on a conversation answers a non-owner
// as it answers a missing conversation.
func onlyTheOwner(h *harness) {
	h.wantNotFound("c1", "mallory", "non-owner get")
	h.wantNotFound("missing", alice, "missing get")
	turn := store.Turn{Role: roleUser, Text: "x"}
	if err := h.s.AppendTurn(h.ctx, "c1", "mallory", turn); !errors.Is(err, store.ErrNotFound) {
		h.t.Fatalf("non-owner append: want ErrNotFound, got %v", err)
	}
	if r, err := h.s.Claim(h.ctx, "c1", "mallory", "x"); err != nil || r.Owned || r.Won {
		h.t.Fatalf("a second owner must not claim: %+v %v", r, err)
	}
	if r, err := h.s.Claim(h.ctx, "c1", alice, "x"); err != nil || !r.Owned || r.Won {
		h.t.Fatalf("the owner claiming again owns without winning: %+v %v", r, err)
	}
}

// awkwardIDs checks ids with characters that are awkward in keys, subjects and paths.
func awkwardIDs(h *harness) {
	weird := "conv/with spaces.and*wild>cards"
	h.claim(weird, alice)
	h.turn(weird, alice, "ok")
	if c, err := h.s.GetConversation(h.ctx, weird, alice); err != nil || len(c.Turns) != 1 {
		h.t.Fatalf("awkward id: %v %+v", err, c)
	}
	if err := h.s.AppendTurn(h.ctx, weird, alice, store.Turn{Role: roleUser, Text: "x",
		Crew: "Not A Crew"}); !errors.Is(err, store.ErrInvalid) {
		h.t.Fatalf("a bad crew name must be invalid: %v", err)
	}
}

func listBy(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	start := h.clk.Now()
	for _, id := range idsOf("a", 6) {
		h.claim(id, alice)
		h.turn(id, alice, "x")
		h.clk.Advance(time.Hour)
	}
	h.claim("b-0", bob)
	check := func(owner string, opts store.ListOptions, want ...string) {
		t.Helper()
		got, err := h.s.ListConversations(h.ctx, owner, opts)
		h.must(err)
		order := make([]string, len(got))
		for i, c := range got {
			order[i] = c.ID
		}
		if !equal(order, want) {
			t.Fatalf("list %+v for %s: got %v want %v", opts, owner, order, want)
		}
	}
	check(alice, store.ListOptions{}, "a-5", "a-4", "a-3", "a-2", "a-1", "a-0")
	check(alice, store.ListOptions{Limit: 2}, "a-5", "a-4")
	check(alice, store.ListOptions{Since: start.Add(3 * time.Hour)}, "a-5", "a-4", "a-3")
	check("carol", store.ListOptions{})
}
