package contract

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// The forgotten record: every erasure of a fact leaves a content-free record of it, and the store never
// takes the fact back (Open Memory Protocol section 3.3.6).

// wantForgotten checks which of the ids the scope has a forgotten record for.
func (h *harness) wantForgotten(ref store.ScopeRef, asked []string, want ...string) {
	h.t.Helper()
	got, err := h.s.Forgotten(h.ctx, ref, asked)
	h.must(err)
	if !equalSets(got, want) {
		h.t.Fatalf("forgotten in %v among %v: got %v, want %v", ref, asked, got, want)
	}
}

// wantRefused checks that a write of the fact is rejected as forgotten and says nothing of its text.
func (h *harness) wantRefused(ref store.ScopeRef, f store.Fact) {
	h.t.Helper()
	r := h.write(ref, f)
	if r.Status != store.Rejected || r.Reason != store.ReasonForgotten {
		h.t.Fatalf("writing the forgotten %s: want rejected as forgotten, got %+v", f.ID, r)
	}
	if strings.Contains(r.Reason, f.Text) {
		h.t.Fatalf("the refusal echoes the fact's text: %+v", r)
	}
}

func equalSets(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, x := range a {
		seen[x]++
	}
	for _, x := range b {
		seen[x]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

// sameID is an id several scopes hold at once.
const sameID = "same"

func forgetByConversation(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.claim("c1", alice)
	h.claim("c2", alice)
	h.write(moot, fact("only", "learned only in conversation one", "c1", alice))
	h.write(moot, fact("both", "learned in one and confirmed in two", "c1", alice))
	h.write(moot, fact("both", "learned in one and confirmed in two", "c2", alice))
	h.write(crewRef(pilot), fact("only", "the crew learned it only in conversation one", "c1", alice))
	_, err := h.s.EraseConversation(h.ctx, "c1")
	h.must(err)
	ids := []string{"only", "both", "never"}
	h.wantForgotten(moot, ids, "only")
	h.wantForgotten(crewRef(pilot), ids, "only")
	h.wantRefused(moot, fact("only", "learned only in conversation one", "c3", alice))
	h.wantRefused(moot, fact("only", "other words under the forgotten id", "c3", alice))
	h.wantRefused(crewRef(pilot), bare("only", "the crew learned it again"))
	h.wantStatus(moot, fact("both", "learned in one and confirmed in two", "c2", alice), store.Merged)
	h.wantIDs(h.recall(moot, "learned conversation one two confirmed", 10), "both")
	// A second erasure of the same conversation changes nothing.
	_, err = h.s.EraseConversation(h.ctx, "c1")
	h.must(err)
	h.wantForgotten(moot, ids, "only")
}

func forgetByPrincipal(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	seedTwoPeople(h)
	_, err := h.s.ErasePrincipal(h.ctx, alice)
	h.must(err)
	// Alice's own scope and what only she produced are forgotten; the fact bob also produced is not.
	h.wantForgotten(personRef(alice), []string{"al", "bo"}, "al")
	h.wantForgotten(moot, []string{"derived", "shared", "bobs"}, "derived")
	h.wantRefused(personRef(alice), fact("al", "alice prefers terse answers", "", ""))
	h.wantRefused(moot, fact("derived", "alice runs the staging namespace", "c9", ""))
	// Erasing a person still leaves the shared facts as the existing rules say, and bob's scope alone.
	h.wantStatus(personRef(bob), fact("bo", "bob prefers long answers", "", ""), store.Merged)
	got := sourceCounts(h.recall(moot, "nightly job dns", 10))
	if len(got) != 2 || got["shared"] != 1 || got["bobs"] != 1 {
		t.Fatalf("moot after erasing alice: %v", got)
	}
}

func forgetByScope(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.write(moot, fact("m1", "the moot keeps a note about backups", "c1", alice))
	h.write(crewRef("a"), fact("a1", "crew a keeps a note about dns", "c1", alice))
	h.write(personRef(alice), fact("p1", "alice prefers terse answers", "", ""))
	for _, ref := range []store.ScopeRef{moot, crewRef("a"), personRef(alice)} {
		_, err := h.s.EraseScope(h.ctx, ref)
		h.must(err)
	}
	h.wantForgotten(moot, []string{"m1", "a1", "p1"}, "m1")
	h.wantForgotten(crewRef("a"), []string{"m1", "a1", "p1"}, "a1")
	h.wantForgotten(personRef(alice), []string{"m1", "a1", "p1"}, "p1")
	h.wantRefused(moot, fact("m1", "the moot keeps a note about backups", "c1", alice))
	h.wantRefused(crewRef("a"), fact("a1", "crew a keeps a note about dns", "c1", alice))
	h.wantRefused(personRef(alice), fact("p1", "alice prefers terse answers", "", ""))
	// A scope that never held a fact leaves nothing behind.
	_, err := h.s.EraseScope(h.ctx, crewRef("never-existed"))
	h.must(err)
	h.wantForgotten(crewRef("never-existed"), []string{"m1", "a1"})
}

func forgetByID(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.write(crewRef("a"), fact(sameID, "crew a keeps a note about dns", "c1", alice))
	if ok, err := h.s.DeleteFact(h.ctx, crewRef("a"), sameID); err != nil || !ok {
		t.Fatalf("delete: %v %v", ok, err)
	}
	h.wantForgotten(crewRef("a"), []string{sameID}, sameID)
	h.wantRefused(crewRef("a"), fact(sameID, "crew a keeps a note about dns", "c1", alice))
	// Deleting what is not there leaves no record: the id stays free.
	if ok, err := h.s.DeleteFact(h.ctx, moot, "absent"); err != nil || ok {
		t.Fatalf("deleting an absent fact: %v %v", ok, err)
	}
	h.wantForgotten(moot, []string{"absent"})
	h.wantStatus(moot, fact("absent", "this id was never held", "c1", ""), store.Accepted)
}

func forgottenIsPerScope(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	for _, ref := range []store.ScopeRef{moot, crewRef("a"), crewRef("b"), personRef(alice), personRef(bob)} {
		h.write(ref, fact(sameID, "every scope keeps a note about dns", "c1", ""))
	}
	_, err := h.s.EraseScope(h.ctx, crewRef("a"))
	h.must(err)
	h.wantRefused(crewRef("a"), fact(sameID, "every scope keeps a note about dns", "c1", ""))
	for _, ref := range []store.ScopeRef{moot, crewRef("b"), personRef(alice), personRef(bob)} {
		h.wantForgotten(ref, []string{sameID})
		h.wantStatus(ref, fact(sameID, "every scope keeps a note about dns", "c1", ""), store.Merged)
	}
	h.wantForgotten(crewRef("a"), []string{sameID}, sameID)
}

// Eviction, expiry and promotion manage what the Moot holds; none is an erasure, so none leaves a record.
func notForgottenByHousekeeping(t *testing.T, f Factory) {
	h := newHarness(t, f, func(c *store.Config) { c.MaxFacts = 2; c.FactTTL = 24 * time.Hour })
	crew := crewRef(pilot)
	h.put(crew, [2]string{"f1", "alpha cluster note"}, [2]string{"f2", "bravo cluster note"},
		[2]string{"f3", "charlie cluster note"}) // f1 is evicted
	h.wantForgotten(crew, []string{"f1", "f2", "f3"})
	h.clk.Advance(48 * time.Hour)
	_, err := h.s.Sweep(h.ctx) // f2 and f3 expire
	h.must(err)
	h.wantForgotten(crew, []string{"f1", "f2", "f3"})
	h.wantStatus(crew, fact("f1", "alpha cluster note", "", ""), store.Accepted)
	h.write(crew, fact("p1", "a note to promote", "", ""))
	_, err = h.s.PromoteCrew(h.ctx, pilot)
	h.must(err)
	h.wantForgotten(crew, []string{"p1"})
	h.wantForgotten(moot, []string{"p1"})
}

func forgottenRefusesBadAsks(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	if got, err := h.s.Forgotten(h.ctx, moot, nil); err != nil || len(got) != 0 {
		t.Fatalf("asking about nothing: %v %v", got, err)
	}
	if _, err := h.s.Forgotten(h.ctx, crewRef("Bad Name"), []string{"x"}); err == nil {
		t.Fatal("a bad crew name must be refused")
	}
	if _, err := h.s.Forgotten(h.ctx, moot, []string{""}); err == nil {
		t.Fatal("an empty id must be refused")
	}
}

// RunForgottenIsContentFree writes a fact whose every part is a marker, erases it by each path, and reads
// what the backend stored for the forgotten records through dump (every stored key and value, one text
// per record): it must hold none of the text, an attribute, the id, a conversation, a crew or a principal,
// and its record must not be exported. dump is the backend's own view of its storage.
func RunForgottenIsContentFree(t *testing.T, f Factory, dump func(store.Store) []string) {
	h := newHarness(t, f, nil)
	const (
		text      = "zzmarkertext of the forgotten fact"
		attr      = "zzmarkerattr"
		conv      = "zzmarkerconv"
		principal = "zzmarkerprincipal"
	)
	erasures := []func(id string){
		func(string) { _, err := h.s.EraseConversation(h.ctx, conv); h.must(err) },
		func(string) { _, err := h.s.ErasePrincipal(h.ctx, principal); h.must(err) },
		func(string) { _, err := h.s.EraseScope(h.ctx, crewRef("zzmarkercrew")); h.must(err) },
		func(id string) { _, err := h.s.DeleteFact(h.ctx, crewRef("zzmarkercrew"), id); h.must(err) },
	}
	for i, erase := range erasures {
		id := fmt.Sprintf("zzmarkerid%d", i)
		before := len(dump(h.s))
		h.claim(conv, principal)
		marked := store.Fact{ID: id, Text: text, Attributes: map[string]string{"topic": attr},
			Source: store.Source{ConversationID: conv, Principal: principal}}
		h.write(crewRef("zzmarkercrew"), marked)
		h.write(personRef(principal), marked)
		erase(id)
		records := dump(h.s)
		if len(records) <= before {
			t.Fatalf("path %d left no forgotten record, so the test proves nothing", i)
		}
		for _, marker := range []string{"zzmarker", text, principal, conv, attr} {
			if strings.Contains(strings.Join(records, "\n"), marker) {
				t.Fatalf("path %d: a forgotten record holds %q: %v", i, marker, records)
			}
		}
	}
	exported, err := h.s.Export(h.ctx, crewRef("zzmarkercrew"))
	h.must(err)
	if len(exported) != 0 {
		t.Fatalf("a forgotten record is exported: %+v", exported)
	}
}

// RunForgottenKeyRotation checks the forget-everyone lever: opening the same data with another hash key
// leaves the old records unmatchable, so the id can be written again. open opens the backend's one data
// set with the given config.
func RunForgottenKeyRotation(t *testing.T, open func(cfg store.Config) (store.Store, error)) {
	ctx := context.Background()
	cfg := store.Config{People: true, HashKey: []byte("contract-test-key-0123456789"), VectorDim: Dim}
	first, err := open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	fact := bare("gone", "a note that was forgotten")
	eraseAndExpectRefusal(t, first, fact)
	_ = first.Close()
	cfg.HashKey = []byte("a-rotated-key-0123456789abcd")
	rotated, err := open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rotated.Close() }()
	if got, err := rotated.Forgotten(ctx, moot, []string{"gone"}); err != nil || len(got) != 0 {
		t.Fatalf("a rotated key cannot match the old records: %v %v", got, err)
	}
	if r, err := rotated.Write(ctx, moot, fact); err != nil || r.Status != store.Accepted {
		t.Fatalf("after rotation the id is free again: %+v %v", r, err)
	}
}

func eraseAndExpectRefusal(t *testing.T, s store.Store, fact store.Fact) {
	t.Helper()
	ctx := context.Background()
	if _, err := s.Write(ctx, moot, fact); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EraseScope(ctx, moot); err != nil {
		t.Fatal(err)
	}
	if r, err := s.Write(ctx, moot, fact); err != nil || r.Reason != store.ReasonForgotten {
		t.Fatalf("under the same key the fact is refused: %+v %v", r, err)
	}
}
