// Package contract is the one contract test suite. It never learns which
// backend it runs against: it sees store.Store, a Config and a clock. The only
// branch is on the declared Capabilities().SemanticRecall. A change that makes
// a test branch on a backend is a contract change and is reviewed as one.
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

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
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

const vehicle = "vehicle"

var concepts = map[string]string{"car": vehicle, "automobile": vehicle, "truck": vehicle}

// Embed is a deterministic stand-in for a model server: hashed bag of words,
// with a few synonyms folded together so meaning can differ from words.
func Embed(text string) []float32 {
	v := make([]float32, Dim)
	for _, w := range store.Words(text) {
		if c, ok := concepts[w]; ok {
			w = c
		}
		h := fnv.New32a()
		_, _ = h.Write([]byte(w))
		v[h.Sum32()%Dim]++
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

// harness is one store under test with its movable clock.
type harness struct {
	t   *testing.T
	s   store.Store
	clk *Clock
	cfg store.Config
	ctx context.Context
}

func newHarness(t *testing.T, f Factory, mod func(*store.Config)) *harness {
	t.Helper()
	clk := &Clock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	cfg := store.Config{
		People:                true,
		ConversationRetention: 30 * 24 * time.Hour,
		PersonFactRetention:   90 * 24 * time.Hour,
		HashKey:               []byte("contract-test-key-0123456789"),
		VectorDim:             Dim,
		Now:                   clk.Now,
	}
	if mod != nil {
		mod(&cfg)
	}
	s := f(t, cfg)
	t.Cleanup(func() { _ = s.Close() })
	return &harness{t: t, s: s, clk: clk, cfg: cfg, ctx: context.Background()}
}

func (h *harness) must(err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatal(err)
	}
}

// defaultConv is the conversation a fact comes from when a test names none: a Moot or
// crew fact always names one.
const defaultConv = "conv-default"

// fact is a fact with the suite's embedding of its text.
func fact(id, text, conv, principal string) store.Fact {
	if conv == "" {
		conv = defaultConv
	}
	return store.Fact{ID: id, Text: text, Vector: Embed(text), Source: store.Source{ConversationID: conv,
		Principal: principal}}
}

// bare is a fact with no vector, from the default conversation.
func bare(id, text string) store.Fact {
	return store.Fact{ID: id, Text: text, Source: store.Source{ConversationID: defaultConv}}
}

func (h *harness) write(ref store.ScopeRef, f store.Fact) store.Receipt {
	h.t.Helper()
	r, err := h.s.Write(h.ctx, ref, f)
	h.must(err)
	return r
}

// wantStatus writes a fact and checks the receipt's status.
func (h *harness) wantStatus(ref store.ScopeRef, f store.Fact, want store.ReceiptStatus) {
	h.t.Helper()
	if r := h.write(ref, f); r.Status != want {
		h.t.Fatalf("writing %s: want %s, got %+v", f.ID, want, r)
	}
}

// put writes facts and moves the clock a second after each, so recency is defined.
func (h *harness) put(ref store.ScopeRef, texts ...[2]string) {
	h.t.Helper()
	for _, tx := range texts {
		h.write(ref, fact(tx[0], tx[1], "", ""))
		h.clk.Advance(time.Second)
	}
}

func (h *harness) recall(ref store.ScopeRef, text string, k int) []store.Hit {
	h.t.Helper()
	hits, err := h.s.Recall(h.ctx, ref, store.RecallQuery{Text: text, Vector: Embed(text), K: k})
	h.must(err)
	return hits
}

func (h *harness) claim(id, owner string) {
	h.t.Helper()
	_, err := h.s.Claim(h.ctx, id, owner, id)
	h.must(err)
}

func (h *harness) turn(id, owner, text string) {
	h.t.Helper()
	h.must(h.s.AppendTurn(h.ctx, id, owner, store.Turn{Role: roleUser, Text: text}))
}

// wantNotFound checks that the owner no longer reads the conversation.
func (h *harness) wantNotFound(id, owner, why string) {
	h.t.Helper()
	if _, err := h.s.GetConversation(h.ctx, id, owner); !errors.Is(err, store.ErrNotFound) {
		h.t.Fatalf("%s: want ErrNotFound, got %v", why, err)
	}
}

// wantReadable checks that the owner reads the conversation.
func (h *harness) wantReadable(id, owner, why string) {
	h.t.Helper()
	if _, err := h.s.GetConversation(h.ctx, id, owner); err != nil {
		h.t.Fatalf("%s: %v", why, err)
	}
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

func (h *harness) wantIDs(got []store.Hit, want ...string) {
	h.t.Helper()
	if !equal(ids(got), want) {
		h.t.Fatalf("got %v, want %v", ids(got), want)
	}
}

// sourceCounts maps fact id to its number of sources.
func sourceCounts(hits []store.Hit) map[string]int {
	out := map[string]int{}
	for _, h := range hits {
		out[h.Fact.ID] = len(h.Fact.Sources)
	}
	return out
}

func crewRef(name string) store.ScopeRef { return store.ScopeRef{Scope: store.ScopeCrew, Ref: name} }

func personRef(name string) store.ScopeRef {
	return store.ScopeRef{Scope: store.ScopePerson, Ref: name}
}

// Names the suite reuses.
const (
	alice    = "alice"
	bob      = "bob"
	pilot    = "pilot"
	roleUser = "user"
)

var moot = store.ScopeRef{Scope: store.ScopeMoot}

// Run runs the suite. Every subtest runs for every backend, unconditionally,
// except SemanticRecall, which is gated on the declared capability.
func Run(t *testing.T, f Factory) {
	suite := []struct {
		name string
		run  func(*testing.T, Factory)
	}{
		{"ClaimRace", claimRace},
		{"AppendAndGetByOwner", appendGet},
		{"ListByOwnerSinceLimit", listBy},
		{"MemoryScopesAreIsolated", scopes},
		{"RecallTopK", recallTopK},
		{"RecallWhenNothingIsRelevant", recallNothingRelevant},
		{"RecallFindsFactWithoutVector", recallWithoutVector},
		{"WriteSameTextMergesProvenance", mergeSameText},
		{"WriteOtherTextReplaces", replaceText},
		{"WriteModesAddAndEdit", writeModes},
		{"WriteModesAndForgottenFacts", writeModesForgotten},
		{"WriteModesAreAtomic", writeModesAreAtomic},
		{"AttributesAndInputLimits", attributesAndLimits},
		{"CredentialsAreRefused", credentialsRefused},
		{"PromoteCrewToMoot", promote},
		{"ScopeNamesNeverCollide", scopeNames},
		{"PromotionLeavesPeopleAlone", promoteLeavesPeople},
		{"PromoteCrewWithNoFacts", promoteCrewWithNoFacts},
		{"DeleteOneFactByScope", deleteFactByScope},
		{"EraseScopeMoot", eraseScopeMoot},
		{"EraseScopeCrew", eraseScopeCrew},
		{"EraseScopePerson", eraseScopePerson},
		{"TrialScopeIsItsOwn", trialScopeIsItsOwn},
		{"TrialScopeReferences", trialScopeRefs},
		{"EraseScopeTrial", eraseScopeTrial},
		{"TrialScopeExportAndReindex", trialScopeExportAndReindex},
		{"ErasureRulesSharedAndSourcelessFacts", erasureRules},
		{"ExportByScope", exportByScope},
		{"ExportCarriesWhenAFactExpires", exportCarriesExpiry},
		{"ExportHidesExpiredFacts", exportHidesExpired},
		{"PromoteKeepsTheMootsText", promoteKeepsMootText},
		{"PromoteReplacesAnExpiredTarget", promoteExpiredTarget},
		{"LeastRecentlyUsedEviction", eviction},
		{"PersonFactCap", personCap},
		{"FactTimeToLive", factTTL},
		{"Reindex", reindex},
		{"AuditAppendAndList", audit},
		{"FitnessHistory", fitness},
		{"AuditIsContentFree", auditContentFree},
		{"EraseConversation", eraseConversation},
		{"EraseReachesExpiredUnsweptFacts", eraseExpired},
		{"ErasePrincipalReachesPromotedFacts", erasePrincipal},
		{"RetentionExpiryAndSweep", retention},
		{"PeopleOffSwitch", peopleOff},
		{"ForgetByConversation", forgetByConversation},
		{"ForgetByPrincipal", forgetByPrincipal},
		{"ForgetByScope", forgetByScope},
		{"ForgetByID", forgetByID},
		{"ForgottenIsPerScope", forgottenIsPerScope},
		{"HousekeepingForgetsNothing", notForgottenByHousekeeping},
		{"ForgottenRefusesBadAsks", forgottenRefusesBadAsks},
		{"BadVectorRejected", badVector},
		{"FailsClosedWhenClosed", failClosed},
		{"SemanticRecall", semantic},
	}
	for _, c := range suite {
		t.Run(c.name, func(t *testing.T) { c.run(t, f) })
	}
}

func idsOf(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s-%d", prefix, i)
	}
	return out
}
