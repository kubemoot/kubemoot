package contract

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// attrTopic is the label the suite writes and reads back.
const attrTopic = "topic"

func scopes(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	refs := map[string]store.ScopeRef{
		"m": moot, "a": crewRef("crew-a"), "b": crewRef("crew-b"), "al": personRef(alice), "bo": personRef(bob),
	}
	for id, ref := range refs {
		if r := h.write(ref, fact(id, "the shared cluster notes about storage", "", "")); r.Status != store.Accepted {
			t.Fatalf("%s: %+v", id, r)
		}
	}
	for id, ref := range refs {
		h.wantIDs(h.recall(ref, "cluster storage notes", 10), id)
	}
}

func recallTopK(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	texts := [][2]string{
		{"gpu", "GPU nodes drain slowly during upgrades"},
		{"disk", "Disk pressure evicts pods on worker nodes"},
		{"dns", "CoreDNS caches negative answers for thirty seconds"},
		{"upg", "Upgrades of GPU nodes need a cordon first"},
		{"misc1", "Weekly backups run on Sunday night"},
		{"misc2", "Certificates renew by themselves"},
	}
	h.put(moot, texts...)
	hits := h.recall(moot, "GPU nodes upgrades", 2)
	if len(hits) != 2 {
		t.Fatalf("want 2 hits, got %v", ids(hits))
	}
	got := map[string]bool{hits[0].Fact.ID: true, hits[1].Fact.ID: true}
	if !got["gpu"] || !got["upg"] || !hits[0].Relevant || !hits[1].Relevant {
		t.Fatalf("top 2 = %v, want gpu and upg, both relevant", ids(hits))
	}
	if hits[0].Score < hits[1].Score {
		t.Fatalf("hits not ordered by score: %+v", hits)
	}
	checkStoredAsWritten(h, texts)
}

func checkStoredAsWritten(h *harness, texts [][2]string) {
	one := h.recall(moot, "GPU nodes upgrades", 1)
	if len(one) != 1 || one[0].Fact.Scope != store.ScopeMoot {
		h.t.Fatalf("k=1 gave %+v", one)
	}
	for _, tx := range texts {
		if one[0].Fact.ID == tx[0] && one[0].Fact.Text != tx[1] {
			h.t.Fatalf("stored fact differs: %+v", one[0].Fact)
		}
	}
}

// recallNothingRelevant pins the meaning of recall when nothing matches: the
// most recently used facts, marked not relevant; relevant facts come first.
func recallNothingRelevant(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.put(moot, [2]string{"old", "Ingress certificates rotate quarterly"}, [2]string{"mid",
		"Backups run on Sunday night"},
		[2]string{"new", "The registry mirror is slow after midnight"})
	hits := h.recall(moot, "quantum entanglement zebra", 2)
	h.wantIDs(hits, "new", "mid")
	for _, hit := range hits {
		if hit.Relevant {
			t.Fatalf("an unrelated question must not mark %s relevant", hit.Fact.ID)
		}
	}
	hits = h.recall(moot, "ingress certificates", 3)
	h.wantIDs(hits, "old", "new", "mid")
	if !hits[0].Relevant || hits[1].Relevant || hits[2].Relevant {
		t.Fatalf("only the matching fact is relevant: %+v", hits)
	}
	if got := h.recall(moot, "", 1); len(got) != 1 || got[0].Relevant {
		t.Fatalf("an empty question recalls by recency alone: %+v", got)
	}
}

// recallWithoutVector pins that a fact stored without a vector is still found.
func recallWithoutVector(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.write(moot, bare("nov", "Quarterly invoices are filed by finance"))
	h.write(moot, fact("vec", "Weekly backups run on Sunday night", "", ""))
	hits := h.recall(moot, "invoices finance", 1)
	h.wantIDs(hits, "nov")
	if !hits[0].Relevant {
		t.Fatalf("a fact without a vector must match by words: %+v", hits[0])
	}
}

func mergeSameText(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	if r := h.write(moot, fact("f", "backups run nightly", "conv-1", alice)); r.Status != store.Accepted {
		t.Fatalf("first write: %+v", r)
	}
	if r := h.write(moot, fact("f", "backups run nightly", "conv-2", bob)); r.Status != store.Merged {
		t.Fatalf("second write: %+v", r)
	}
	hits := h.recall(moot, "backups nightly", 5)
	if len(hits) != 1 || len(hits[0].Fact.Sources) != 2 {
		t.Fatalf("want one fact with two sources, got %+v", hits)
	}
	for _, src := range hits[0].Fact.Sources {
		if src.PrincipalHash != h.cfg.Hash(alice) && src.PrincipalHash != h.cfg.Hash(bob) {
			t.Fatalf("provenance must hold the keyed hash only: %+v", src)
		}
	}
	mergeTakesNewLabels(h)
}

// mergeTakesNewLabels pins that a merge takes the new labels and word recall reads them.
func mergeTakesNewLabels(h *harness) {
	labelled := fact("f", "backups run nightly", "conv-3", bob)
	labelled.Attributes = map[string]string{attrTopic: "retention"}
	h.wantStatus(moot, labelled, store.Merged)
	got := h.recall(moot, "retention", 1)
	if len(got) != 1 || !got[0].Relevant || got[0].Fact.Attributes[attrTopic] != "retention" {
		h.t.Fatalf("a merged fact must be found by its new label: %+v", got)
	}
}

// replaceText pins that fresh discovery wins and the earlier writer's link goes with their words.
func replaceText(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	crew := crewRef(pilot)
	first := fact("f", "the backup window is nightly", "conv-1", alice)
	first.Attributes = map[string]string{attrTopic: "backups"}
	h.write(crew, first)
	second := fact("f", "the backup window is weekly", "conv-2", bob)
	second.Attributes = map[string]string{attrTopic: "schedule"}
	if r := h.write(crew, second); r.Status != store.Replaced {
		t.Fatalf("other text must replace: %+v", r)
	}
	hits := h.recall(crew, "backup window", 5)
	if len(hits) != 1 || hits[0].Fact.Text != "the backup window is weekly" ||
		hits[0].Fact.Attributes[attrTopic] != "schedule" {
		t.Fatalf("replaced fact: %+v", hits)
	}
	if len(hits[0].Fact.Sources) != 1 || hits[0].Fact.Sources[0].PrincipalHash != h.cfg.Hash(bob) {
		t.Fatalf("only the new writer is linked: %+v", hits[0].Fact.Sources)
	}
	rep, err := h.s.ErasePrincipal(h.ctx, alice)
	h.must(err)
	if rep.Facts != 0 || rep.SourcesDropped != 0 {
		t.Fatalf("alice's words are gone, so erasing her touches nothing: %+v", rep)
	}
	rep, err = h.s.ErasePrincipal(h.ctx, bob)
	h.must(err)
	if rep.Facts != 1 {
		t.Fatalf("erasing the one linked writer removes the fact: %+v", rep)
	}
}

func attributesAndLimits(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	labelled := fact("topic/key", "the ingress class is nginx", "", "")
	labelled.Attributes = map[string]string{attrTopic: "ingress", "learnedBy": "network-agent"}
	h.write(moot, labelled)
	hits := h.recall(moot, "ingress", 1)
	if len(hits) != 1 || hits[0].Fact.Attributes["learnedBy"] != "network-agent" || !hits[0].Relevant {
		t.Fatalf("attributes must round trip and be searchable: %+v", hits)
	}
	many := map[string]string{}
	for _, k := range idsOf("k", store.MaxAttributes+1) {
		many[k] = "v"
	}
	bad := []struct {
		name string
		ref  store.ScopeRef
		fact store.Fact
	}{
		{"empty id", moot, store.Fact{Text: "x"}},
		{"empty text", moot, store.Fact{ID: "x", Text: "  "}},
		{"huge text", moot, store.Fact{ID: "x", Text: strings.Repeat("a", store.MaxFactBytes+1)}},
		{"too many attributes", moot, store.Fact{ID: "x", Text: "x", Attributes: many}},
		{"bad crew name", crewRef("Not_A_Crew"), store.Fact{ID: "x", Text: "x"}},
		{"moot with a reference", store.ScopeRef{Scope: store.ScopeMoot, Ref: "x"}, store.Fact{ID: "x", Text: "x"}},
		{"person without a principal", personRef(""), store.Fact{ID: "x", Text: "x"}},
		{"unknown scope", store.ScopeRef{Scope: "galaxy"}, store.Fact{ID: "x", Text: "x"}},
		{"a Moot fact with no conversation", moot, store.Fact{ID: "x", Text: "x"}},
		{"a crew fact with only a person", crewRef(pilot),
			store.Fact{ID: "x", Text: "x", Source: store.Source{Principal: alice}}},
	}
	for _, b := range bad {
		if _, err := h.s.Write(h.ctx, b.ref, b.fact); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("%s: want ErrInvalid, got %v", b.name, err)
		}
	}
}

func credentialsRefused(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	secrets := []string{
		"the deploy token is ghp_abcdefghijklmnopqrstuvwxyz0123456789",
		"db connection postgres://admin:hunter2hunter2@db.internal:5432/app",
		"password = correct-horse-battery-staple",
	}
	for i, text := range secrets {
		h.wantStatus(moot, bare(idsOf("s", 3)[i], text), store.Rejected)
	}
	leak := bare("attr", "harmless")
	leak.Attributes = map[string]string{"note": "api_key=sk-abcdefghijklmnopqrstuvwxyz123456"}
	h.wantStatus(moot, leak, store.Rejected)
	h.wantStatus(moot, bare("ok", "the registry mirror is slow after midnight"), store.Accepted)
}

func promote(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	crew, other := crewRef("retiring"), crewRef("staying")
	h.write(crew, fact("p1", "ingress controller restarts need a drain", "c1", alice))
	h.write(crew, fact("p2", "registry mirror is slow after midnight", "c2", alice))
	h.write(other, fact("s1", "unrelated crew note on ingress", "c3", ""))
	h.write(moot, fact("p2", "registry mirror is slow after midnight", "c9", bob))
	n, err := h.s.PromoteCrew(h.ctx, "retiring")
	h.must(err)
	if n != 2 {
		t.Fatalf("promoted %d, want 2", n)
	}
	const q = "ingress registry mirror drain"
	h.wantIDs(h.recall(crew, q, 10))
	got := sourceCounts(h.recall(moot, q, 10))
	if len(got) != 2 || got["p1"] != 1 || got["p2"] != 2 {
		t.Fatalf("moot after promotion: %+v", got)
	}
	h.wantIDs(h.recall(other, q, 10), "s1")
	if _, err := h.s.PromoteCrew(h.ctx, "Bad Name"); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("a bad crew name must be invalid: %v", err)
	}
}

func eviction(t *testing.T, f Factory) {
	h := newHarness(t, f, func(c *store.Config) { c.MaxFacts = 3 })
	crew := crewRef(pilot)
	h.put(crew, [2]string{"f1", "alpha cluster note"}, [2]string{"f2", "bravo cluster note"}, [2]string{"f3",
		"charlie cluster note"})
	h.clk.Advance(store.DefaultTouchAfter + time.Hour)
	h.wantIDs(h.recall(crew, "alpha", 1), "f1") // recall refreshes f1's use time
	h.write(crew, fact("f4", "delta cluster note", "", ""))
	got := h.recall(crew, "cluster note", 10)
	if len(got) != 3 {
		t.Fatalf("the scope holds its cap: %v", ids(got))
	}
	for _, id := range ids(got) {
		if id == "f2" {
			t.Fatalf("the least recently used fact must be evicted: %v", ids(got))
		}
	}
}

func personCap(t *testing.T, f Factory) {
	h := newHarness(t, f, func(c *store.Config) { c.MaxPersonFacts = 2 })
	h.put(personRef(alice), [2]string{"p1", "first note"}, [2]string{"p2", "second note"}, [2]string{"p3",
		"third note"})
	h.wantIDs(h.recall(personRef(alice), "note", 10), "p3", "p2")
}

func factTTL(t *testing.T, f Factory) {
	h := newHarness(t, f, func(c *store.Config) { c.FactTTL = 10 * time.Hour })
	h.put(moot, [2]string{"used", "kept alive by recall"}, [2]string{"idle", "nobody asks about this"})
	h.clk.Advance(8 * time.Hour)
	h.wantIDs(h.recall(moot, "kept alive", 1), "used")
	h.clk.Advance(4 * time.Hour) // idle: 12h unused, used: 4h since its recall
	h.wantIDs(h.recall(moot, "", 10), "used")
	rep, err := h.s.Sweep(h.ctx)
	h.must(err)
	if rep.Expired != 1 {
		t.Fatalf("sweep must remove the idle fact: %+v", rep)
	}
}

func reindex(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.write(moot, bare("x1", "no vector yet"))
	h.clk.Advance(time.Second)
	h.write(moot, fact("x2", "has a vector", "", ""))
	h.write(personRef(alice), bare("p1", "alice likes terse answers"))
	h.clk.Advance(time.Second)
	h.write(crewRef(pilot), bare("c1", "pilot keeps a note"))
	pending, err := h.s.Unembedded(h.ctx, 10)
	h.must(err)
	if len(pending) != 3 {
		t.Fatalf("want 3 pending, got %+v", pending)
	}
	for _, p := range pending {
		hd, err := store.ParseHandle(p.Handle)
		h.must(err)
		if hd.Key == alice {
			t.Fatalf("a handle must not carry a raw principal: %+v", hd)
		}
	}
	h.must(h.s.SetVector(h.ctx, pending[0].Handle, Embed(pending[0].Text)))
	rest, err := h.s.Unembedded(h.ctx, 10)
	h.must(err)
	if len(rest) != 2 {
		t.Fatalf("one fact was embedded, want 2 pending, got %+v", rest)
	}
	if err := h.s.SetVector(h.ctx, rest[0].Handle, []float32{1}); !errors.Is(err, store.ErrBadVector) {
		t.Fatalf("a wrong dimension must be refused: %v", err)
	}
	if err := h.s.SetVector(h.ctx, "not-a-handle", Embed("x")); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("a bad handle must be invalid: %v", err)
	}
	if got, err := h.s.Unembedded(h.ctx, 1); err != nil || len(got) != 1 {
		t.Fatalf("limit: %v %v", got, err)
	}
}

func badVector(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	_, err := h.s.Write(h.ctx, moot, store.Fact{ID: "x", Text: "t", Vector: []float32{1, 2, 3}})
	if !errors.Is(err, store.ErrBadVector) {
		t.Fatalf("want ErrBadVector, got %v", err)
	}
	_, err = h.s.Recall(h.ctx, moot, store.RecallQuery{Text: "t", Vector: []float32{1, 2, 3}})
	if !errors.Is(err, store.ErrBadVector) {
		t.Fatalf("a recall with a wrong dimension must be refused too: %v", err)
	}
}

// semantic is the only gated test: recall by meaning needs vectors in the
// backend. The gate reads the declared capability, not the backend's name.
func semantic(t *testing.T, f Factory) {
	h := newHarness(t, f, func(c *store.Config) { c.MinSimilarity = 0.3 })
	caps := h.s.Capabilities()
	if caps.VectorDim != Dim || caps.People != h.cfg.People {
		t.Fatalf("the Moot's pinned dimension and people switch are declared: %+v", caps)
	}
	if !caps.SemanticRecall {
		t.Skip("backend declares word-overlap recall only")
	}
	h.write(moot, fact("auto", "The automobile needs service every spring", "", ""))
	h.clk.Advance(time.Second)
	h.write(moot, fact("food", "Pasta water should taste like the sea", "", ""))
	hits := h.recall(moot, "my car", 1)
	h.wantIDs(hits, "auto")
	if !hits[0].Relevant {
		t.Fatalf("a close meaning is relevant: %+v", hits[0])
	}
}

// promoteKeepsMootText pins that a fact the Moot already holds keeps its text, and that a
// conversation is not linked to words it did not produce.
func promoteKeepsMootText(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.write(moot, fact("t", "the registry mirror is slow after midnight", "c-moot", alice))
	h.write(crewRef("retiring"), fact("t", "the registry mirror is fast after midnight", "c-crew", bob))
	_, err := h.s.PromoteCrew(h.ctx, "retiring")
	h.must(err)
	hits := h.recall(moot, "registry mirror", 5)
	const kept = "the registry mirror is slow after midnight"
	if len(hits) != 1 || hits[0].Fact.Text != kept || len(hits[0].Fact.Sources) != 1 {
		t.Fatalf("the Moot keeps its own text and its own source: %+v", hits)
	}
	rep, err := h.s.EraseConversation(h.ctx, "c-crew")
	h.must(err)
	if rep.Facts != 0 || rep.SourcesDropped != 0 {
		t.Fatalf("the crew's conversation was never linked to the Moot's text: %+v", rep)
	}
}

// promoteExpiredTarget pins that a Moot fact past its retention counts as absent.
func promoteExpiredTarget(t *testing.T, f Factory) {
	h := newHarness(t, f, func(c *store.Config) { c.FactTTL = 10 * time.Hour })
	h.write(moot, fact("t", "the old text of the note", "c-old", alice))
	h.clk.Advance(11 * time.Hour)
	h.write(crewRef("retiring"), fact("t", "the new text of the note", "c-new", bob))
	_, err := h.s.PromoteCrew(h.ctx, "retiring")
	h.must(err)
	hits := h.recall(moot, "note", 5)
	if len(hits) != 1 || hits[0].Fact.Text != "the new text of the note" || len(hits[0].Fact.Sources) != 1 {
		t.Fatalf("the promoted fact replaces the expired one: %+v", hits)
	}
}
