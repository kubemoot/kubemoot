package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const (
	memoryPath       = "/api/v1/discussions/pilot/memory"
	mootAndCrewFacts = "moot:rules.style,crew:nodes.master"
	allThreeScopes   = mootAndCrewFacts + ",person:prefs.tone"
)

func readMemory(t *testing.T, url, token string) (int, crewMemoryList) {
	t.Helper()
	resp := do(t, http.MethodGet, url, token, "")
	var got crewMemoryList
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
	}
	return resp.StatusCode, got
}

func factKeys(l crewMemoryList) string {
	out := make([]string, 0, len(l.Facts))
	for _, f := range l.Facts {
		out = append(out, f.Scope+":"+f.Topic+"."+f.Key)
	}
	return strings.Join(out, ",")
}

// seededStore holds a Moot fact, the crew's fact, another crew's, and facts of two people.
func seededStore(alice, bob string) *fakeStore {
	s := newFakeStore()
	s.put("moot", "", "rules", "style", "plain words")
	s.put("crew", pilotCrew, "nodes", "master", "cp-1")
	s.put("crew", testOtherID, "nodes", "secret", "theirs")
	s.put("person", alice, "prefs", "tone", "terse")
	s.put("person", bob, "prefs", "tone", "chatty")
	return s
}

// A gateway that verifies no one keeps no facts about people: it shows the Moot's facts and the
// crew's, and not those of another crew or of any person.
func TestMemoryRouteShowsTheMootsAndTheCrewsFactsOnlyWhenNoOneIsVerified(t *testing.T) {
	nc, _ := jetStreamServer(t)
	store := seededStore("alice", "bob")
	srv := gatewayServer(t, nc, withStore(store))

	code, got := readMemory(t, srv.URL+memoryPath, "")
	if code != http.StatusOK || factKeys(got) != mootAndCrewFacts {
		t.Fatalf("status %d facts %q", code, factKeys(got))
	}
	checkMootAndCrewFact(t, got.Facts[0], got.Facts[1])
	if want := []string{"export crew/pilot", "export moot/"}; !slices.Equal(store.called(), want) {
		t.Errorf("the store was asked %v, want %v", store.called(), want)
	}
}

func TestMemoryRouteGivesAVerifiedPersonTheMootsCrewsAndTheirOwnFactsOnly(t *testing.T) {
	nc, _ := jetStreamServer(t)
	alice := (identity.Hasher{}).ID(identity.IssuerKubernetes, userAlice)
	bob := (identity.Hasher{}).ID(identity.IssuerKubernetes, userBob)
	store := seededStore(alice, bob)
	srv := enforcingServer(t, nc, false, withStore(store))

	code, got := readMemory(t, srv.URL+memoryPath, tokenAlice)
	if code != http.StatusOK || factKeys(got) != allThreeScopes || got.Facts[2].Value != "terse" || got.Facts[2].Crew != "" {
		t.Fatalf("alice: status %d facts %+v", code, got.Facts)
	}
	code, got = readMemory(t, srv.URL+memoryPath, tokenBob)
	if code != http.StatusOK || factKeys(got) != allThreeScopes || got.Facts[2].Value != "chatty" {
		t.Fatalf("bob sees his own, never alice's: status %d facts %+v", code, got.Facts)
	}
	onlyTheCallersPersons(t, store, alice, bob)
}

// onlyTheCallersPersons fails when the store was asked for any person scope but the two callers'.
func onlyTheCallersPersons(t *testing.T, store *fakeStore, ids ...string) {
	t.Helper()
	for _, c := range store.called() {
		if rest, ok := strings.CutPrefix(c, "export person/"); ok && !slices.Contains(ids, rest) {
			t.Errorf("the store was asked for %s", c)
		}
	}
}

func TestMemoryRouteNeverTakesAPersonFromTheRequest(t *testing.T) {
	nc, _ := jetStreamServer(t)
	alice := (identity.Hasher{}).ID(identity.IssuerKubernetes, userAlice)
	bob := (identity.Hasher{}).ID(identity.IssuerKubernetes, userBob)
	store := seededStore(alice, bob)
	srv := enforcingServer(t, nc, false, withStore(store))
	_, got := readMemory(t, srv.URL+memoryPath+"?principal="+alice+"&person="+alice, tokenBob)
	if factKeys(got) != allThreeScopes || got.Facts[2].Value != "chatty" {
		t.Fatalf("bob naming alice still gets his own: %+v", got.Facts)
	}
	if slices.Contains(store.called(), "export person/"+alice) {
		t.Error("the store was asked for alice's scope on bob's request")
	}
}

func TestMemoryRouteNeedsAVerifiedCallerWhenTheGatewayVerifies(t *testing.T) {
	nc, _ := jetStreamServer(t)
	srv := enforcingServer(t, nc, false, withStore(seededStore("a", "b")))
	if code, _ := readMemory(t, srv.URL+memoryPath, ""); code != http.StatusUnauthorized {
		t.Errorf("no token: %d, want 401", code)
	}
	if code, _ := readMemory(t, srv.URL+memoryPath, "garbage"); code != http.StatusUnauthorized {
		t.Errorf("a token nobody issued: %d, want 401", code)
	}
	if code, _ := readMemory(t, srv.URL+memoryPath, tokenNoRole); code != http.StatusForbidden && code != http.StatusNotFound {
		t.Errorf("a caller who may not use the crew: %d, want 403", code)
	}
	if code, got := readMemory(t, srv.URL+memoryPath, tokenAdmin); code != http.StatusOK || !strings.HasPrefix(factKeys(got), mootAndCrewFacts) {
		t.Errorf("the guard admits a caller who may use the crew: %d %+v", code, got)
	}
}

func TestMemoryRouteOfAnInstallWithNoStoreIsAnEmptyList(t *testing.T) {
	nc, _ := jetStreamServer(t)
	code, got := readMemory(t, gatewayServer(t, nc).URL+memoryPath, "")
	if code != http.StatusOK || got.Facts == nil || len(got.Facts) != 0 {
		t.Fatalf("status %d facts %#v", code, got.Facts)
	}
}

func TestMemoryRouteWithTheStoreDownIs503NotAnEmptyAnswer(t *testing.T) {
	nc, _ := jetStreamServer(t)
	store := seededStore("a", "b")
	store.breakIt()
	if code, _ := readMemory(t, gatewayServer(t, nc, withStore(store)).URL+memoryPath, ""); code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503: an outage is not an empty memory", code)
	}
}

func TestMemoryRouteRejectsABadCrew(t *testing.T) {
	nc, _ := jetStreamServer(t)
	if code, _ := readMemory(t, gatewayServer(t, nc).URL+"/api/v1/discussions/a.b/memory", ""); code != http.StatusBadRequest {
		t.Errorf("status %d, want 400", code)
	}
}

func TestAPromotedFactWithoutAttributesShowsItsIDAsTheKey(t *testing.T) {
	f := memoryFactOf("ns", scopeMoot, "", mootstoreFact("nodes/master", "cp-1"))
	if f.Topic != "nodes" || f.Key != "master" || f.Crew != "" {
		t.Errorf("%+v", f)
	}
	if f := memoryFactOf("ns", scopeMoot, "", mootstoreFact("loose", "x")); f.Key != "loose" || f.Topic != "" {
		t.Errorf("%+v", f)
	}
}

func checkMootAndCrewFact(t *testing.T, moot, crew crewMemoryFact) {
	t.Helper()
	if moot.Crew != "" || moot.Namespace != "ns" || moot.Value != "plain words" || moot.LearnedBy != testAgent {
		t.Errorf("the Moot's fact belongs to no crew: %+v", moot)
	}
	if crew.Crew != pilotCrew || crew.Value != "cp-1" || crew.LearnedAt == "" {
		t.Errorf("the crew's fact: %+v", crew)
	}
}
