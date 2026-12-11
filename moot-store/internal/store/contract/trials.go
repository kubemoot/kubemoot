package contract

import (
	"errors"
	"testing"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

func trialRef(crew, fitness string) store.ScopeRef {
	return store.ScopeRef{Scope: store.ScopeTrial, Ref: store.TrialRef(crew, fitness)}
}

// trialScopeIsItsOwn pins that a trial scope is a scope of its own: a trial and a crew, a trial and
// another trial, and the same fitness name under two crews share nothing, and a trial starts cold.
func trialScopeIsItsOwn(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.write(crewRef(pilot), fact("live", "the pilot crew knows the registry is slow", "c1", alice))
	if got := h.recall(trialRef(pilot, "fit-1"), "registry slow", 10); len(got) != 0 {
		t.Fatalf("a trial starts with empty memory: %v", ids(got))
	}
	h.write(trialRef(pilot, "fit-1"), fact("t1", "a trial note about the registry", "tc1", ""))
	h.write(trialRef(pilot, "fit-2"), fact("t2", "another trial note about the registry", "tc2", ""))
	h.write(trialRef("other", "fit-1"), fact("t3", "a third trial note about the registry", "tc3", ""))
	h.wantIDs(h.recall(trialRef(pilot, "fit-1"), textRegistryNote, 10), "t1")
	h.wantIDs(h.recall(trialRef(pilot, "fit-2"), textRegistryNote, 10), "t2")
	h.wantIDs(h.recall(trialRef("other", "fit-1"), textRegistryNote, 10), "t3")
	h.wantIDs(h.recall(crewRef(pilot), textRegistryNote, 10), "live")
	hits := h.recall(trialRef(pilot, "fit-1"), textRegistryNote, 10)
	if hits[0].Fact.Scope != store.ScopeTrial {
		t.Fatalf("a trial fact comes back as the %s scope", hits[0].Fact.Scope)
	}
	// The same id in the crew and in a trial are two facts.
	h.write(trialRef(pilot, "fit-1"), fact("live", "the trial's own fact with the crew fact's id", "tc1", ""))
	h.wantIDs(h.recall(crewRef(pilot), "pilot crew registry slow", 10), "live")
	got := h.recall(crewRef(pilot), "pilot crew registry slow", 10)
	if got[0].Fact.Text != "the pilot crew knows the registry is slow" {
		t.Fatalf("the crew's fact is unchanged: %+v", got[0].Fact)
	}
}

// trialScopeRefs pins what a trial reference is: the owning crew and a CrewFitness name.
func trialScopeRefs(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	for _, ref := range []string{"", "fit-1", "Pilot.fit-1", "pilot.", ".fit-1", "pilot.Fit_1", "pilot.fit 1"} {
		bad := store.ScopeRef{Scope: store.ScopeTrial, Ref: ref}
		if _, err := h.s.Export(h.ctx, bad); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("trial reference %q must be invalid: %v", ref, err)
		}
		_, err := h.s.Write(h.ctx, bad, fact("x", "a note about the cluster", "c1", ""))
		if !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("a write to trial reference %q must be invalid: %v", ref, err)
		}
	}
	ownerless := store.ScopeRef{Scope: store.ScopeTrial, Ref: "fit-1"}
	if _, err := h.s.EraseScope(h.ctx, ownerless); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("a trial with no owner cannot be erased: %v", err)
	}
}

// eraseScopeTrial pins that erasing a trial scope removes its facts and nothing else, forgets them,
// reaches no link outside the scope, and is audited by the trial.
func eraseScopeTrial(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.write(crewRef(pilot), fact("live", "the crew keeps a note about backups", "c1", alice))
	h.write(trialRef(pilot, "fit-1"), fact("t1", "the trial keeps a note about backups", "c1", alice))
	h.write(trialRef(pilot, "fit-1"), fact("t2", "the trial keeps a note about restores", "c2", ""))
	h.write(trialRef(pilot, "fit-2"), fact("t3", "the next trial keeps a note about backups", "c3", ""))
	rep, err := h.s.EraseScope(h.ctx, trialRef(pilot, "fit-1"))
	h.must(err)
	if rep.Facts != 2 {
		t.Fatalf(reportFormat, rep)
	}
	h.wantIDs(h.recall(trialRef(pilot, "fit-1"), "backups restores", 10))
	h.wantIDs(h.recall(trialRef(pilot, "fit-2"), "backups", 10), "t3")
	h.wantIDs(h.recall(crewRef(pilot), "backups", 10), "live")
	h.wantRefused(trialRef(pilot, "fit-1"), fact("t1", "the trial keeps a note about backups", "c1", alice))
	h.wantForgotten(trialRef(pilot, "fit-1"), []string{"t1", "t2", "t3"}, "t1", "t2")
	h.wantForgotten(crewRef(pilot), []string{"t1", "live"})
	if rep, err := h.s.EraseScope(h.ctx, trialRef(pilot, "never-ran")); err != nil || rep.Facts != 0 {
		t.Fatalf("a trial with no facts erases to nothing: %+v %v", rep, err)
	}
	// The erased facts left no index behind: erasing the conversation finds only the crew's fact.
	if rep, err := h.s.EraseConversation(h.ctx, "c1"); err != nil || rep.Facts != 1 {
		t.Fatalf("only the crew's fact still links to c1: %+v %v", rep, err)
	}
	a := h.audit(store.AuditQuery{Action: auditEraseScope})
	if len(a) != 2 || !equal(a[1].Objects, []string{"scope.trial." + store.TrialRef(pilot, "fit-1")}) {
		t.Fatalf("scope erasure audit: %+v", a)
	}
}

// trialScopeExportAndReindex pins that a trial scope exports exactly its own facts and that a trial fact
// without a vector is reindexed like any other.
func trialScopeExportAndReindex(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.write(crewRef(pilot), bare("c1", "crew fact one"))
	h.write(trialRef(pilot, "fit-1"), bare("t1", "trial fact one"))
	h.write(trialRef(pilot, "fit-1"), bare("t2", "trial fact two"))
	h.write(trialRef(pilot, "fit-2"), bare("t3", "trial fact three"))
	got, err := h.s.Export(h.ctx, trialRef(pilot, "fit-1"))
	h.must(err)
	if gotIDs := exportedIDs(t, trialRef(pilot, "fit-1"), got); !equal(gotIDs, []string{"t1", "t2"}) {
		t.Fatalf("export of a trial: %v", gotIDs)
	}
	pending, err := h.s.Unembedded(h.ctx, 10)
	h.must(err)
	if len(pending) != 4 {
		t.Fatalf("want 4 pending, got %+v", pending)
	}
	for _, p := range pending {
		h.must(h.s.SetVector(h.ctx, p.Handle, Embed(p.Text)))
	}
	if rest, err := h.s.Unembedded(h.ctx, 10); err != nil || len(rest) != 0 {
		t.Fatalf("every fact, trial facts included, was embedded: %+v %v", rest, err)
	}
	if got, err := h.s.Export(h.ctx, trialRef(pilot, "empty")); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("a trial with no facts exports an empty list: %v %v", got, err)
	}
}
