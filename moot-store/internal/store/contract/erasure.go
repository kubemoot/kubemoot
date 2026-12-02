package contract

import (
	"errors"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

func eraseConversation(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.claim("c1", alice)
	h.claim("c2", alice)
	h.turn("c1", alice, "secret plan")
	h.write(moot, fact("only", "learned only in conversation one", "c1", alice))
	h.write(moot, fact("both", "learned in one and confirmed in two", "c1", alice))
	h.write(moot, fact("both", "learned in one and confirmed in two", "c2", alice))
	h.write(moot, fact("other", "learned in conversation two", "c2", alice))
	rep, err := h.s.EraseConversation(h.ctx, "c1")
	h.must(err)
	if rep.Conversations != 1 || rep.Facts != 1 || rep.SourcesDropped != 1 {
		t.Fatalf("report %+v", rep)
	}
	h.wantNotFound("c1", alice, "the erased conversation survived")
	h.wantReadable("c2", alice, "the other conversation was lost")
	got := sourceCounts(h.recall(moot, "learned conversation one two confirmed", 10))
	if len(got) != 2 || got["both"] != 1 || got["other"] != 1 {
		t.Fatalf("facts after erase: %v", got)
	}
	if a := h.audit(store.AuditQuery{Action: "erase.conversation"}); len(a) != 1 || !equal(a[0].Objects, []string{"c1"}) {
		t.Fatalf("erasure audit: %+v", a)
	}
}

// erasePrincipal is the review's M3: erasure by person after the hot window has
// passed and after crew facts were promoted to the Moot.
func erasePrincipal(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	seedTwoPeople(h)
	// Forty days later the conversations are past their 30 day retention, so
	// only the facts still link alice to what she produced.
	h.clk.Advance(40 * 24 * time.Hour)
	swept, err := h.s.Sweep(h.ctx)
	h.must(err)
	if swept.Expired < 3 {
		t.Fatalf("the three conversations should have been swept, got %+v", swept)
	}
	rep, err := h.s.ErasePrincipal(h.ctx, alice)
	h.must(err)
	if rep.Facts != 2 || rep.SourcesDropped != 1 { // "derived" (moot) and "al" (person); "shared" keeps bob's source
		t.Fatalf("report %+v", rep)
	}
	checkAfterErasingAlice(h)
}

func seedTwoPeople(h *harness) {
	crew := crewRef("c")
	for _, c := range []struct{ id, owner string }{{"a1", alice}, {"a2", alice}, {"b1", bob}} {
		h.claim(c.id, c.owner)
		h.turn(c.id, c.owner, "hello")
	}
	h.write(personRef(alice), fact("al", "alice prefers terse answers", "a1", alice))
	h.write(personRef(bob), fact("bo", "bob prefers long answers", "b1", bob))
	h.write(crew, fact("derived", "alice runs the staging namespace", "a1", alice))
	h.write(crew, fact("shared", "the nightly job fails on mondays", "a2", alice))
	h.write(crew, fact("shared", "the nightly job fails on mondays", "b1", bob))
	h.write(crew, fact("bobs", "bob owns the dns zone", "b1", bob))
	_, err := h.s.PromoteCrew(h.ctx, "c")
	h.must(err)
	h.must(h.s.AppendAudit(h.ctx, store.AuditEntry{Principal: alice, Action: actionAsk, Objects: []string{"a1"}}))
}

func checkAfterErasingAlice(h *harness) {
	const q = "alice bob nightly job dns staging answers"
	got := sourceCounts(h.recall(moot, q, 20))
	if len(got) != 2 || got["shared"] != 1 || got["bobs"] != 1 {
		h.t.Fatalf("moot after erasure: %v", got)
	}
	h.wantIDs(h.recall(personRef(alice), q, 20))
	h.wantIDs(h.recall(personRef(bob), q, 20), "bo")
	if got, _ := h.s.ListConversations(h.ctx, alice, store.ListOptions{}); len(got) != 0 {
		h.t.Fatalf("alice still lists %+v", got)
	}
	// audit is content-free and append-only: alice's entries stay, and the erasure itself is recorded.
	if a := h.audit(store.AuditQuery{Action: "erase.principal"}); len(a) != 1 {
		h.t.Fatalf("erasure audit: %+v", a)
	}
	if k := h.audit(store.AuditQuery{Principal: alice, Action: actionAsk}); len(k) != 1 {
		h.t.Fatalf("alice's content-free audit row must remain: %+v", k)
	}
}

func retention(t *testing.T, f Factory) {
	h := newHarness(t, f, func(c *store.Config) {
		c.ConversationRetention = 2 * time.Hour
		c.PersonFactRetention = 3 * time.Hour
	})
	ps := personRef(alice)
	h.claim("old", alice)
	h.turn("old", alice, "x")
	h.claim("live", alice)
	h.write(ps, fact("pf", "person fact", "", ""))
	h.write(moot, fact("mf", "moot fact never expires", "", ""))
	h.clk.Advance(time.Hour)
	h.turn("live", alice, "still here") // slides live's window
	h.clk.Advance(90 * time.Minute)     // old: 2.5h idle, live: 1.5h idle, person fact 2.5h
	h.wantNotFound("old", alice, "an expired conversation must not be readable before Sweep")
	l, err := h.s.ListConversations(h.ctx, alice, store.ListOptions{})
	h.must(err)
	if len(l) != 1 || l[0].ID != "live" {
		t.Fatalf("list must hide expired: %+v", l)
	}
	r, err := h.s.Claim(h.ctx, "old", "mallory", "reuse")
	h.must(err)
	if !r.Owned || !r.Won {
		t.Fatalf("expired owner record must not block a new claim: %+v", r)
	}
	h.wantNotFound("old", alice, "the old owner must not see the reused id")
	if c, err := h.s.GetConversation(h.ctx, "old", "mallory"); err != nil || len(c.Turns) != 0 {
		t.Fatalf("the new owner must not read the old owner's turns: %+v %v", c, err)
	}
	h.clk.Advance(time.Hour) // person fact at 3.5h: expired
	h.wantIDs(h.recall(ps, "person fact", 5))
	n, err := h.s.Sweep(h.ctx)
	h.must(err)
	if n.Expired < 2 { // live is at 2.5h idle now too: it goes; the person fact goes
		t.Fatalf("sweep removed %+v", n)
	}
	if n, err = h.s.Sweep(h.ctx); err != nil || n.Expired != 0 {
		t.Fatalf("second sweep removed %+v %v, want 0", n, err)
	}
	h.wantIDs(h.recall(moot, "moot fact never expires", 5), "mf")
}

func peopleOff(t *testing.T, f Factory) {
	h := newHarness(t, f, func(c *store.Config) {
		c.People = false
		c.ConversationRetention = 30 * 24 * time.Hour // clamped to the hot window
	})
	h.claim("c1", alice)
	h.turn("c1", alice, "x")
	h.wantStatus(personRef(alice), fact("p", "person fact", "", ""), store.Rejected)
	h.wantStatus(moot, fact("m1", "identified project fact", "c1", alice), store.Rejected)
	h.wantStatus(moot, fact("m2", "anonymous project fact", "c1", ""), store.Accepted)
	h.clk.Advance(store.HotWindow - time.Minute)
	h.wantReadable("c1", alice, "inside the hot window")
	h.clk.Advance(2 * time.Minute)
	h.wantNotFound("c1", alice, "past the hot window")
	hits := h.recall(moot, "project fact", 5)
	if len(hits) != 1 || hits[0].Fact.ID != "m2" || len(hits[0].Fact.Sources) != 1 ||
		hits[0].Fact.Sources[0].PrincipalHash != "" {
		t.Fatalf("project fact must carry no person: %+v", hits)
	}
	// Erasure after the window still reaches the fact through its conversation.
	rep, err := h.s.ErasePrincipal(h.ctx, alice)
	h.must(err)
	if rep.Facts != 1 {
		t.Fatalf("the fact derived only from alice's conversation must go: %+v", rep)
	}
	h.wantIDs(h.recall(moot, "project fact", 5))
}

func failClosed(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.claim("c", alice)
	h.must(h.s.Close())
	if _, err := h.s.Claim(h.ctx, "d", alice, "t"); err == nil {
		t.Fatal("claim on a closed store must fail, not succeed")
	}
	_, err := h.s.GetConversation(h.ctx, "c", alice)
	if err == nil {
		t.Fatal("read on a closed store must fail")
	}
	if errors.Is(err, store.ErrNotFound) || !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("an unreachable store must say unavailable, never not found: %v", err)
	}
}

// eraseExpired pins that erasure reaches a fact past its retention that no sweep has removed yet.
func eraseExpired(t *testing.T, f Factory) {
	h := newHarness(t, f, func(c *store.Config) { c.FactTTL = time.Hour })
	h.claim("c1", alice)
	h.write(moot, fact("f", "learned in the first conversation", "c1", alice))
	h.clk.Advance(2 * time.Hour)
	h.wantIDs(h.recall(moot, "learned conversation", 5))
	rep, err := h.s.EraseConversation(h.ctx, "c1")
	h.must(err)
	if rep.Facts != 1 || rep.Conversations != 1 {
		t.Fatalf("an expired fact that was not swept is still data: %+v", rep)
	}
	n, err := h.s.Sweep(h.ctx)
	h.must(err)
	if n.Expired != 0 {
		t.Fatalf("nothing is left to sweep: %+v", n)
	}
}
