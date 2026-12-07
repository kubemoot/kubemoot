package contract

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// scopeNames pins that a scope is named by its kind and never by its reference: a crew or a
// person called like another scope, or like a scope kind, shares nothing with it.
// auditEraseScope is the audit action a scope erasure records.
const auditEraseScope = "erase.scope"

func scopeNames(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	refs := map[string]store.ScopeRef{
		"moot": moot, "crew-moot": crewRef("moot"), "crew-person": crewRef("person"), "crew-user": crewRef("user"),
		"person-moot": personRef("moot"), "person-crew": personRef("crew"), "person-pilot": personRef(pilot),
		"crew-pilot": crewRef(pilot),
	}
	for id, ref := range refs {
		h.wantStatus(ref, fact(id, "a note every scope keeps about the cluster", "", ""), store.Accepted)
	}
	for id, ref := range refs {
		hits := h.recall(ref, "cluster note", 10)
		h.wantIDs(hits, id)
		if hits[0].Fact.Scope != ref.Scope {
			t.Fatalf("%s came back as the %s scope", id, hits[0].Fact.Scope)
		}
	}
	named := store.ScopeRef{Scope: store.ScopeMoot, Ref: pilot}
	if _, err := h.s.Export(h.ctx, named); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("the Moot scope takes no reference: %v", err)
	}
	if _, err := h.s.EraseScope(h.ctx, store.ScopeRef{Scope: "user", Ref: "x"}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("an unknown scope kind must be invalid: %v", err)
	}
}

// promoteLeavesPeople pins the retirement rule: the crew's facts move to the Moot and its
// scope is empty; a person's scope is not read, so nothing a person asked to be remembered
// moves, whether the person's id equals the crew's name or not.
func promoteLeavesPeople(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.write(crewRef(pilot), fact("cf", "the pilot crew learned the registry is slow", "c1", alice))
	h.write(personRef(alice), fact("pf", "alice prefers the registry notes short", "", ""))
	h.write(personRef(pilot), fact("pp", "a person whose id is the crew name", "", ""))
	n, err := h.s.PromoteCrew(h.ctx, pilot)
	h.must(err)
	if n != 1 {
		t.Fatalf("promoted %d, want 1", n)
	}
	h.wantIDs(h.recall(crewRef(pilot), "registry", 10))
	h.wantIDs(h.recall(moot, "registry person alice", 10), "cf")
	h.wantIDs(h.recall(personRef(alice), "registry", 10), "pf")
	h.wantIDs(h.recall(personRef(pilot), "person crew name", 10), "pp")
	if n, err := h.s.PromoteCrew(h.ctx, pilot); err != nil || n != 0 {
		t.Fatalf("a second promotion has nothing to move: %d %v", n, err)
	}
	// The promoted fact still links to the conversation and the person, so erasure reaches it.
	if rep, err := h.s.ErasePrincipal(h.ctx, alice); err != nil || rep.Facts != 2 {
		t.Fatalf("alice's person fact and her promoted fact go: %+v %v", rep, err)
	}
	h.wantIDs(h.recall(moot, "registry", 10))
}

func promoteCrewWithNoFacts(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	n, err := h.s.PromoteCrew(h.ctx, "never-wrote")
	if err != nil || n != 0 {
		t.Fatalf("a crew with no facts promotes nothing: %d %v", n, err)
	}
	h.wantIDs(h.recall(moot, "anything", 10))
}

func eraseScopeMoot(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.write(moot, fact("m1", "the moot keeps a note about backups", "c1", alice))
	h.write(moot, fact("m2", "the moot keeps a note about restores", "c2", ""))
	h.write(crewRef(pilot), fact("c", "a crew note about backups", "c1", alice))
	h.write(personRef(alice), fact("p", "a person note about backups", "", ""))
	rep, err := h.s.EraseScope(h.ctx, moot)
	h.must(err)
	if rep.Facts != 2 || rep.Conversations != 0 {
		t.Fatalf("report %+v", rep)
	}
	h.wantIDs(h.recall(moot, "backups restores", 10))
	h.wantIDs(h.recall(crewRef(pilot), "backups", 10), "c")
	h.wantIDs(h.recall(personRef(alice), "backups", 10), "p")
	// The erased id is forgotten and refused. A new fact written after the erasure is new, and its link still works.
	h.wantRefused(moot, fact("m1", "the moot keeps a note about backups", "c1", alice))
	h.wantStatus(moot, fact("m3", "the moot keeps a note about backups", "c1", alice), store.Accepted)
	if rep, err := h.s.EraseConversation(h.ctx, "c1"); err != nil || rep.Facts != 2 {
		t.Fatalf("the rewritten moot fact and the crew fact still link to c1: %+v %v", rep, err)
	}
	a := h.audit(store.AuditQuery{Action: auditEraseScope})
	if len(a) != 1 || !equal(a[0].Objects, []string{"scope.moot"}) {
		t.Fatalf("scope erasure audit: %+v", a)
	}
}

func eraseScopeCrew(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.write(crewRef("a"), fact("a1", "crew a keeps a note about dns", "c1", alice))
	h.write(crewRef("a"), fact("a2", "crew a keeps a note about certificates", "c2", ""))
	h.write(crewRef("b"), fact("b1", "crew b keeps a note about dns", "c1", alice))
	h.write(moot, fact("m", "the moot keeps a note about dns", "c1", alice))
	rep, err := h.s.EraseScope(h.ctx, crewRef("a"))
	h.must(err)
	if rep.Facts != 2 {
		t.Fatalf("report %+v", rep)
	}
	h.wantIDs(h.recall(crewRef("a"), "dns certificates", 10))
	h.wantIDs(h.recall(crewRef("b"), "dns", 10), "b1")
	h.wantIDs(h.recall(moot, "dns", 10), "m")
	if rep, err := h.s.EraseScope(h.ctx, crewRef("never-existed")); err != nil || rep.Facts != 0 {
		t.Fatalf("a crew with no facts erases to nothing: %+v %v", rep, err)
	}
	if _, err := h.s.EraseScope(h.ctx, crewRef("Bad Name")); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("a bad crew name must be invalid: %v", err)
	}
	// The erased facts left no index behind: erasing the conversation finds only what is still there.
	if rep, err := h.s.EraseConversation(h.ctx, "c1"); err != nil || rep.Facts != 2 {
		t.Fatalf("b1 and m remain: %+v %v", rep, err)
	}
}

func eraseScopePerson(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.write(personRef(alice), fact("al", "alice prefers terse answers", "c1", alice))
	h.write(personRef(alice), fact("al2", "alice works in the platform team", "", ""))
	h.write(personRef(bob), fact("bo", "bob prefers long answers", "", ""))
	h.write(crewRef(pilot), fact("cf", "alice runs the staging namespace", "c1", alice))
	rep, err := h.s.EraseScope(h.ctx, personRef(alice))
	h.must(err)
	if rep.Facts != 2 {
		t.Fatalf("report %+v", rep)
	}
	h.wantIDs(h.recall(personRef(alice), "alice answers team", 10))
	h.wantIDs(h.recall(personRef(bob), "bob answers", 10), "bo")
	// Erasing a person's scope does not follow the link into the crew: ErasePrincipal does.
	h.wantIDs(h.recall(crewRef(pilot), "alice staging", 10), "cf")
	a := h.audit(store.AuditQuery{Principal: alice, Action: auditEraseScope})
	if len(a) != 1 || !equal(a[0].Objects, []string{"scope.person"}) || a[0].PrincipalHash == alice {
		t.Fatalf("scope erasure audit keeps the hash and never the raw principal: %+v", a)
	}
}

// erasureRules pins the rules accepted after spike S2: a fact two people produced survives
// one person's erasure with the text intact and that person's link gone; a fact with no
// recorded person cannot be erased by person; the audit entry keeps the hash.
func erasureRules(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.write(moot, fact("shared", "the nightly job fails on mondays", "c1", alice))
	h.write(moot, fact("shared", "the nightly job fails on mondays", "c2", bob))
	h.write(moot, fact("sourceless", "the cluster has three zones", "c3", ""))
	rep, err := h.s.ErasePrincipal(h.ctx, alice)
	h.must(err)
	if rep.Facts != 0 || rep.SourcesDropped != 1 {
		t.Fatalf("the shared fact keeps its text and loses alice's link: %+v", rep)
	}
	checkSharedFactAfterOneErasure(h)
	rep, err = h.s.ErasePrincipal(h.ctx, bob)
	h.must(err)
	if rep.Facts != 1 {
		t.Fatalf("the last person's erasure removes the shared fact: %+v", rep)
	}
	h.wantIDs(h.recall(moot, "nightly job mondays zones", 10), "sourceless")
	// Only the conversation or the scope reaches a fact no person is recorded on.
	if rep, err = h.s.EraseConversation(h.ctx, "c3"); err != nil || rep.Facts != 1 {
		t.Fatalf("erasure by conversation reaches it: %+v %v", rep, err)
	}
}

func checkSharedFactAfterOneErasure(h *harness) {
	hits := h.recall(moot, "nightly job mondays zones", 10)
	if len(hits) != 2 {
		h.t.Fatalf("both facts must survive alice's erasure: %v", ids(hits))
	}
	for _, hit := range hits {
		if hit.Fact.ID != "shared" {
			continue
		}
		if hit.Fact.Text != "the nightly job fails on mondays" || len(hit.Fact.Sources) != 1 ||
			hit.Fact.Sources[0].ConversationID != "c2" {
			h.t.Fatalf("shared fact after erasure: %+v", hit.Fact)
		}
	}
}

func exportByScope(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.put(moot, [2]string{"m1", "moot fact one"}, [2]string{"m2", "moot fact two"})
	h.put(crewRef(pilot), [2]string{"c1", "crew fact one"})
	h.put(personRef(alice), [2]string{"a1", "alice fact one"}, [2]string{"a2", "alice fact two"})
	h.put(personRef(bob), [2]string{"b1", "bob fact one"})
	want := map[string]store.ScopeRef{"m1,m2": moot, "c1": crewRef(pilot), "a1,a2": personRef(alice), "b1": personRef(bob)}
	for list, ref := range want {
		got, err := h.s.Export(h.ctx, ref)
		h.must(err)
		if gotIDs := exportedIDs(t, ref, got); !equal(gotIDs, strings.Split(list, ",")) {
			t.Fatalf("export of %v: %v, want %s", ref, gotIDs, list)
		}
	}
	if got, err := h.s.Export(h.ctx, crewRef("empty")); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("a crew with no facts exports an empty list: %v %v", got, err)
	}
	if _, err := h.s.Export(h.ctx, personRef("")); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("a person scope needs a person: %v", err)
	}
}

// exportedIDs checks what an export carries (its scope, no sources, text and a time) and returns its ids.
func exportedIDs(t *testing.T, ref store.ScopeRef, facts []store.StoredFact) []string {
	t.Helper()
	out := make([]string, 0, len(facts))
	for _, x := range facts {
		out = append(out, x.ID)
		if x.Scope != ref.Scope || len(x.Sources) != 0 || x.Text == "" || x.CreatedAt.IsZero() {
			t.Fatalf("export of %v: %+v", ref, x)
		}
	}
	return out
}

func exportHidesExpired(t *testing.T, f Factory) {
	h := newHarness(t, f, func(c *store.Config) { c.FactTTL = 2 * time.Hour })
	h.write(moot, fact("old", "a fact that expires", "c1", ""))
	h.clk.Advance(3 * time.Hour)
	h.write(moot, fact("new", "a fact that lives", "c1", ""))
	got, err := h.s.Export(h.ctx, moot)
	h.must(err)
	if len(got) != 1 || got[0].ID != "new" {
		t.Fatalf("an expired fact is not exported: %+v", got)
	}
}

func deleteFactByScope(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.write(crewRef("a"), fact("same", "crew a keeps a note about dns", "c1", alice))
	h.write(crewRef("a"), fact("other", "crew a keeps a note about certificates", "c2", ""))
	h.write(crewRef("b"), fact("same", "crew b keeps a note about dns", "c1", alice))
	h.write(moot, fact("same", "the moot keeps a note about dns", "c1", alice))
	h.write(personRef(alice), fact("same", "alice keeps a note about dns", "", ""))

	if ok, err := h.s.DeleteFact(h.ctx, crewRef("a"), "same"); err != nil || !ok {
		t.Fatalf("a fact that is there is deleted: %v %v", ok, err)
	}
	h.wantIDs(h.recall(crewRef("a"), "dns certificates", 10), "other")
	h.wantIDs(h.recall(crewRef("b"), "dns", 10), "same")
	h.wantIDs(h.recall(moot, "dns", 10), "same")
	h.wantIDs(h.recall(personRef(alice), "dns", 10), "same")
	deleteFactRefusals(t, h)
	// The deleted fact left no link behind: erasing its conversation reaches only what is still there.
	if rep, err := h.s.EraseConversation(h.ctx, "c1"); err != nil || rep.Facts != 2 {
		t.Fatalf("the crew b and moot facts remain: %+v %v", rep, err)
	}
}

func deleteFactRefusals(t *testing.T, h *harness) {
	t.Helper()
	if ok, err := h.s.DeleteFact(h.ctx, crewRef("a"), "same"); err != nil || ok {
		t.Fatalf("deleting it again finds nothing: %v %v", ok, err)
	}
	if ok, err := h.s.DeleteFact(h.ctx, crewRef("never-existed"), "x"); err != nil || ok {
		t.Fatalf("a crew with no facts has none to delete: %v %v", ok, err)
	}
	if _, err := h.s.DeleteFact(h.ctx, crewRef("Bad Name"), "x"); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("a bad crew name must be invalid: %v", err)
	}
	if _, err := h.s.DeleteFact(h.ctx, crewRef("a"), ""); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("an empty id must be invalid: %v", err)
	}
}

// An export says when a fact ages out, so a copy of it can say so (OMPI's valid_until), and says nothing
// for a fact that never does.
func exportCarriesExpiry(t *testing.T, f Factory) {
	ttl := 48 * time.Hour
	h := newHarness(t, f, func(c *store.Config) { c.FactTTL = ttl; c.PersonFactRetention = 24 * time.Hour })
	h.put(crewRef(pilot), [2]string{"c1", "crew fact one"})
	h.put(personRef(alice), [2]string{"a1", "alice fact one"})
	for ref, want := range map[store.ScopeRef]time.Duration{crewRef(pilot): ttl, personRef(alice): 24 * time.Hour} {
		got, err := h.s.Export(h.ctx, ref)
		h.must(err)
		if len(got) != 1 || !got[0].ExpiresAt.Equal(got[0].CreatedAt.Add(want)) {
			t.Fatalf("%v: expiry %+v, want created + %s", ref, got, want)
		}
	}
	forever := newHarness(t, f, func(c *store.Config) { c.FactTTL = 0 })
	forever.put(moot, [2]string{"m1", "moot fact one"})
	got, err := forever.s.Export(forever.ctx, moot)
	forever.must(err)
	if len(got) != 1 || !got[0].ExpiresAt.IsZero() {
		t.Fatalf("a fact that never expires carries no expiry: %+v", got)
	}
}
