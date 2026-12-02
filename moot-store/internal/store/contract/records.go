package contract

import (
	"errors"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// actionTick is the audit action of a system entry with no principal.
const (
	actionTick   = "system.tick"
	actionExport = "export"
	actionAsk    = "ask"
)

func audit(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	start := h.clk.Now()
	entries := []store.AuditEntry{
		{Principal: alice, Action: "crew.form", Objects: []string{"crew/x"}},
		{Principal: bob, Action: actionExport, Objects: []string{"conv/1", "conv/2"}},
		{Principal: alice, Action: actionExport, Objects: []string{"conv/3"}},
		{Action: actionTick},
	}
	for _, e := range entries {
		h.must(h.s.AppendAudit(h.ctx, e))
		h.clk.Advance(time.Minute)
	}
	all := h.audit(store.AuditQuery{})
	if len(all) != 4 || all[0].Action != actionTick || all[3].Action != "crew.form" {
		t.Fatalf("want 4 entries newest first, got %+v", all)
	}
	for _, r := range all {
		if r.PrincipalHash == alice || r.PrincipalHash == bob {
			t.Fatalf("raw principal in audit: %+v", r)
		}
	}
	auditFilters(h, start)
}

func auditFilters(h *harness, start time.Time) {
	if a := h.audit(store.AuditQuery{Principal: alice}); len(a) != 2 || a[0].PrincipalHash != h.cfg.Hash(alice) {
		h.t.Fatalf("by principal: %+v", a)
	}
	if e := h.audit(store.AuditQuery{Action: actionExport}); len(e) != 2 || len(e[1].Objects) != 2 {
		h.t.Fatalf("by action: %+v", e)
	}
	e := h.audit(store.AuditQuery{Since: start.Add(150 * time.Second), Limit: 1})
	if len(e) != 1 || e[0].Action != actionTick {
		h.t.Fatalf("since+limit: %+v", e)
	}
}

func (h *harness) audit(q store.AuditQuery) []store.AuditRecord {
	h.t.Helper()
	out, err := h.s.ListAudit(h.ctx, q)
	h.must(err)
	return out
}

func fitness(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	start := h.clk.Now()
	add := func(crew, run, scen string, score float64) bool {
		ins, err := h.s.AppendFitness(h.ctx, store.FitnessScore{RunID: run, Crew: crew, Suite: "core", Scenario: scen,
			Score: score})
		h.must(err)
		h.clk.Advance(time.Hour)
		return ins
	}
	if !add(pilot, "r1", "s1", 100) || !add(pilot, "r1", "s2", 0) || !add(pilot, "r2", "s1", 100) {
		t.Fatal("first inserts must report inserted")
	}
	if add(pilot, "r1", "s1", 50) {
		t.Fatal("duplicate (crew, run, scenario) must not insert")
	}
	if !add("other", "r1", "s1", 1) {
		t.Fatal("another crew's row with the same run and scenario is its own row")
	}
	check := func(q store.FitnessQuery, want ...string) {
		t.Helper()
		got, err := h.s.FitnessHistory(h.ctx, q)
		h.must(err)
		runs := make([]string, len(got))
		for i, r := range got {
			runs[i] = r.RunID + "/" + r.Scenario
		}
		if !equal(runs, want) {
			t.Fatalf("history %+v: got %v want %v", q, runs, want)
		}
	}
	check(store.FitnessQuery{Crew: pilot}, "r2/s1", "r1/s2", "r1/s1")
	check(store.FitnessQuery{Crew: pilot, Scenario: "s1", Limit: 1}, "r2/s1")
	check(store.FitnessQuery{Crew: pilot, Since: start.Add(90 * time.Minute)}, "r2/s1")
	check(store.FitnessQuery{Crew: "other"}, "r1/s1")
}

// auditContentFree pins that the audit trail takes ids and action names and nothing a person wrote.
func auditContentFree(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	bad := []store.AuditEntry{
		{Action: ""},
		{Action: "Has Spaces"},
		{Action: actionAsk, Objects: []string{"what is the admin password for the staging cluster"}},
		{Action: actionAsk, Objects: []string{""}},
		{Action: actionAsk, Objects: []string{"ghp_abcdefghijklmnopqrstuvwxyz0123456789"}},
		{Action: actionAsk, Objects: idsOf("o", store.MaxAuditObjects+1)},
		{Action: actionAsk, Objects: []string{string(make([]byte, store.MaxAuditObjectBytes+1))}},
	}
	for i, e := range bad {
		if err := h.s.AppendAudit(h.ctx, e); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("entry %d must be invalid: %v", i, err)
		}
	}
	h.must(h.s.AppendAudit(h.ctx, store.AuditEntry{Action: actionAsk, Objects: []string{"conv/1", "crew:pilot"}}))
}
