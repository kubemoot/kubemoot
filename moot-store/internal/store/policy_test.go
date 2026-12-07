package store_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// crewPilot is a crew name the tests reuse.
const crewPilot = "pilot"

var cfg = store.Config{People: true, HashKey: []byte("policy-test-key-0123456789"), VectorDim: 3}

func TestConfigValidateAndDefaults(t *testing.T) {
	for name, c := range map[string]store.Config{
		"no key":         {VectorDim: 3},
		"short key":      {HashKey: []byte("short"), VectorDim: 3},
		"no dimension":   {HashKey: cfg.HashKey},
		"huge dimension": {HashKey: cfg.HashKey, VectorDim: 20000},
	} {
		if err := c.Validate(); !errors.Is(err, store.ErrConfig) {
			t.Errorf("%s: want ErrConfig, got %v", name, err)
		}
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	d := cfg.WithDefaults()
	if d.MaxFacts != store.DefaultMaxFacts || d.MaxPersonFacts != store.DefaultMaxPersonFacts ||
		d.TouchAfter != store.DefaultTouchAfter || d.MinSimilarity != store.DefaultMinSimilarity {
		t.Fatalf("defaults: %+v", d)
	}
	if got := (store.Config{MaxFacts: 7}).WithDefaults().MaxFacts; got != 7 {
		t.Fatalf("a set value stays: %d", got)
	}
}

func TestPeopleSwitchClampsConversationRetention(t *testing.T) {
	off := store.Config{People: false, ConversationRetention: 30 * 24 * time.Hour}
	if got := off.EffectiveConversationRetention(); got != store.HotWindow {
		t.Fatalf("people off clamps to the hot window: %v", got)
	}
	if got := (store.Config{}).EffectiveConversationRetention(); got != store.HotWindow {
		t.Fatalf("people off with no retention is the hot window: %v", got)
	}
	short := store.Config{People: false, ConversationRetention: time.Hour}
	if got := short.EffectiveConversationRetention(); got != time.Hour {
		t.Fatalf("a shorter retention stays: %v", got)
	}
	on := store.Config{People: true}
	if got := on.EffectiveConversationRetention(); got != 0 || !on.ConversationExpiry().IsZero() {
		t.Fatalf("people on with no retention keeps: %v", got)
	}
}

func TestClamps(t *testing.T) {
	for in, want := range map[int]int{-1: store.DefaultRecallK, 0: store.DefaultRecallK, 7: 7, 10000: store.MaxRecall} {
		if got := store.RecallK(in); got != want {
			t.Errorf("RecallK(%d) = %d, want %d", in, got, want)
		}
	}
	for in, want := range map[int]int{-5: store.DefaultListLimit, 0: store.DefaultListLimit, 9: 9,
		99999: store.MaxList} {
		if got := store.ListLimit(in); got != want {
			t.Errorf("ListLimit(%d) = %d, want %d", in, got, want)
		}
	}
}

type writeCase struct {
	name    string
	cfg     store.Config
	ref     store.ScopeRef
	fact    store.Fact
	refused string
	invalid bool
}

func (c writeCase) check(t *testing.T) {
	t.Helper()
	rc, err := store.CheckWrite(c.cfg, c.ref, c.fact)
	switch {
	case c.invalid:
		if err == nil {
			t.Errorf("%s: want an error", c.name)
		}
	case err != nil:
		t.Errorf("%s: unexpected error %v", c.name, err)
	case c.refused != "":
		if rc == nil || rc.Status != store.Rejected || !strings.Contains(rc.Reason, c.refused) {
			t.Errorf("%s: want a refusal about %q, got %+v", c.name, c.refused, rc)
		}
	case rc != nil:
		t.Errorf("%s: unexpected refusal %+v", c.name, rc)
	}
}

func TestCheckWriteTheDataRule(t *testing.T) {
	off := cfg
	off.People = false
	moot := store.ScopeRef{Scope: store.ScopeMoot}
	person := store.ScopeRef{Scope: store.ScopePerson, Ref: "a"}
	plain := store.Fact{ID: "f", Text: "the mirror is slow", Source: store.Source{ConversationID: "c"}}
	secret := "token ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	cases := []writeCase{
		{name: "plain fact", cfg: cfg, ref: moot, fact: plain},
		{name: "person memory with people off", cfg: off, ref: person, fact: plain, refused: "person memory"},
		{name: "identified source with people off", cfg: off, ref: moot, refused: "identified source",
			fact: store.Fact{ID: "f", Text: "x", Source: store.Source{ConversationID: "c", Principal: "a"}}},
		{name: "conversation source with people off", cfg: off, ref: moot,
			fact: store.Fact{ID: "f", Text: "x", Source: store.Source{ConversationID: "c"}}},
		{name: "a credential", cfg: cfg, ref: moot, refused: "credential",
			fact: store.Fact{ID: "f", Text: secret, Source: store.Source{ConversationID: "c"}}},
		{name: "a credential in a label", cfg: cfg, ref: moot, refused: "credential",
			fact: store.Fact{ID: "f", Text: "x", Source: store.Source{ConversationID: "c"},
				Attributes: map[string]string{"k": "password=hunter2hunter2"}}},
	}
	for _, c := range cases {
		c.check(t)
	}
}

func TestCheckWriteMalformed(t *testing.T) {
	moot := store.ScopeRef{Scope: store.ScopeMoot}
	cases := []writeCase{
		{name: "blank text", cfg: cfg, ref: moot, fact: store.Fact{ID: "f", Text: " \n"}, invalid: true},
		{name: "no conversation", cfg: cfg, ref: moot, fact: store.Fact{ID: "f", Text: "x"}, invalid: true},
		{name: "a long principal", cfg: cfg, ref: moot, invalid: true,
			fact: store.Fact{ID: "f", Text: "x", Source: store.Source{ConversationID: "c", Principal: strings.Repeat("p", 257)}}},
		{name: "no id", cfg: cfg, ref: moot, fact: store.Fact{Text: "x"}, invalid: true},
		{name: "long id", cfg: cfg, ref: moot, fact: store.Fact{ID: strings.Repeat("i", 257), Text: "x"}, invalid: true},
		{name: "bad vector", cfg: cfg, ref: moot, fact: store.Fact{ID: "f", Text: "x", Vector: []float32{1}}, invalid: true},
		{name: "bad scope", cfg: cfg, ref: store.ScopeRef{Scope: "x"}, fact: store.Fact{ID: "f", Text: "x"}, invalid: true},
	}
	for _, c := range cases {
		c.check(t)
	}
}

func TestCheckRecall(t *testing.T) {
	moot := store.ScopeRef{Scope: store.ScopeMoot}
	huge := store.RecallQuery{Text: strings.Repeat("a", store.MaxFactBytes+1)}
	if err := store.CheckRecall(cfg, moot, huge); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("a huge question: %v", err)
	}
	if err := store.CheckRecall(cfg, moot, store.RecallQuery{Vector: []float32{1}}); !errors.Is(err, store.ErrBadVector) {
		t.Errorf("a wrong vector: %v", err)
	}
	bad := store.ScopeRef{Scope: store.ScopeCrew, Ref: "Not A Crew"}
	if err := store.CheckRecall(cfg, bad, store.RecallQuery{}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("a bad crew: %v", err)
	}
}

func TestCrewNames(t *testing.T) {
	for _, name := range []string{crewPilot, "a", "o-guide", "a1-b2"} {
		if !store.ValidCrew(name) {
			t.Errorf("%q is a crew name", name)
		}
	}
	for _, name := range []string{"", "Pilot", "a_b", "-a", "a-", "a.b", "a b", strings.Repeat("a", 64), "a/b"} {
		if store.ValidCrew(name) {
			t.Errorf("%q is not a crew name", name)
		}
	}
}

func TestCheckAuditAndFitness(t *testing.T) {
	if err := store.CheckAudit(store.AuditEntry{Action: "crew.form", Objects: []string{"crew/x", "conv:1"}}); err != nil {
		t.Errorf("ids and an action are what audit holds: %v", err)
	}
	for _, e := range []store.AuditEntry{
		{Action: "Crew Form"}, {Action: "x", Objects: []string{"two words"}}, {Action: "x", Objects: []string{"tab\there"}},
		{Action: "x", Principal: strings.Repeat("p", 257)},
	} {
		if err := store.CheckAudit(e); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("%+v must be invalid: %v", e, err)
		}
	}
	if err := store.CheckFitness(store.FitnessScore{Crew: crewPilot, RunID: "r", Scenario: "s"}); err != nil {
		t.Error(err)
	}
	for _, f := range []store.FitnessScore{{Crew: "Pilot", RunID: "r", Scenario: "s"}, {Crew: crewPilot, Scenario: "s"}, {Crew: crewPilot, RunID: "r"}} {
		if err := store.CheckFitness(f); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("%+v must be invalid: %v", f, err)
		}
	}
}

func TestValidators(t *testing.T) {
	if err := store.ValidateClaim("c", "", "t"); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("a claim needs an owner: %v", err)
	}
	if err := store.ValidateTurn(store.Turn{Role: "", Text: "x"}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("a turn needs a role: %v", err)
	}
	if err := store.ValidateAttributes(map[string]string{"": "v"}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("an attribute needs a key: %v", err)
	}
}

func TestTrialRefs(t *testing.T) {
	ref := store.TrialRef(crewPilot, "fit-1.v2")
	if ref != "pilot.fit-1.v2" || store.TrialCrew(ref) != crewPilot {
		t.Fatalf("the first dot splits the owner from the CrewFitness name: %q %q", ref, store.TrialCrew(ref))
	}
	if err := store.ValidateScope(store.ScopeRef{Scope: store.ScopeTrial, Ref: ref}); err != nil {
		t.Fatalf("a well-formed trial: %v", err)
	}
	for _, bad := range []string{"", "fit-1", "Pilot.fit-1", "pilot.", ".fit", "pilot.-fit", "pilot.fit-", "pilot.Fit",
		"pilot.fit/1", "pilot.fit 1", "pilot." + strings.Repeat("a", 260)} {
		if store.TrialCrew(bad) != "" {
			t.Errorf("%q names no owner", bad)
		}
		if err := store.ValidateScope(store.ScopeRef{Scope: store.ScopeTrial, Ref: bad}); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("%q must be an invalid trial scope: %v", bad, err)
		}
	}
	if got := store.ScopeObject(store.ScopeRef{Scope: store.ScopeTrial, Ref: ref}); got != "scope.trial.pilot.fit-1.v2" {
		t.Errorf("audit object: %q", got)
	}
}

func TestHashAndHandles(t *testing.T) {
	a, b := store.HashPrincipal(cfg.HashKey, "alice"), store.HashPrincipal([]byte("another-key-0123456789"), "alice")
	if a == "" || a == b || a == "alice" || len(a) != 32 {
		t.Fatalf("a keyed pseudonym differs per key and is not the principal: %q %q", a, b)
	}
	if store.HashPrincipal(cfg.HashKey, "") != "" {
		t.Fatal("empty stays empty")
	}
	h := store.Handle{Scope: store.ScopeCrew, Key: crewPilot, ID: "id with \x00 nul? no: plain id"}
	got, err := store.ParseHandle(h.Encode())
	if err != nil || got != h {
		t.Fatalf("round trip: %+v %v", got, err)
	}
}

func TestTrialHandles(t *testing.T) {
	for _, ok := range []store.Handle{{Scope: store.ScopeTrial, Key: "pilot.fit-1", ID: "x"},
		{Scope: store.ScopeTrial, Key: store.HashPrincipal(cfg.HashKey, "t"), ID: "x"}} {
		if got, err := store.ParseHandle(ok.Encode()); err != nil || got != ok {
			t.Fatalf("a trial handle round trips: %+v %v", got, err)
		}
	}
	if _, err := store.ParseHandle(store.Handle{Scope: store.ScopeTrial, Key: "fit-1", ID: "x"}.Encode()); err == nil {
		t.Error("a trial handle with no owner is invalid")
	}
	for _, bad := range []string{"", "!!!", "YQ", store.Handle{Scope: "galaxy", ID: "x"}.Encode(),
		store.Handle{Scope: store.ScopeMoot}.Encode()} {
		if _, err := store.ParseHandle(bad); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("%q must be invalid: %v", bad, err)
		}
	}
}

func TestWordsAndOverlap(t *testing.T) {
	got := store.Words("The GPU nodes, the gpu NODES: up to 3x!")
	if strings.Join(got, ",") != "gpu,nodes,the" {
		t.Fatalf("words: %v", got)
	}
	if store.Overlap(nil, "anything") != 0 || store.Overlap([]string{"gpu"}, "") != 0 {
		t.Fatal("no words overlap nothing")
	}
	if got := store.Overlap([]string{"gpu", "nodes"}, "GPU drain"); got != 0.5 {
		t.Fatalf("overlap: %v", got)
	}
	if store.SearchText("x", nil) != "x" || store.SearchText("x", map[string]string{"b": "2", "a": "1"}) != "x a 1 b 2" {
		t.Fatal("search text is the text and the labels in key order")
	}
}
