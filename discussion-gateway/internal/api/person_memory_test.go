package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const personMemoryPath = postPath + "/memory/person"

// personMemorySetup is an owned gateway whose memory bucket holds facts of the crew and of
// several people.
type personMemorySetup struct {
	controlSetup
	alice, bob string
}

// ownerIDOf is the principal id the gateway gave the caller, read from the owner record the
// caller's first question left.
func ownerIDOf(t *testing.T, c controlSetup, token, conv string) string {
	t.Helper()
	if code := c.ask(t, token, conv); code != http.StatusOK {
		t.Fatalf("ask %s: %d", conv, code)
	}
	entry, err := c.kv.Get(context.Background(), bus.ConversationOwnerKey("ns", "pilot", conv))
	if err != nil {
		t.Fatal(err)
	}
	owner, ok := bus.DecodeConversationOwner(entry.Value())
	if !ok || owner.ID == "" {
		t.Fatalf("no owner id in %s", entry.Value())
	}
	return owner.ID
}

func newPersonMemorySetup(t *testing.T) personMemorySetup {
	t.Helper()
	c := newControlSetup(t)
	s := personMemorySetup{controlSetup: c,
		alice: ownerIDOf(t, c, tokenAlice, "conv-a"), bob: ownerIDOf(t, c, tokenBob, "conv-b")}
	for _, key := range []string{
		"ns.pilot.gpu.rig0",
		"ns.pilot.u." + s.alice + ".prefs.style",
		"ns.pilot.u." + s.alice + ".prefs.tone",
		"ns.pilot.u." + s.bob + ".prefs.style",
		"ns.other.u." + s.alice + ".prefs.style", // another crew's
	} {
		if _, err := c.memory.Put(context.Background(), key, []byte(`{"value":"v"}`)); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func (s personMemorySetup) keys(t *testing.T) string {
	t.Helper()
	lister, err := s.memory.ListKeys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range lister.Keys() {
		keys = append(keys, k)
	}
	return strings.Join(keys, " ")
}

func (s personMemorySetup) erase(t *testing.T, token, query string, header ...string) (int, personMemoryErasure) {
	t.Helper()
	resp := do(t, http.MethodDelete, s.srv.URL+personMemoryPath+query, token, "", header...)
	var report personMemoryErasure
	_ = json.NewDecoder(resp.Body).Decode(&report)
	return resp.StatusCode, report
}

func TestAPersonErasesTheirOwnFactsAndNoOneElses(t *testing.T) {
	s := newPersonMemorySetup(t)
	code, report := s.erase(t, tokenAlice, "")
	if code != http.StatusOK || report.Deleted != 2 || report.Failed {
		t.Fatalf("erase = %d %+v, want 200 and 2 deleted", code, report)
	}
	left := s.keys(t)
	for _, gone := range []string{".u." + s.alice + ".prefs.style", ".u." + s.alice + ".prefs.tone"} {
		if strings.Contains(left, "ns.pilot"+gone) {
			t.Errorf("%s is still there: %s", gone, left)
		}
	}
	for _, kept := range []string{"ns.pilot.gpu.rig0", "ns.pilot.u." + s.bob + ".prefs.style", "ns.other.u." + s.alice} {
		if !strings.Contains(left, kept) {
			t.Errorf("%s was erased with Alice's facts: %s", kept, left)
		}
	}
}

func TestErasingTwiceIsNotAFailure(t *testing.T) {
	s := newPersonMemorySetup(t)
	s.erase(t, tokenAlice, "")
	if code, report := s.erase(t, tokenAlice, ""); code != http.StatusOK || report.Deleted != 0 || report.Failed {
		t.Errorf("second erase = %d %+v", code, report)
	}
}

func TestAPersonCannotEraseAnotherPersonsFactsByNamingThem(t *testing.T) {
	s := newPersonMemorySetup(t)
	before := s.keys(t)
	code, _ := s.erase(t, tokenAlice, "?principal="+s.bob, identity.HeaderAccessReason, "cleaning up")
	if code != http.StatusNotFound {
		t.Errorf("a person naming another person got %d, want 404", code)
	}
	if s.keys(t) != before {
		t.Errorf("the refused request changed memory:\n%s\n%s", before, s.keys(t))
	}
}

func TestAnOperatorErasesAPersonsFactsWithAReasonAndOnlyThen(t *testing.T) {
	s := newPersonMemorySetup(t)
	before := s.keys(t)
	if code, _ := s.erase(t, tokenAdmin, "?principal="+s.alice); code != http.StatusBadRequest {
		t.Errorf("without a reason: %d, want 400", code)
	}
	if s.keys(t) != before {
		t.Error("a request without a reason changed memory")
	}
	if code, _ := s.erase(t, tokenReader, "?principal="+s.alice, identity.HeaderAccessReason, "erasure request"); code != http.StatusNotFound {
		t.Errorf("a reader who may not delete: %d, want 404", code)
	}
	code, report := s.erase(t, tokenAdmin, "?principal="+s.alice, identity.HeaderAccessReason, "erasure request 42")
	if code != http.StatusOK || report.Deleted != 2 {
		t.Fatalf("operator erase = %d %+v", code, report)
	}
	if left := s.keys(t); strings.Contains(left, "ns.pilot.u."+s.alice) || !strings.Contains(left, "ns.pilot.u."+s.bob) {
		t.Errorf("left: %s", left)
	}
}

func TestAnIdThatIsNotAPrincipalIdIsRefusedBeforeAnythingIsDeleted(t *testing.T) {
	s := newPersonMemorySetup(t)
	before := s.keys(t)
	for _, id := range []string{"dotted.id", "a%3E", "a%20b", "*"} {
		if code, _ := s.erase(t, tokenAdmin, "?principal="+id, identity.HeaderAccessReason, "why"); code != http.StatusBadRequest {
			t.Errorf("principal %q: %d, want 400", id, code)
		}
	}
	if s.keys(t) != before {
		t.Error("a refused id changed memory")
	}
}

func TestAPersonsPrefixNeverReachesAPersonWhoseIdStartsTheSame(t *testing.T) {
	s := newPersonMemorySetup(t)
	for _, key := range []string{"ns.pilot.u.ab.p.k", "ns.pilot.u.abc.p.k"} {
		if _, err := s.memory.Put(context.Background(), key, []byte(`{"value":"v"}`)); err != nil {
			t.Fatal(err)
		}
	}
	if code, report := s.erase(t, tokenAdmin, "?principal=ab", identity.HeaderAccessReason, "why"); code != http.StatusOK || report.Deleted != 1 {
		t.Fatalf("erase = %d %+v", code, report)
	}
	if left := s.keys(t); !strings.Contains(left, "ns.pilot.u.abc.p.k") || strings.Contains(left, "ns.pilot.u.ab.p.k") {
		t.Errorf("left: %s", left)
	}
}

func TestACallerWithNoIdentityCannotErase(t *testing.T) {
	s := newPersonMemorySetup(t)
	before := s.keys(t)
	if code, _ := s.erase(t, "", ""); code != http.StatusUnauthorized {
		t.Errorf("no token: %d, want 401", code)
	}
	if s.keys(t) != before {
		t.Error("an unidentified request changed memory")
	}
}

func TestAGatewayThatVerifiesNoOneKeepsNoPersonFactsToErase(t *testing.T) {
	nc, _ := jetStreamServer(t)
	mux := http.NewServeMux()
	NewHandler(nc, "ns").RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	if code := do(t, http.MethodDelete, srv.URL+personMemoryPath, "", "").StatusCode; code != http.StatusNotFound {
		t.Errorf("unverified gateway: %d, want 404", code)
	}
}
