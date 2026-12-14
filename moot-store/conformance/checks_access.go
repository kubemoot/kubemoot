package conformance

import (
	"net/http"
	"strings"
	"testing"
)

const (
	pathUnembedded  = "/v1/memory/unembedded"
	pathFitnessPut  = "/v1/fitness/append"
	pathFitnessGet  = "/v1/fitness/history"
	pathAuditAppend = "/v1/audit/append"
	kRunID          = "runId"
)

func checkProbes(t testing.TB, r *rig) {
	for _, path := range []string{"/healthz", "/readyz"} {
		if got, _ := r.send("", http.MethodGet, path, nil); got != http.StatusOK {
			t.Errorf("GET %s with no token: status %d, want 200", path, got)
		}
	}
	if got, _ := r.send("", http.MethodGet, pathCaps, nil); got != http.StatusUnauthorized {
		t.Errorf("capabilities with no token: status %d, want 401", got)
	}
	if got, _ := r.send("a-token-nobody-issued", http.MethodGet, pathCaps, nil); got != http.StatusUnauthorized {
		t.Errorf("capabilities with a forged token: status %d, want 401", got)
	}
	r.want(http.StatusUnauthorized, "", pathRecall, recallBody(mootScope(), "x", 1))
	for _, token := range []string{r.cfg.CrewA.Token, r.cfg.Gateway, r.cfg.Operator} {
		got, caps := r.send(token, http.MethodGet, pathCaps, nil)
		_, dim := caps["vectorDim"].(float64)
		_, semantic := caps["semanticRecall"].(bool)
		_, people := caps["people"].(bool)
		if got != http.StatusOK || !dim || !semantic || !people {
			t.Errorf("capabilities: status %d body %v, want 200 with semanticRecall, vectorDim and people", got, caps)
		}
	}
}

// denial is a request a component must be refused.
type denial struct {
	who, path string
	body      any
}

func (r *rig) denials() []denial {
	a, gw, op := r.cfg.CrewA, r.cfg.Gateway, r.cfg.Operator
	claim := obj{kID: r.name("c"), kOwner: r.name("o"), kTitle: "t"}
	return []denial{
		{a.Token, pathClaim, claim},
		{a.Token, pathErasePrin, obj{kPrin: r.name("p")}},
		{a.Token, pathAuditList, obj{}},
		{a.Token, pathFitnessPut, obj{kCrew: a.Crew, kRunID: "r", kScen: "s"}},
		{a.Token, pathUnembedded, obj{"limit": 5}},
		{a.Token, pathDelete, obj{kScope: crewScope(a.Crew), kID: "x"}},
		{a.Token, pathForgotten, obj{kScope: crewScope(a.Crew), "ids": []string{"x"}}},
		{gw, pathRecall, recallBody(mootScope(), "x", 1)},
		{gw, pathWrite, writeBody(crewScope(a.Crew), "x", "x", "", "")},
		{gw, pathFitnessGet, obj{kCrew: a.Crew}},
		{gw, pathDelete, obj{kScope: crewScope(a.Crew), kID: "x"}},
		{gw, pathPromote, obj{kCrew: a.Crew}},
		{op, pathClaim, claim},
		{op, pathRecall, recallBody(mootScope(), "x", 1)},
	}
}

func checkAuthorization(t testing.TB, r *rig) {
	for _, d := range r.denials() {
		if got, _ := r.post(d.who, d.path, d.body); got != http.StatusForbidden {
			t.Errorf("POST %s by another component: status %d, want 403", d.path, got)
		}
	}
	r.want(http.StatusOK, r.cfg.Gateway, pathClaim, obj{kID: r.name("c"), kOwner: r.name("o"), kTitle: "t"})
	audit := obj{kAction: "conformance.run", kObjects: []string{r.name("o")}}
	r.want(http.StatusOK, r.cfg.Operator, pathAuditAppend, audit)
	r.want(http.StatusOK, r.cfg.Operator, pathAuditList, obj{})
	r.want(http.StatusOK, r.cfg.CrewA.Token, pathRecall, recallBody(mootScope(), "x", 1))
}

func checkCrewConfinement(t testing.TB, r *rig) {
	a, b, op := r.cfg.CrewA, r.cfg.CrewB, r.cfg.Operator
	fa, fb := r.name("a1"), r.name("b1")
	r.put(a.Token, crewScope(a.Crew), fa, "alpha keeps a note about the cluster", "c1")
	r.put(b.Token, crewScope(b.Crew), fb, "bravo keeps a note about the cluster", "c2")
	r.wantIDs(a.Token, crewScope(a.Crew), "a crew reads its own memory", fa)
	// Another crew's scope: recall, write and promotion are refused, and so is a write to the Moot's.
	r.want(http.StatusForbidden, a.Token, pathRecall, recallBody(crewScope(b.Crew), "cluster", 5))
	r.want(http.StatusForbidden, a.Token, pathWrite, writeBody(crewScope(b.Crew), r.name("x"), "planted", "c1", ""))
	r.want(http.StatusForbidden, a.Token, pathPromote, obj{kCrew: b.Crew})
	r.want(http.StatusForbidden, a.Token, pathPromote, obj{kCrew: a.Crew})
	r.want(http.StatusForbidden, a.Token, pathWrite, writeBody(mootScope(), r.name("m"), "straight to the moot", "c1", ""))
	// The operator's write to the Moot is an administrator's edit; promotion is how a crew's facts reach it.
	r.want(http.StatusOK, op, pathPromote, obj{kCrew: a.Crew})
	t.Cleanup(func() { r.post(op, pathDelete, obj{kScope: mootScope(), kID: fa}) })
	r.wantIDs(b.Token, mootScope(), "the Moot's memory is shared by every crew", fa)
	r.wantIDs(b.Token, crewScope(b.Crew), "another crew's memory is untouched", fb)
}

func checkRequestRules(t testing.TB, r *rig) {
	tok := r.cfg.CrewA.Token
	for name, raw := range map[string]string{
		"unknown member": `{"scope":{"scope":"moot"},"surprise":1}`,
		"malformed json": `{not json`,
		"trailing data":  `{"scope":{"scope":"moot"}} {}`,
	} {
		if got, _ := r.send(tok, http.MethodPost, pathRecall, strings.NewReader(raw)); got != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, got)
		}
	}
	huge := `{"scope":{"scope":"moot"},"query":{"text":"` + strings.Repeat("a", 1<<20) + `"}}`
	got, _ := r.send(tok, http.MethodPost, pathRecall, strings.NewReader(huge))
	if got != http.StatusRequestEntityTooLarge {
		t.Errorf("a body over 1 MiB: status %d, want 413", got)
	}
	// An error is one fixed message, and nothing the request carried comes back in it.
	const sentinel = "sentinel-text-the-store-must-not-echo"
	body := writeBody(crewScope(r.cfg.CrewB.Crew), r.name("x"), sentinel, "c1", "")
	got, out := r.post(tok, pathWrite, body)
	if got != http.StatusForbidden || len(out) != 1 || out["error"] == nil {
		t.Errorf("a refused write: status %d body %v, want 403 and only an error member", got, out)
	}
	if msg, _ := out["error"].(string); strings.Contains(msg, sentinel) || strings.Contains(msg, r.cfg.CrewB.Crew) {
		t.Errorf("the error message echoes the request: %q", msg)
	}
}
