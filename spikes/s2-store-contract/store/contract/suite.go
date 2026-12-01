// Package contract is the one contract test suite. It never learns which
// backend it runs against: it sees store.Store, a Config and a clock.
// The single branch is on the declared Capabilities().SemanticRecall.
package contract

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/spikes/s2-store-contract/store"
)

// Dim is the embedding dimension of the suite (the catalog's nomic-embed size).
const Dim = 768

// Factory builds a fresh, empty, isolated store for one test.
type Factory func(t *testing.T, cfg store.Config) store.Store

// Clock is the suite's movable time.
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

// Now implements the store clock.
func (c *Clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }

// Advance moves time forward.
func (c *Clock) Advance(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

var concepts = map[string]string{"car": "vehicle", "automobile": "vehicle", "truck": "vehicle"}

// embed is a deterministic stand-in for a model server: hashed bag of words,
// with a few synonyms folded together so meaning can differ from words.
func embed(text string) []float32 {
	v := make([]float32, Dim)
	for _, w := range store.Words(text) {
		if c, ok := concepts[w]; ok {
			w = c
		}
		h := fnv.New32a()
		h.Write([]byte(w))
		v[h.Sum32()%Dim] += 1
	}
	var n float64
	for _, x := range v {
		n += float64(x * x)
	}
	if n == 0 {
		return v
	}
	n = math.Sqrt(n)
	for i := range v {
		v[i] = float32(float64(v[i]) / n)
	}
	return v
}

func newStore(t *testing.T, f Factory, mod func(*store.Config)) (store.Store, *Clock, store.Config) {
	t.Helper()
	clk := &Clock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	cfg := store.Config{
		People:                true,
		ConversationRetention: 30 * 24 * time.Hour,
		PersonFactRetention:   90 * 24 * time.Hour,
		HashKey:               []byte("contract-test-key"),
		VectorDim:             Dim,
		Now:                   clk.Now,
	}
	if mod != nil {
		mod(&cfg)
	}
	s := f(t, cfg)
	t.Cleanup(func() { _ = s.Close() })
	return s, clk, cfg
}

func fact(id, text, conv, principal string) store.Fact {
	return store.Fact{ID: id, Text: text, Vector: embed(text), Source: store.Source{ConversationID: conv, Principal: principal}}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, s store.Store, ref store.ScopeRef, f store.Fact) store.Receipt {
	t.Helper()
	r, err := s.Write(context.Background(), ref, f)
	must(t, err)
	return r
}

func ids(hits []store.Hit) []string {
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.Fact.ID
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

var moot = store.ScopeRef{Scope: store.ScopeMoot}

// Run runs the suite. Every subtest runs for every backend, unconditionally,
// except SemanticRecall, which is gated on the declared capability.
func Run(t *testing.T, f Factory) {
	t.Run("ClaimRace", func(t *testing.T) { claimRace(t, f) })
	t.Run("AppendAndGetByOwner", func(t *testing.T) { appendGet(t, f) })
	t.Run("ListByOwnerSinceLimit", func(t *testing.T) { listBy(t, f) })
	t.Run("MemoryScopesAreIsolated", func(t *testing.T) { scopes(t, f) })
	t.Run("RecallTopK", func(t *testing.T) { recallTopK(t, f) })
	t.Run("WriteSameIDMergesProvenance", func(t *testing.T) { merge(t, f) })
	t.Run("PromoteCrewToMoot", func(t *testing.T) { promote(t, f) })
	t.Run("AuditAppendAndList", func(t *testing.T) { audit(t, f) })
	t.Run("FitnessHistory", func(t *testing.T) { fitness(t, f) })
	t.Run("EraseConversation", func(t *testing.T) { eraseConversation(t, f) })
	t.Run("ErasePrincipalReachesPromotedFacts", func(t *testing.T) { erasePrincipal(t, f) })
	t.Run("RetentionExpiryAndSweep", func(t *testing.T) { retention(t, f) })
	t.Run("PeopleOffSwitch", func(t *testing.T) { peopleOff(t, f) })
	t.Run("BadVectorRejected", func(t *testing.T) { badVector(t, f) })
	t.Run("FailsClosedWhenClosed", func(t *testing.T) { failClosed(t, f) })
	t.Run("SemanticRecall", func(t *testing.T) { semantic(t, f) })
}

func claimRace(t *testing.T, f Factory) {
	s, _, _ := newStore(t, f, nil)
	ctx := context.Background()
	const n = 25
	res := make([]store.ClaimResult, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r, err := s.Claim(ctx, "conv-race", fmt.Sprintf("user-%d", i), "t")
			if err != nil {
				t.Errorf("claim %d: %v", i, err)
			}
			res[i] = r
		}(i)
	}
	wg.Wait()
	winners := 0
	var owner string
	for i, r := range res {
		if r.Won {
			winners++
			if r.Owner != fmt.Sprintf("user-%d", i) {
				t.Fatalf("winner %d reports owner %q", i, r.Owner)
			}
			owner = r.Owner
		}
	}
	if winners != 1 {
		t.Fatalf("want exactly one winner, got %d", winners)
	}
	for i, r := range res {
		if r.Owner != owner {
			t.Fatalf("claimant %d learned owner %q, want %q", i, r.Owner, owner)
		}
	}
}

func appendGet(t *testing.T, f Factory) {
	s, clk, _ := newStore(t, f, nil)
	ctx := context.Background()
	_, err := s.Claim(ctx, "c1", "alice", "first")
	must(t, err)
	must(t, s.AppendTurn(ctx, "c1", "alice", store.Turn{Role: "user", Text: "hello"}))
	clk.Advance(time.Second)
	must(t, s.AppendTurn(ctx, "c1", "alice", store.Turn{Role: "crew", Text: "hi there"}))
	c, err := s.GetConversation(ctx, "c1", "alice")
	must(t, err)
	if c.Owner != "alice" || c.Title != "first" || len(c.Turns) != 2 || c.Turns[0].Text != "hello" || c.Turns[1].Text != "hi there" {
		t.Fatalf("unexpected conversation %+v", c)
	}
	if !c.Turns[0].At.Before(c.Turns[1].At) {
		t.Fatalf("turn times not ordered: %v %v", c.Turns[0].At, c.Turns[1].At)
	}
	if _, err := s.GetConversation(ctx, "c1", "mallory"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("non-owner get: want ErrNotFound, got %v", err)
	}
	if err := s.AppendTurn(ctx, "c1", "mallory", store.Turn{Role: "user", Text: "x"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("non-owner append: want ErrNotFound, got %v", err)
	}
	if _, err := s.GetConversation(ctx, "missing", "alice"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing get: want ErrNotFound, got %v", err)
	}
	// ids with characters that are awkward in keys, subjects and paths
	weird := "conv/with spaces.and*wild>cards"
	_, err = s.Claim(ctx, weird, "alice", "w")
	must(t, err)
	must(t, s.AppendTurn(ctx, weird, "alice", store.Turn{Role: "user", Text: "ok"}))
	if c, err = s.GetConversation(ctx, weird, "alice"); err != nil || len(c.Turns) != 1 {
		t.Fatalf("awkward id: %v %+v", err, c)
	}
}

func listBy(t *testing.T, f Factory) {
	s, clk, _ := newStore(t, f, nil)
	ctx := context.Background()
	start := clk.Now()
	for i := 0; i < 6; i++ {
		id := fmt.Sprintf("a-%d", i)
		_, err := s.Claim(ctx, id, "alice", id)
		must(t, err)
		must(t, s.AppendTurn(ctx, id, "alice", store.Turn{Role: "user", Text: "x"}))
		clk.Advance(time.Hour)
	}
	_, err := s.Claim(ctx, "b-0", "bob", "b")
	must(t, err)
	got, err := s.ListConversations(ctx, "alice", store.ListOptions{})
	must(t, err)
	var order []string
	for _, c := range got {
		order = append(order, c.ID)
	}
	if !equal(order, []string{"a-5", "a-4", "a-3", "a-2", "a-1", "a-0"}) {
		t.Fatalf("order %v", order)
	}
	got, err = s.ListConversations(ctx, "alice", store.ListOptions{Limit: 2})
	must(t, err)
	if len(got) != 2 || got[0].ID != "a-5" || got[1].ID != "a-4" {
		t.Fatalf("limit: %+v", got)
	}
	got, err = s.ListConversations(ctx, "alice", store.ListOptions{Since: start.Add(3 * time.Hour)})
	must(t, err)
	if len(got) != 3 || got[2].ID != "a-3" {
		t.Fatalf("since: %+v", got)
	}
	got, err = s.ListConversations(ctx, "carol", store.ListOptions{})
	must(t, err)
	if len(got) != 0 {
		t.Fatalf("stranger sees %+v", got)
	}
}

func scopes(t *testing.T, f Factory) {
	s, _, _ := newStore(t, f, nil)
	ctx := context.Background()
	crewA := store.ScopeRef{Scope: store.ScopeCrew, Ref: "crew-a"}
	crewB := store.ScopeRef{Scope: store.ScopeCrew, Ref: "crew-b"}
	alice := store.ScopeRef{Scope: store.ScopePerson, Ref: "alice"}
	bob := store.ScopeRef{Scope: store.ScopePerson, Ref: "bob"}
	for _, w := range []struct {
		ref store.ScopeRef
		id  string
	}{{moot, "m"}, {crewA, "a"}, {crewB, "b"}, {alice, "al"}, {bob, "bo"}} {
		if r := mustWrite(t, s, w.ref, fact(w.id, "the shared cluster notes about storage", "", "")); r.Status != store.Accepted {
			t.Fatalf("%s: %+v", w.id, r)
		}
	}
	q := store.RecallQuery{Text: "cluster storage notes", Vector: embed("cluster storage notes"), K: 10}
	for _, c := range []struct {
		ref  store.ScopeRef
		want string
	}{{moot, "m"}, {crewA, "a"}, {crewB, "b"}, {alice, "al"}, {bob, "bo"}} {
		hits, err := s.Recall(ctx, c.ref, q)
		must(t, err)
		if !equal(ids(hits), []string{c.want}) {
			t.Fatalf("scope %v: got %v want [%s]", c.ref, ids(hits), c.want)
		}
	}
}

func recallTopK(t *testing.T, f Factory) {
	s, clk, _ := newStore(t, f, nil)
	ctx := context.Background()
	texts := map[string]string{
		"gpu":   "GPU nodes drain slowly during upgrades",
		"disk":  "Disk pressure evicts pods on worker nodes",
		"dns":   "CoreDNS caches negative answers for thirty seconds",
		"upg":   "Upgrades of GPU nodes need a cordon first",
		"misc1": "Weekly backups run on Sunday night",
		"misc2": "Certificates renew by themselves",
	}
	for _, id := range []string{"gpu", "disk", "dns", "upg", "misc1", "misc2"} {
		mustWrite(t, s, moot, fact(id, texts[id], "", ""))
		clk.Advance(time.Second)
	}
	q := "GPU nodes upgrades"
	hits, err := s.Recall(ctx, moot, store.RecallQuery{Text: q, Vector: embed(q), K: 2})
	must(t, err)
	if len(hits) != 2 {
		t.Fatalf("want 2 hits, got %v", ids(hits))
	}
	got := map[string]bool{hits[0].Fact.ID: true, hits[1].Fact.ID: true}
	if !got["gpu"] || !got["upg"] {
		t.Fatalf("top 2 = %v, want gpu and upg", ids(hits))
	}
	if hits[0].Score < hits[1].Score {
		t.Fatalf("hits not ordered by score: %+v", hits)
	}
	hits, err = s.Recall(ctx, moot, store.RecallQuery{Text: q, Vector: embed(q), K: 1})
	must(t, err)
	if len(hits) != 1 {
		t.Fatalf("k=1 gave %d", len(hits))
	}
	if hits[0].Fact.Text != texts[hits[0].Fact.ID] || hits[0].Fact.Scope != store.ScopeMoot {
		t.Fatalf("stored fact differs: %+v", hits[0].Fact)
	}
}

func merge(t *testing.T, f Factory) {
	s, _, cfg := newStore(t, f, nil)
	r := mustWrite(t, s, moot, fact("f", "backups run nightly", "conv-1", "alice"))
	if r.Status != store.Accepted {
		t.Fatalf("first write: %+v", r)
	}
	r = mustWrite(t, s, moot, fact("f", "backups run nightly", "conv-2", "bob"))
	if r.Status != store.Merged {
		t.Fatalf("second write: %+v", r)
	}
	hits, err := s.Recall(context.Background(), moot, store.RecallQuery{Text: "backups nightly", Vector: embed("backups nightly"), K: 5})
	must(t, err)
	if len(hits) != 1 || len(hits[0].Fact.Sources) != 2 {
		t.Fatalf("want one fact with two sources, got %+v", hits)
	}
	for _, src := range hits[0].Fact.Sources {
		if src.PrincipalHash == "alice" || src.PrincipalHash == "bob" || src.PrincipalHash != store.HashPrincipal(cfg.HashKey, "alice") && src.PrincipalHash != store.HashPrincipal(cfg.HashKey, "bob") {
			t.Fatalf("provenance must hold the keyed hash only: %+v", src)
		}
	}
}

func promote(t *testing.T, f Factory) {
	s, _, _ := newStore(t, f, nil)
	ctx := context.Background()
	crew := store.ScopeRef{Scope: store.ScopeCrew, Ref: "retiring"}
	other := store.ScopeRef{Scope: store.ScopeCrew, Ref: "staying"}
	mustWrite(t, s, crew, fact("p1", "ingress controller restarts need a drain", "c1", "alice"))
	mustWrite(t, s, crew, fact("p2", "registry mirror is slow after midnight", "c2", "alice"))
	mustWrite(t, s, other, fact("s1", "unrelated crew note on ingress", "c3", ""))
	mustWrite(t, s, moot, fact("p2", "registry mirror is slow after midnight", "c9", "bob"))
	n, err := s.PromoteCrew(ctx, "retiring")
	must(t, err)
	if n != 2 {
		t.Fatalf("promoted %d, want 2", n)
	}
	q := store.RecallQuery{Text: "ingress registry mirror drain", Vector: embed("ingress registry mirror drain"), K: 10}
	hits, err := s.Recall(ctx, crew, q)
	must(t, err)
	if len(hits) != 0 {
		t.Fatalf("crew scope not emptied: %v", ids(hits))
	}
	hits, err = s.Recall(ctx, moot, q)
	must(t, err)
	byID := map[string]store.StoredFact{}
	for _, h := range hits {
		byID[h.Fact.ID] = h.Fact
	}
	if len(byID) != 2 || len(byID["p1"].Sources) != 1 || len(byID["p2"].Sources) != 2 {
		t.Fatalf("moot after promotion: %+v", byID)
	}
	hits, err = s.Recall(ctx, other, q)
	must(t, err)
	if !equal(ids(hits), []string{"s1"}) {
		t.Fatalf("other crew disturbed: %v", ids(hits))
	}
}

func audit(t *testing.T, f Factory) {
	s, clk, cfg := newStore(t, f, nil)
	ctx := context.Background()
	start := clk.Now()
	must(t, s.AppendAudit(ctx, store.AuditEntry{Principal: "alice", Action: "crew.form", Objects: []string{"crew/x"}}))
	clk.Advance(time.Minute)
	must(t, s.AppendAudit(ctx, store.AuditEntry{Principal: "bob", Action: "export", Objects: []string{"conv/1", "conv/2"}}))
	clk.Advance(time.Minute)
	must(t, s.AppendAudit(ctx, store.AuditEntry{Principal: "alice", Action: "export", Objects: []string{"conv/3"}}))
	clk.Advance(time.Minute)
	must(t, s.AppendAudit(ctx, store.AuditEntry{Action: "system.tick"}))
	all, err := s.ListAudit(ctx, store.AuditQuery{})
	must(t, err)
	if len(all) != 4 {
		t.Fatalf("want 4 entries, got %+v", all)
	}
	if all[0].Action != "system.tick" || all[3].Action != "crew.form" {
		t.Fatalf("newest first expected: %+v", all)
	}
	for _, r := range all {
		if r.PrincipalHash == "alice" || r.PrincipalHash == "bob" {
			t.Fatalf("raw principal in audit: %+v", r)
		}
	}
	h := store.HashPrincipal(cfg.HashKey, "alice")
	a, err := s.ListAudit(ctx, store.AuditQuery{Principal: "alice"})
	must(t, err)
	if len(a) != 2 || a[0].PrincipalHash != h {
		t.Fatalf("by principal: %+v", a)
	}
	e, err := s.ListAudit(ctx, store.AuditQuery{Action: "export"})
	must(t, err)
	if len(e) != 2 || len(e[1].Objects) != 2 {
		t.Fatalf("by action: %+v", e)
	}
	e, err = s.ListAudit(ctx, store.AuditQuery{Since: start.Add(90 * time.Second), Limit: 1})
	must(t, err)
	if len(e) != 1 || e[0].Action != "system.tick" {
		t.Fatalf("since+limit: %+v", e)
	}
}

func fitness(t *testing.T, f Factory) {
	s, clk, _ := newStore(t, f, nil)
	ctx := context.Background()
	start := clk.Now()
	add := func(run, scen string, score float64) bool {
		ins, err := s.AppendFitness(ctx, store.FitnessScore{RunID: run, Crew: "pilot", Suite: "core", Scenario: scen, Score: score})
		must(t, err)
		clk.Advance(time.Hour)
		return ins
	}
	if !add("r1", "s1", 100) || !add("r1", "s2", 0) || !add("r2", "s1", 100) {
		t.Fatal("first inserts must report inserted")
	}
	if add("r1", "s1", 50) {
		t.Fatal("duplicate (run, scenario) must not insert")
	}
	_, err := s.AppendFitness(ctx, store.FitnessScore{RunID: "x", Crew: "other", Suite: "core", Scenario: "s1", Score: 1})
	must(t, err)
	h, err := s.FitnessHistory(ctx, store.FitnessQuery{Crew: "pilot"})
	must(t, err)
	if len(h) != 3 || h[0].RunID != "r2" || h[2].Score != 100 {
		t.Fatalf("history: %+v", h)
	}
	h, err = s.FitnessHistory(ctx, store.FitnessQuery{Crew: "pilot", Scenario: "s1", Limit: 1})
	must(t, err)
	if len(h) != 1 || h[0].RunID != "r2" {
		t.Fatalf("scenario+limit: %+v", h)
	}
	h, err = s.FitnessHistory(ctx, store.FitnessQuery{Crew: "pilot", Since: start.Add(90 * time.Minute)})
	must(t, err)
	if len(h) != 1 || h[0].RunID != "r2" {
		t.Fatalf("since: %+v", h)
	}
}

func eraseConversation(t *testing.T, f Factory) {
	s, _, _ := newStore(t, f, nil)
	ctx := context.Background()
	_, err := s.Claim(ctx, "c1", "alice", "one")
	must(t, err)
	_, err = s.Claim(ctx, "c2", "alice", "two")
	must(t, err)
	must(t, s.AppendTurn(ctx, "c1", "alice", store.Turn{Role: "user", Text: "secret plan"}))
	mustWrite(t, s, moot, fact("only", "learned only in conversation one", "c1", "alice"))
	mustWrite(t, s, moot, fact("both", "learned in one and confirmed in two", "c1", "alice"))
	mustWrite(t, s, moot, fact("both", "learned in one and confirmed in two", "c2", "alice"))
	mustWrite(t, s, moot, fact("other", "learned in conversation two", "c2", "alice"))
	rep, err := s.EraseConversation(ctx, "c1")
	must(t, err)
	if rep.Conversations != 1 || rep.Facts != 1 || rep.SourcesDropped != 1 {
		t.Fatalf("report %+v", rep)
	}
	if _, err := s.GetConversation(ctx, "c1", "alice"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("conversation survived: %v", err)
	}
	if _, err := s.GetConversation(ctx, "c2", "alice"); err != nil {
		t.Fatalf("other conversation lost: %v", err)
	}
	hits, err := s.Recall(ctx, moot, store.RecallQuery{Text: "learned conversation one two confirmed", Vector: embed("learned conversation one two confirmed"), K: 10})
	must(t, err)
	got := map[string]int{}
	for _, h := range hits {
		got[h.Fact.ID] = len(h.Fact.Sources)
	}
	if len(got) != 2 || got["both"] != 1 || got["other"] != 1 {
		t.Fatalf("facts after erase: %v", got)
	}
	a, err := s.ListAudit(ctx, store.AuditQuery{Action: "erase.conversation"})
	must(t, err)
	if len(a) != 1 || !equal(a[0].Objects, []string{"c1"}) {
		t.Fatalf("erasure audit: %+v", a)
	}
}

// erasePrincipal is the review's M3: erasure by person after the hot window
// has passed and after crew facts were promoted to the Moot.
func erasePrincipal(t *testing.T, f Factory) {
	s, clk, _ := newStore(t, f, nil)
	ctx := context.Background()
	crew := store.ScopeRef{Scope: store.ScopeCrew, Ref: "c"}
	alice := store.ScopeRef{Scope: store.ScopePerson, Ref: "alice"}
	bob := store.ScopeRef{Scope: store.ScopePerson, Ref: "bob"}
	for _, c := range []struct{ id, owner string }{{"a1", "alice"}, {"a2", "alice"}, {"b1", "bob"}} {
		_, err := s.Claim(ctx, c.id, c.owner, c.id)
		must(t, err)
		must(t, s.AppendTurn(ctx, c.id, c.owner, store.Turn{Role: "user", Text: "hello"}))
	}
	mustWrite(t, s, alice, fact("al", "alice prefers terse answers", "a1", "alice"))
	mustWrite(t, s, bob, fact("bo", "bob prefers long answers", "b1", "bob"))
	mustWrite(t, s, crew, fact("derived", "alice runs the staging namespace", "a1", "alice"))
	mustWrite(t, s, crew, fact("shared", "the nightly job fails on mondays", "a2", "alice"))
	mustWrite(t, s, crew, fact("shared", "the nightly job fails on mondays", "b1", "bob"))
	mustWrite(t, s, crew, fact("bobs", "bob owns the dns zone", "b1", "bob"))
	_, err := s.PromoteCrew(ctx, "c")
	must(t, err)
	must(t, s.AppendAudit(ctx, store.AuditEntry{Principal: "alice", Action: "ask", Objects: []string{"a1"}}))

	// Forty days later the conversations are past their 30 day retention, so
	// only the facts still link alice to what she produced.
	clk.Advance(40 * 24 * time.Hour)
	swept, err := s.Sweep(ctx)
	must(t, err)
	if swept < 3 {
		t.Fatalf("the three conversations should have been swept, got %d", swept)
	}
	rep, err := s.ErasePrincipal(ctx, "alice")
	must(t, err)
	if rep.Facts != 2 { // "derived" (moot) and "al" (person)
		t.Fatalf("report %+v", rep)
	}
	if rep.SourcesDropped != 1 { // "shared" keeps bob's source
		t.Fatalf("report %+v", rep)
	}
	q := store.RecallQuery{Text: "alice bob nightly job dns staging answers", Vector: embed("alice bob nightly job dns staging answers"), K: 20}
	hits, err := s.Recall(ctx, moot, q)
	must(t, err)
	got := map[string]int{}
	for _, h := range hits {
		got[h.Fact.ID] = len(h.Fact.Sources)
	}
	if len(got) != 2 || got["shared"] != 1 || got["bobs"] != 1 {
		t.Fatalf("moot after erasure: %v", got)
	}
	hits, err = s.Recall(ctx, alice, q)
	must(t, err)
	if len(hits) != 0 {
		t.Fatalf("person scope survived: %v", ids(hits))
	}
	hits, err = s.Recall(ctx, bob, q)
	must(t, err)
	if !equal(ids(hits), []string{"bo"}) {
		t.Fatalf("bob disturbed: %v", ids(hits))
	}
	if got, _ := s.ListConversations(ctx, "alice", store.ListOptions{}); len(got) != 0 {
		t.Fatalf("alice still lists %+v", got)
	}
	// audit is content-free and append-only: alice's entries stay, and the
	// erasure itself is recorded.
	a, err := s.ListAudit(ctx, store.AuditQuery{Action: "erase.principal"})
	must(t, err)
	if len(a) != 1 {
		t.Fatalf("erasure audit: %+v", a)
	}
	if k, _ := s.ListAudit(ctx, store.AuditQuery{Principal: "alice", Action: "ask"}); len(k) != 1 {
		t.Fatalf("alice's content-free audit row must remain: %+v", k)
	}
}

func retention(t *testing.T, f Factory) {
	s, clk, _ := newStore(t, f, func(c *store.Config) {
		c.ConversationRetention = 2 * time.Hour
		c.PersonFactRetention = 3 * time.Hour
	})
	ctx := context.Background()
	alice := store.ScopeRef{Scope: store.ScopePerson, Ref: "alice"}
	_, err := s.Claim(ctx, "old", "alice", "old")
	must(t, err)
	must(t, s.AppendTurn(ctx, "old", "alice", store.Turn{Role: "user", Text: "x"}))
	_, err = s.Claim(ctx, "live", "alice", "live")
	must(t, err)
	mustWrite(t, s, alice, fact("pf", "person fact", "", ""))
	mustWrite(t, s, moot, fact("mf", "moot fact never expires", "", ""))
	clk.Advance(time.Hour)
	must(t, s.AppendTurn(ctx, "live", "alice", store.Turn{Role: "user", Text: "still here"})) // slides live's window
	clk.Advance(90 * time.Minute)                                                             // old: 2.5h idle, live: 1.5h idle, person fact 2.5h
	if _, err := s.GetConversation(ctx, "old", "alice"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired conversation readable before Sweep: %v", err)
	}
	l, err := s.ListConversations(ctx, "alice", store.ListOptions{})
	must(t, err)
	if len(l) != 1 || l[0].ID != "live" {
		t.Fatalf("list must hide expired: %+v", l)
	}
	if _, err := s.Claim(ctx, "old", "mallory", "reuse"); err != nil {
		t.Fatal(err)
	}
	r, err := s.Claim(ctx, "old", "mallory", "reuse")
	must(t, err)
	if r.Owner != "mallory" {
		t.Fatalf("expired owner record must not block a new claim: %+v", r)
	}
	clk.Advance(time.Hour) // person fact at 3.5h: expired
	hits, err := s.Recall(ctx, alice, store.RecallQuery{Text: "person fact", Vector: embed("person fact"), K: 5})
	must(t, err)
	if len(hits) != 0 {
		t.Fatalf("expired person fact recalled: %v", ids(hits))
	}
	n, err := s.Sweep(ctx)
	must(t, err)
	if n < 2 { // live conversation is at 2.5h idle now too: old/live both go; person fact goes
		t.Fatalf("sweep removed %d", n)
	}
	n, err = s.Sweep(ctx)
	must(t, err)
	if n != 0 {
		t.Fatalf("second sweep removed %d, want 0", n)
	}
	hits, err = s.Recall(ctx, moot, store.RecallQuery{Text: "moot fact never expires", Vector: embed("moot fact never expires"), K: 5})
	must(t, err)
	if !equal(ids(hits), []string{"mf"}) {
		t.Fatalf("moot fact must survive: %v", ids(hits))
	}
}

func peopleOff(t *testing.T, f Factory) {
	s, clk, _ := newStore(t, f, func(c *store.Config) {
		c.People = false
		c.ConversationRetention = 30 * 24 * time.Hour // clamped to the hot window
	})
	ctx := context.Background()
	_, err := s.Claim(ctx, "c1", "alice", "t")
	must(t, err)
	must(t, s.AppendTurn(ctx, "c1", "alice", store.Turn{Role: "user", Text: "x"}))
	if r := mustWrite(t, s, store.ScopeRef{Scope: store.ScopePerson, Ref: "alice"}, fact("p", "person fact", "", "")); r.Status != store.Rejected {
		t.Fatalf("person memory must be rejected: %+v", r)
	}
	if r := mustWrite(t, s, moot, fact("m1", "identified project fact", "c1", "alice")); r.Status != store.Rejected {
		t.Fatalf("identified source must be rejected: %+v", r)
	}
	if r := mustWrite(t, s, moot, fact("m2", "anonymous project fact", "c1", "")); r.Status != store.Accepted {
		t.Fatalf("anonymous project fact must be accepted: %+v", r)
	}
	clk.Advance(store.HotWindow - time.Minute)
	if _, err := s.GetConversation(ctx, "c1", "alice"); err != nil {
		t.Fatalf("inside the hot window: %v", err)
	}
	clk.Advance(2 * time.Minute)
	if _, err := s.GetConversation(ctx, "c1", "alice"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("past the hot window must be gone: %v", err)
	}
	hits, err := s.Recall(ctx, moot, store.RecallQuery{Text: "project fact", Vector: embed("project fact"), K: 5})
	must(t, err)
	if !equal(ids(hits), []string{"m2"}) || len(hits[0].Fact.Sources) != 1 || hits[0].Fact.Sources[0].PrincipalHash != "" {
		t.Fatalf("project fact must carry no person: %+v", hits)
	}
	// Erasure after the window still reaches the fact through its conversation.
	rep, err := s.ErasePrincipal(ctx, "alice")
	must(t, err)
	if rep.Facts != 1 {
		t.Fatalf("the fact derived only from alice's conversation must go: %+v", rep)
	}
	hits, err = s.Recall(ctx, moot, store.RecallQuery{Text: "project fact", Vector: embed("project fact"), K: 5})
	must(t, err)
	if len(hits) != 0 {
		t.Fatalf("fact survived: %v", ids(hits))
	}
}

func badVector(t *testing.T, f Factory) {
	s, _, _ := newStore(t, f, nil)
	_, err := s.Write(context.Background(), moot, store.Fact{ID: "x", Text: "t", Vector: []float32{1, 2, 3}})
	if !errors.Is(err, store.ErrBadVector) {
		t.Fatalf("want ErrBadVector, got %v", err)
	}
}

func failClosed(t *testing.T, f Factory) {
	s, _, _ := newStore(t, f, nil)
	_, err := s.Claim(context.Background(), "c", "alice", "t")
	must(t, err)
	must(t, s.Close())
	if _, err := s.Claim(context.Background(), "d", "alice", "t"); err == nil {
		t.Fatal("claim on a closed store must fail, not succeed")
	}
	if _, err := s.GetConversation(context.Background(), "c", "alice"); err == nil {
		t.Fatal("read on a closed store must fail, not report not found as success")
	} else if errors.Is(err, store.ErrNotFound) {
		t.Fatal("an unreachable store must not look like an empty one")
	}
}

// semantic is the only gated test: recall by meaning needs vectors in the
// backend. The gate reads the declared capability, not the backend's name.
func semantic(t *testing.T, f Factory) {
	s, _, _ := newStore(t, f, nil)
	if !s.Capabilities().SemanticRecall {
		t.Skip("backend declares word-overlap recall only")
	}
	ctx := context.Background()
	mustWrite(t, s, moot, fact("auto", "The automobile needs service every spring", "", ""))
	mustWrite(t, s, moot, fact("food", "Pasta water should taste like the sea", "", ""))
	q := "my car"
	hits, err := s.Recall(ctx, moot, store.RecallQuery{Text: q, Vector: embed(q), K: 1})
	must(t, err)
	if !equal(ids(hits), []string{"auto"}) {
		t.Fatalf("semantic recall: %v", ids(hits))
	}
}
