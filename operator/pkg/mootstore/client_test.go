package mootstore

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	crewName = "scout"
	testURL  = "http://s"
)

func tokenFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte("operator-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPromoteAndEraseSpeakTheStoresAPI(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer operator-token" {
			t.Errorf("authorization %q", r.Header.Get("Authorization"))
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := json.Marshal(body)
		seen = append(seen, r.URL.Path+" "+string(raw))
		_, _ = w.Write([]byte(`{"promoted":3,"facts":0}`))
	}))
	defer srv.Close()
	c := New(srv.URL+"/", "team-a", tokenFile(t))
	n, err := c.Promote(context.Background(), crewName)
	if err != nil || n != 3 {
		t.Fatalf("promote: %d %v", n, err)
	}
	if err := c.EraseCrew(context.Background(), crewName); err != nil {
		t.Fatal(err)
	}
	want := []string{`/v1/memory/promote {"crew":"scout"}`, `/v1/erase/scope {"scope":{"ref":"scout","scope":"crew"}}`}
	if len(seen) != 2 || seen[0] != want[0] || seen[1] != want[1] {
		t.Fatalf("requests %v, want %v", seen, want)
	}
	if c.URL() != srv.URL {
		t.Fatalf("url %q, want %q (the trailing slash is dropped)", c.URL(), srv.URL)
	}
	if c.Namespace() != "team-a" {
		t.Fatalf("namespace %q", c.Namespace())
	}
}

func TestRefusalsAndOutagesAreErrorsThatNameNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "secret detail of the store", http.StatusForbidden)
	}))
	c := New(srv.URL, "team-a", tokenFile(t))
	_, err := c.Promote(context.Background(), crewName)
	if !errors.Is(err, ErrStore) || strings.Contains(err.Error(), "secret detail") {
		t.Fatalf("a refusal: %v", err)
	}
	srv.Close()
	if _, err := c.Promote(context.Background(), crewName); !errors.Is(err, ErrStore) {
		t.Fatalf("an unreachable store: %v", err)
	}
	missing := New(srv.URL, "team-a", filepath.Join(t.TempDir(), "gone"))
	if err := missing.EraseCrew(context.Background(), crewName); !errors.Is(err, ErrStore) {
		t.Fatalf("no token: %v", err)
	}
}

func TestFromEnvBuildsAClientOnlyWhenTheInstallRunsAStore(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if FromEnv(env(nil)) != nil || FromEnv(env(map[string]string{EnvURL: testURL})) != nil ||
		FromEnv(env(map[string]string{EnvNamespace: "ns"})) != nil {
		t.Fatal("a store needs both an address and a namespace")
	}
	c := FromEnv(env(map[string]string{EnvURL: testURL, EnvNamespace: "ns"}))
	if c == nil || c.tokenFile != DefaultTokenFile {
		t.Fatalf("client %+v", c)
	}
	if c = FromEnv(env(map[string]string{EnvURL: testURL, EnvNamespace: "ns", EnvTokenFile: "/x"})); c.tokenFile != "/x" {
		t.Fatalf("client %+v", c)
	}
}

// recordingStore answers an export with one fact and everything else with fixed counts, and records
// each request as "<path> <body>".
func recordingStore(seen *[]string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := json.Marshal(body)
		*seen = append(*seen, r.URL.Path+" "+string(raw))
		if r.URL.Path == "/v1/memory/export" {
			_, _ = w.Write([]byte(`{"facts":[{"id":"a/b","text":"t","attributes":{"topic":"a","key":"b"},"scope":"crew"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"conversations":1,"facts":2,"sourcesDropped":3}`))
	}))
}

func TestExportSpeaksTheStoresAPI(t *testing.T) {
	var seen []string
	srv := recordingStore(&seen)
	defer srv.Close()
	c := New(srv.URL, "team-a", tokenFile(t))
	facts, err := c.Export(context.Background(), ScopeCrew, crewName)
	if err != nil || len(facts) != 1 || facts[0].Attributes["topic"] != "a" {
		t.Fatalf("export: %v %v", facts, err)
	}
	if _, err := c.Export(context.Background(), ScopeMoot, ""); err != nil {
		t.Fatal(err)
	}
	want := []string{`/v1/memory/export {"scope":{"ref":"scout","scope":"crew"}}`, `/v1/memory/export {"scope":{"scope":"moot"}}`}
	if len(seen) != 2 || seen[0] != want[0] || seen[1] != want[1] {
		t.Fatalf("requests %v, want %v", seen, want)
	}
}

func TestErasuresSpeakTheStoresAPI(t *testing.T) {
	var seen []string
	srv := recordingStore(&seen)
	defer srv.Close()
	c := New(srv.URL, "team-a", tokenFile(t))
	for _, call := range []func() (Erased, error){
		func() (Erased, error) { return c.EraseScope(context.Background(), ScopePerson, "p1") },
		func() (Erased, error) { return c.EraseConversation(context.Background(), "c1") },
		func() (Erased, error) { return c.ErasePrincipal(context.Background(), "p1") },
	} {
		got, err := call()
		if err != nil || got != (Erased{Conversations: 1, Facts: 2, SourcesDropped: 3}) {
			t.Fatalf("erase: %+v %v", got, err)
		}
	}
	want := []string{
		`/v1/erase/scope {"scope":{"ref":"p1","scope":"person"}}`,
		`/v1/erase/conversation {"id":"c1"}`,
		`/v1/erase/principal {"principal":"p1"}`,
	}
	for i := range want {
		if i >= len(seen) || seen[i] != want[i] {
			t.Errorf("request %d: %v, want %s", i, seen, want[i])
		}
	}
}
