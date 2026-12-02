package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const personMemoryPath = postPath + "/memory/person"

// personMemorySetup is an owned gateway whose Moot store holds facts of the Moot, a crew and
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
	entry, err := c.kv.Get(context.Background(), bus.ConversationOwnerKey("ns", conv))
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
	c.store.put("moot", "", "rules", "style", "v")
	c.store.put("crew", pilotCrew, "gpu", "rig0", "v")
	c.store.put("person", s.alice, "prefs", "style", "v")
	c.store.put("person", s.alice, "prefs", "tone", "v")
	c.store.put("person", s.bob, "prefs", "style", "v")
	return s
}

// left is what the store holds, as "<scope> <count>" per scope.
func (s personMemorySetup) left() string {
	return strings.Join([]string{
		"moot " + itoa(uint64(s.store.count("moot", ""))),
		"crew " + itoa(uint64(s.store.count("crew", pilotCrew))),
		"alice " + itoa(uint64(s.store.count("person", s.alice))),
		"bob " + itoa(uint64(s.store.count("person", s.bob))),
	}, ", ")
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
	if got := s.left(); got != "moot 1, crew 1, alice 0, bob 1" {
		t.Errorf("left %s: only alice's scope may go", got)
	}
	if want := "erase person/" + s.alice; !slices.Contains(s.store.called(), want) {
		t.Errorf("the store was asked %v, want %s", s.store.called(), want)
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
	before := s.left()
	code, _ := s.erase(t, tokenAlice, "?principal="+s.bob, identity.HeaderAccessReason, "cleaning up")
	if code != http.StatusNotFound {
		t.Errorf("a person naming another person got %d, want 404", code)
	}
	if s.left() != before {
		t.Errorf("the refused request changed memory: %s", s.left())
	}
}

func TestAnOperatorErasesAPersonsFactsWithAReasonAndOnlyThen(t *testing.T) {
	s := newPersonMemorySetup(t)
	before := s.left()
	if code, _ := s.erase(t, tokenAdmin, "?principal="+s.alice); code != http.StatusBadRequest {
		t.Errorf("without a reason: %d, want 400", code)
	}
	if code, _ := s.erase(t, tokenReader, "?principal="+s.alice, identity.HeaderAccessReason, "erasure request"); code != http.StatusNotFound {
		t.Errorf("a reader who may not delete: %d, want 404", code)
	}
	if s.left() != before {
		t.Error("a refused request changed memory")
	}
	code, report := s.erase(t, tokenAdmin, "?principal="+s.alice, identity.HeaderAccessReason, "erasure request 42")
	if code != http.StatusOK || report.Deleted != 2 {
		t.Fatalf("operator erase = %d %+v", code, report)
	}
	if got := s.left(); got != "moot 1, crew 1, alice 0, bob 1" {
		t.Errorf("left %s", got)
	}
}

func TestAnIdThatIsNotAPrincipalIdIsRefusedBeforeAnythingIsErased(t *testing.T) {
	s := newPersonMemorySetup(t)
	before := len(s.store.called())
	for _, id := range []string{"dotted.id", "a%3E", "a%20b", "*"} {
		if code, _ := s.erase(t, tokenAdmin, "?principal="+id, identity.HeaderAccessReason, "why"); code != http.StatusBadRequest {
			t.Errorf("principal %q: %d, want 400", id, code)
		}
	}
	if len(s.store.called()) != before {
		t.Error("a refused id reached the store")
	}
}

func TestACallerWithNoIdentityCannotErase(t *testing.T) {
	s := newPersonMemorySetup(t)
	before := s.left()
	if code, _ := s.erase(t, "", ""); code != http.StatusUnauthorized {
		t.Errorf("no token: %d, want 401", code)
	}
	if s.left() != before {
		t.Error("an unidentified request changed memory")
	}
}

func TestErasingWithTheStoreDownIsAFailureToRepeat(t *testing.T) {
	s := newPersonMemorySetup(t)
	s.store.breakIt()
	if code, report := s.erase(t, tokenAlice, ""); code != http.StatusInternalServerError || !report.Failed {
		t.Errorf("erase with the store down = %d %+v", code, report)
	}
}

func TestErasingOnAnInstallWithNoStoreSays503(t *testing.T) {
	nc, _ := jetStreamServer(t)
	srv := enforcingServer(t, nc, false)
	if code := do(t, http.MethodDelete, srv.URL+personMemoryPath, tokenAlice, "").StatusCode; code != http.StatusServiceUnavailable {
		t.Errorf("no store: %d, want 503", code)
	}
}

const personExportPath = "/api/v1/memory/person/export"

func TestAPersonExportsTheirOwnFactsAndNoOneElses(t *testing.T) {
	s := newPersonMemorySetup(t)
	code, got := readMemory(t, s.srv.URL+personExportPath, tokenAlice)
	if code != http.StatusOK || len(got.Facts) != 2 || got.Facts[0].Scope != scopePerson || got.Facts[0].Crew != "" {
		t.Fatalf("export = %d %+v", code, got)
	}
	// A name in the request is ignored: the person is the verified caller.
	if _, got := readMemory(t, s.srv.URL+personExportPath+"?principal="+s.alice, tokenBob); len(got.Facts) != 1 {
		t.Errorf("bob naming alice got %d facts, want his own 1", len(got.Facts))
	}
	onlyTheCallersPersons(t, s.store, s.alice, s.bob)
}

func TestOnlyAPersonCanExportAPersonScope(t *testing.T) {
	s := newPersonMemorySetup(t)
	if code, _ := readMemory(t, s.srv.URL+personExportPath, ""); code != http.StatusUnauthorized {
		t.Errorf("no token: %d, want 401", code)
	}
	nc, _ := jetStreamServer(t)
	open := gatewayServer(t, nc, withStore(s.store))
	if code, _ := readMemory(t, open.URL+personExportPath, ""); code != http.StatusForbidden {
		t.Errorf("a gateway that verifies no one: %d, want 403", code)
	}
	s.store.breakIt()
	if code, _ := readMemory(t, s.srv.URL+personExportPath, tokenAlice); code != http.StatusServiceUnavailable {
		t.Errorf("store down: %d, want 503", code)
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
