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
