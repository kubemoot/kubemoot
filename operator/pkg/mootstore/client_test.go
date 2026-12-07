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

// answeringStore answers every request with body and records the path and the JSON body of each.
func answeringStore(t *testing.T, status int, body string) (*Client, *[]string) {
	t.Helper()
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got map[string]any
		_ = json.NewDecoder(r.Body).Decode(&got)
		raw, _ := json.Marshal(got)
		seen = append(seen, r.URL.Path+" "+string(raw))
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL, "team-a", tokenFile(t)), &seen
}

func TestWriteSendsAnAdministratorsFactWithTheAdminConversation(t *testing.T) {
	c, seen := answeringStore(t, http.StatusOK, `{"status":"replaced","reason":""}`)
	got, err := c.Write(context.Background(), ScopeCrew, crewName, "hardware/gpu0", "RTX 5090", map[string]string{"topic": "hardware"}, ModeAny)
	if err != nil || got.Status != "replaced" {
		t.Fatalf("%+v %v", got, err)
	}
	want := `/v1/memory/write {"fact":{"attributes":{"topic":"hardware"},"id":"hardware/gpu0",` +
		`"source":{"conversationId":"admin-edit"},"text":"RTX 5090"},"scope":{"ref":"scout","scope":"crew"}}`
	if len(*seen) != 1 || (*seen)[0] != want {
		t.Fatalf("request %v, want %s", *seen, want)
	}
	if AdminConversation != "admin-edit" {
		t.Errorf("the conversation an edit names is %q", AdminConversation)
	}
}

func TestAMootWriteNamesNoCrew(t *testing.T) {
	c, seen := answeringStore(t, http.StatusOK, `{"status":"accepted"}`)
	if _, err := c.Write(context.Background(), ScopeMoot, "", "a/b", "t", nil, ModeAny); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains((*seen)[0], `"scope":{"scope":"moot"}`) {
		t.Errorf("request %v", *seen)
	}
}

func TestARejectedWriteIsAReceiptAndARefusedOneIsAnError(t *testing.T) {
	c, _ := answeringStore(t, http.StatusOK, `{"status":"rejected","reason":"it looks like a credential"}`)
	got, err := c.Write(context.Background(), ScopeCrew, crewName, "a/b", "t", nil, ModeAny)
	if err != nil || got.Status != "rejected" || got.Reason == "" {
		t.Fatalf("a rejection is the store's answer, not a failure: %+v %v", got, err)
	}
	refused, _ := answeringStore(t, http.StatusForbidden, "secret detail")
	if _, err := refused.Write(context.Background(), ScopeCrew, crewName, "a/b", "t", nil, ModeAny); !errors.Is(err, ErrStore) || strings.Contains(err.Error(), "secret detail") {
		t.Fatalf("a refusal: %v", err)
	}
}

func TestDeleteFactSaysWhetherThereWasOne(t *testing.T) {
	c, seen := answeringStore(t, http.StatusOK, `{"deleted":true}`)
	ok, err := c.DeleteFact(context.Background(), ScopeCrew, crewName, "a/b")
	if err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if (*seen)[0] != `/v1/memory/delete {"id":"a/b","scope":{"ref":"scout","scope":"crew"}}` {
		t.Errorf("request %v", *seen)
	}
	none, _ := answeringStore(t, http.StatusOK, `{"deleted":false}`)
	if ok, err := none.DeleteFact(context.Background(), ScopeMoot, "", "a/b"); err != nil || ok {
		t.Errorf("%v %v", ok, err)
	}
	down, _ := answeringStore(t, http.StatusServiceUnavailable, "")
	if _, err := down.DeleteFact(context.Background(), ScopeMoot, "", "a/b"); !errors.Is(err, ErrStore) {
		t.Errorf("an outage: %v", err)
	}
}

func TestAppendAuditSendsTheActionAndObjectsAndNoText(t *testing.T) {
	c, seen := answeringStore(t, http.StatusOK, `{}`)
	if err := c.AppendAudit(context.Background(), "alice", "memory.write", []string{"scope.moot", "fact.a/b"}); err != nil {
		t.Fatal(err)
	}
	if (*seen)[0] != `/v1/audit/append {"action":"memory.write","objects":["scope.moot","fact.a/b"],"principal":"alice"}` {
		t.Errorf("request %v", *seen)
	}
	down, _ := answeringStore(t, http.StatusBadRequest, "")
	if err := down.AppendAudit(context.Background(), "alice", "Bad Action", nil); !errors.Is(err, ErrStore) {
		t.Errorf("a refused entry: %v", err)
	}
}

func TestForgottenAsksWhichIdsTheScopeForgot(t *testing.T) {
	c, seen := answeringStore(t, http.StatusOK, `{"forgotten":["a/b"]}`)
	got, err := c.Forgotten(context.Background(), ScopeCrew, crewName, []string{"a/b", "c/d"})
	if err != nil || len(got) != 1 || got[0] != "a/b" {
		t.Fatalf("%v %v", got, err)
	}
	want := `/v1/memory/forgotten {"ids":["a/b","c/d"],"scope":{"ref":"scout","scope":"crew"}}`
	if len(*seen) != 1 || (*seen)[0] != want {
		t.Fatalf("request %v, want %s", *seen, want)
	}
	refused, _ := answeringStore(t, http.StatusForbidden, "no")
	if _, err := refused.Forgotten(context.Background(), ScopeCrew, crewName, []string{"x"}); !errors.Is(err, ErrStore) || !errors.Is(err, ErrRejected) {
		t.Fatalf("a refusal: %v", err)
	}
}

func TestAWriteModeIsSentAndItsRefusalsAreNamed(t *testing.T) {
	cases := map[string]struct {
		status int
		mode   string
		want   error
		body   string
	}{
		"add that finds the fact":    {http.StatusConflict, ModeAdd, ErrExists, `"mode":"add"`},
		"edit that finds no fact":    {http.StatusNotFound, ModeEdit, ErrNoFact, `"mode":"edit"`},
		"any other refusal":          {http.StatusForbidden, ModeAdd, ErrStore, `"mode":"add"`},
		"no mode sends none":         {http.StatusConflict, ModeAny, ErrExists, `"fact"`},
		"a refusal is still a store": {http.StatusNotFound, ModeEdit, ErrStore, `"mode":"edit"`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			cl, seen := answeringStore(t, c.status, "{}")
			_, err := cl.Write(context.Background(), ScopeCrew, crewName, "a/b", "t", nil, c.mode)
			if !errors.Is(err, c.want) || !strings.Contains((*seen)[0], c.body) {
				t.Fatalf("err %v, request %v", err, *seen)
			}
			if c.mode == ModeAny && strings.Contains((*seen)[0], `"mode"`) {
				t.Errorf("no mode must send no mode: %v", *seen)
			}
		})
	}
	if errors.Is(ErrExists, ErrNoFact) || errors.Is(ErrNoFact, ErrExists) {
		t.Error("the two refusals are distinct")
	}
}

func TestEraseTrialNamesTheOwningCrewAndTheTrialAndNeverTheCrewsScope(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := json.Marshal(body)
		seen = append(seen, r.URL.Path+" "+string(raw))
		_, _ = w.Write([]byte(`{"facts":2}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "team-a", tokenFile(t))
	if err := c.EraseTrial(context.Background(), crewName, "nightly-1-0"); err != nil {
		t.Fatal(err)
	}
	want := `/v1/erase/scope {"scope":{"crew":"scout","ref":"nightly-1-0","scope":"trial"}}`
	if len(seen) != 1 || seen[0] != want {
		t.Fatalf("requests %v, want %v", seen, want)
	}
}

func TestEraseTrialRefusalsAreErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no", http.StatusForbidden)
	}))
	defer srv.Close()
	if err := New(srv.URL, "team-a", tokenFile(t)).EraseTrial(context.Background(), crewName, "x"); !errors.Is(err, ErrStore) || !errors.Is(err, ErrRejected) {
		t.Fatalf("a refusal: %v", err)
	}
}
