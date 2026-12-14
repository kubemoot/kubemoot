package conformance

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

const kEntries = "entries"

// seedExport writes three facts, with a vector each when the store ranks by meaning, and one fact of
// another crew, and returns the ids of the three.
func (r *rig) seedExport() []string {
	a, scope := r.cfg.CrewA, crewScope(r.cfg.CrewA.Crew)
	dim, _ := r.capabilities()["vectorDim"].(float64)
	ids := []string{r.name("e1"), r.name("e2"), r.name("e3")}
	for i, id := range ids {
		body := writeBody(scope, id, "export note "+r.id+" number "+string(rune('a'+i)), r.name("c1"), "")
		if dim > 0 {
			vec := make([]float32, int(dim))
			vec[i%int(dim)] = 1
			body[kFact].(obj)[kVector] = vec
		}
		r.want(http.StatusOK, a.Token, pathWrite, body)
	}
	r.put(r.cfg.CrewB.Token, crewScope(r.cfg.CrewB.Crew), r.name("other"), "export note of another crew", r.name("c2"))
	return ids
}

func checkExport(t testing.TB, r *rig) {
	a, op := r.cfg.CrewA, r.cfg.Operator
	scope := crewScope(a.Crew)
	ids := r.seedExport()
	r.want(http.StatusForbidden, a.Token, pathExport, obj{kScope: scope})
	facts := list(r.want(http.StatusOK, op, pathExport, obj{kScope: scope}), kFacts)
	if len(facts) != len(ids) {
		t.Fatalf("a crew's export holds %d facts, want its %d", len(facts), len(ids))
	}
	var last time.Time
	for _, f := range facts {
		last = checkExported(t, factOf(f), last)
	}
}

// checkExported holds one exported fact to the export's shape and returns its creation time, which must
// not be before the previous one's.
func checkExported(t testing.TB, m obj, previous time.Time) time.Time {
	for _, banned := range []string{"sources", kSource, kVector} {
		if _, leaks := m[banned]; leaks {
			t.Errorf("an exported fact carries %q: %v", banned, m)
		}
	}
	for _, want := range []string{kID, kText, kScope, kCreated, "updatedAt", "usedAt"} {
		if m[want] == nil {
			t.Errorf("an exported fact lacks %q: %v", want, m)
		}
	}
	raw, _ := m[kCreated].(string)
	at, _ := time.Parse(time.RFC3339Nano, raw)
	if at.Before(previous) {
		t.Errorf("the export is not oldest first: %v before %v", at, previous)
	}
	return at
}

func checkConversations(t testing.TB, r *rig) {
	gw, alice := r.cfg.Gateway, r.name("alice")
	id := r.name("conv")
	won := r.want(http.StatusOK, gw, pathClaim, obj{kID: id, kOwner: alice, kTitle: "first"})
	again := r.want(http.StatusOK, gw, pathClaim, obj{kID: id, kOwner: alice, kTitle: "first"})
	rival := r.want(http.StatusOK, gw, pathClaim, obj{kID: id, kOwner: r.name("mallory"), kTitle: "mine"})
	if won["won"] != true || won["owned"] != true || again["won"] != false || again["owned"] != true ||
		rival["won"] != false || rival["owned"] != false {
		t.Errorf("exactly one claimant wins: first %v, owner again %v, rival %v", won, again, rival)
	}
	turn := obj{kID: id, kOwner: alice, "role": "user", kText: "hello", kCrew: r.cfg.CrewA.Crew}
	r.want(http.StatusOK, gw, "/v1/conversations/turns", turn)
	turn[kOwner] = r.name("mallory")
	r.want(http.StatusNotFound, gw, "/v1/conversations/turns", turn)
	r.want(http.StatusNotFound, gw, "/v1/conversations/get", obj{kID: id, kOwner: r.name("mallory")})
	got := r.want(http.StatusOK, gw, "/v1/conversations/get", obj{kID: id, kOwner: alice})
	if len(list(got, "turns")) != 1 {
		t.Errorf("a conversation holds the turn appended to it: %v", got)
	}
	if got := list(r.want(http.StatusOK, gw, "/v1/conversations/list", obj{kOwner: alice}), kConversation); len(got) != 1 {
		t.Errorf("a person lists their one conversation, got %d", len(got))
	}
	stranger := r.want(http.StatusOK, gw, "/v1/conversations/list", obj{kOwner: r.name("mallory")})
	if got := list(stranger, kConversation); len(got) != 0 {
		t.Errorf("another person lists %d conversations of someone else's", len(got))
	}
}

func checkAudit(t testing.TB, r *rig) {
	op, alice := r.cfg.Operator, r.name("alice")
	const action = "conformance.audit"
	r.want(http.StatusBadRequest, op, pathAuditAppend, obj{kAction: "Not A Name"})
	r.want(http.StatusBadRequest, op, pathAuditAppend, obj{kAction: action, kObjects: []string{"an id with spaces"}})
	secret := "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	r.want(http.StatusBadRequest, op, pathAuditAppend, obj{kAction: action, kObjects: []string{secret}})
	r.want(http.StatusForbidden, r.cfg.CrewA.Token, pathAuditAppend, obj{kAction: action})
	about := obj{kPrin: alice, kAction: action, kObjects: []string{r.name("o1")}}
	r.want(http.StatusOK, r.cfg.Gateway, pathAuditAppend, about)
	out := r.want(http.StatusOK, op, pathAuditList, obj{kAction: action, kPrin: alice})
	entries := list(out, kEntries)
	if len(entries) != 1 {
		t.Fatalf("audit list by action and principal: %d entries, want 1", len(entries))
	}
	if strings.Contains(r.dump(out), alice) {
		t.Errorf("the audit trail holds the raw principal: %v", out)
	}
	if hash, _ := factOf(entries[0])["principalHash"].(string); hash == "" {
		t.Errorf("an entry about a person carries no hash of them: %v", entries[0])
	}
	r.want(http.StatusForbidden, r.cfg.Gateway, pathAuditList, obj{})
}

func checkFitness(t testing.TB, r *rig) {
	op, a := r.cfg.Operator, r.cfg.CrewA
	score := obj{kRunID: r.name("run"), kCrew: a.Crew, "suite": "s", kScen: r.name("sc"), "score": 87.5,
		"at": time.Now().UTC().Format(time.RFC3339Nano)}
	if got := r.want(http.StatusOK, op, pathFitnessPut, score)["inserted"]; got != true {
		t.Errorf("the first score of a run and scenario: inserted=%v, want true", got)
	}
	if got := r.want(http.StatusOK, op, pathFitnessPut, score)["inserted"]; got != false {
		t.Errorf("the same score again: inserted=%v, want false", got)
	}
	out := r.want(http.StatusOK, op, pathFitnessGet, obj{kCrew: a.Crew, kScen: score["scenario"]})
	if scores := list(out, "scores"); len(scores) != 1 {
		t.Errorf("history of one scenario holds %d scores, want 1", len(scores))
	}
	r.want(http.StatusForbidden, a.Token, pathFitnessGet, obj{kCrew: a.Crew})
}

func checkTrialScope(t testing.TB, r *rig) {
	a, b, op := r.cfg.CrewA, r.cfg.CrewB, r.cfg.Operator
	trial := obj{kScope: scopeTrial, kRef: r.name("trial")}
	other := obj{kScope: scopeTrial, kRef: r.name("trial"), kCrew: b.Crew}
	r.put(a.Token, crewScope(a.Crew), r.name("live"), "the crew's own live fact", r.name("c1"))
	r.put(a.Token, trial, r.name("t1"), "a fact only the trial knows", r.name("c2"))
	r.wantIDs(a.Token, trial, "a runtime reads its crew's trial scope", r.name("t1"))
	r.wantIDs(a.Token, crewScope(a.Crew), "a trial's fact is not the crew's", r.name("live"))
	r.wantIDs(b.Token, trial, "another crew's trial of the same name is its own scope")
	r.want(http.StatusForbidden, a.Token, pathRecall, recallBody(other, "x", 1))
	planted := writeBody(other, r.name("t2"), "planted in another crew's trial", "c1", "")
	r.want(http.StatusForbidden, a.Token, pathWrite, planted)
	r.wantOneOf(http.StatusBadRequest, http.StatusForbidden, op, pathExport, obj{kScope: trial})
	owned := obj{kScope: scopeTrial, kRef: r.name("trial"), kCrew: a.Crew}
	if got := list(r.want(http.StatusOK, op, pathExport, obj{kScope: owned}), kFacts); len(got) != 1 {
		t.Errorf("the operator exports the trial it names the owner of: %d facts, want 1", len(got))
	}
	if _, facts, _ := eraseReport(r.want(http.StatusOK, op, pathEraseScope, obj{kScope: owned})); facts != 1 {
		t.Errorf("erasing a trial removed %v facts, want 1", facts)
	}
	r.wantIDs(a.Token, crewScope(a.Crew), "erasing a trial leaves the crew's memory", r.name("live"))
}
