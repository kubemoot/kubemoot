package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
)

const fitnessPath = "/api/v1/discussions/pilot/fitness-artifact?key="

func fitnessBucketOf(t *testing.T, js jetstream.JetStream, crew string) jetstream.ObjectStore {
	t.Helper()
	store, err := js.CreateObjectStore(context.Background(), jetstream.ObjectStoreConfig{
		Bucket: crewscope.Scope{Crew: crew}.FitnessBucket()})
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestFitnessArtifactRouteServesAnObjectOfTheCrewsBucket(t *testing.T) {
	nc, js := jetStreamServer(t)
	store := fitnessBucketOf(t, js, "pilot")
	if _, err := store.PutString(context.Background(), "ns/suite/run1/s0-i0.json", `{"events":[]}`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PutString(context.Background(), "ns/suite/run1/report.csv", "a,b"); err != nil {
		t.Fatal(err)
	}
	srv := gatewayServer(t, nc)
	code, body, length := getArtifactBody(t, srv.URL+fitnessPath+"ns/suite/run1/s0-i0.json")
	if code != http.StatusOK || body != `{"events":[]}` || length != "13" {
		t.Fatalf("status %d length %s body %q", code, length, body)
	}
	resp := do(t, http.MethodGet, srv.URL+fitnessPath+"ns/suite/run1/s0-i0.json", "", "")
	if got := resp.Header.Get("Content-Type"); got != mimeJSON {
		t.Errorf("a .json key is served as %q", got)
	}
	resp = do(t, http.MethodGet, srv.URL+fitnessPath+"ns/suite/run1/report.csv", "", "")
	if got := resp.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
		t.Errorf("another key is served as %q", got)
	}
}

func TestFitnessArtifactRouteKeepsTheCrewAndNamespaceScope(t *testing.T) {
	nc, js := jetStreamServer(t)
	if _, err := fitnessBucketOf(t, js, "other").PutString(context.Background(), "ns/suite/run1/theirs.json", "theirs"); err != nil {
		t.Fatal(err)
	}
	if _, err := fitnessBucketOf(t, js, "pilot").PutString(context.Background(), "ns2/suite/run1/x.json", "another namespace"); err != nil {
		t.Fatal(err)
	}
	srv := gatewayServer(t, nc)
	for _, key := range []string{
		"ns/suite/run1/theirs.json",  // another crew's bucket holds it
		"ns2/suite/run1/x.json",      // outside the namespace
		"ns/suite/../../ns2/x.json",  // relative
		"ns//run1/x.json",            // an empty segment
		"ns/suite/run1/missing.json", // not there
		"/ns/suite/run1/x.json",      // absolute
		"ns/",                        // nothing below the namespace
		"ns/suite/run1\\x.json",      // a backslash
		"ns/" + strings.Repeat("a", maxFitnessKeyLength),
	} {
		if code, body, _ := getArtifactBody(t, srv.URL+fitnessPath+key); code != http.StatusNotFound || strings.Contains(body, "theirs") {
			t.Errorf("%q: status %d body %q, want 404", key, code, body)
		}
	}
	if code, _, _ := getArtifactBody(t, srv.URL+"/api/v1/discussions/pilot/fitness-artifact"); code != http.StatusBadRequest {
		t.Errorf("no key: status %d, want 400", code)
	}
}

func TestFitnessArtifactRouteOfACrewWithoutABucketIsNotFound(t *testing.T) {
	nc, _ := jetStreamServer(t)
	if code, _, _ := getArtifactBody(t, gatewayServer(t, nc).URL+fitnessPath+"ns/suite/run1/x.json"); code != http.StatusNotFound {
		t.Errorf("status %d, want 404", code)
	}
}

func TestFitnessArtifactRouteIsGuarded(t *testing.T) {
	nc, js := jetStreamServer(t)
	if _, err := fitnessBucketOf(t, js, "pilot").PutString(context.Background(), "ns/suite/run1/x.json", "{}"); err != nil {
		t.Fatal(err)
	}
	srv := enforcingServer(t, nc, false)
	url := srv.URL + fitnessPath + "ns/suite/run1/x.json"
	if got := do(t, http.MethodGet, url, "", "").StatusCode; got != http.StatusUnauthorized {
		t.Errorf("no token: %d, want 401", got)
	}
	if got := do(t, http.MethodGet, url, tokenNoRole, "").StatusCode; got == http.StatusOK {
		t.Errorf("a caller who may not use the crew read a fitness artifact")
	}
	if got := do(t, http.MethodGet, url, tokenAlice, "").StatusCode; got != http.StatusOK {
		t.Errorf("a caller who may use the crew: %d", got)
	}
}
