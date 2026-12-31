/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package crewask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testToken    = "operator-token"
	testCrewPath = "/api/v1/discussions/pilot"
	testConv     = "c-1"
)

// fakeDoor is a door that answers by script. Each field is a handler for one route.
type fakeDoor struct {
	mu      sync.Mutex
	post    http.HandlerFunc
	streams []http.HandlerFunc
	state   http.HandlerFunc
	opened  int
	auth    []string
	body    map[string]any
}

func (f *fakeDoor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	f.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && r.URL.Path == testCrewPath:
		_ = json.NewDecoder(r.Body).Decode(&f.body)
		f.post(w, r)
	case strings.HasSuffix(r.URL.Path, "/stream"):
		f.mu.Lock()
		i := f.opened
		f.opened++
		f.mu.Unlock()
		f.streams[min(i, len(f.streams)-1)](w, r)
	case strings.HasSuffix(r.URL.Path, "/state"):
		f.state(w, r)
	default:
		http.NotFound(w, r)
	}
}

func accept(w http.ResponseWriter, _ *http.Request) {
	_, _ = fmt.Fprintf(w, `{"conversationId":%q,"requestedAt":"2026-12-18T10:00:00Z"}`, testConv)
}

func events(lines ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i, l := range lines {
			_, _ = fmt.Fprintf(w, "id: t:%d\ndata: %s\n\n", i+1, l)
		}
	}
}

func stateIs(state string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprintf(w, `{"state":%q}`, state) }
}

func status(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

const (
	evSynthesis = `{"type":"synthesis","content":"the answer"}`
	evDone      = `{"type":"done","outcome":"closed"}`
)

func clientFor(srv *httptest.Server) *DoorClient {
	return &DoorClient{
		DoorURL: func(string) string { return srv.URL },
		Token:   func() (string, error) { return testToken, nil },
		HTTP:    srv.Client(),
	}
}

func ask(t *testing.T, f *fakeDoor) (string, error) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return clientFor(srv).Ask(context.Background(), Ref{Namespace: "ns", Name: "pilot"}, "is it safe?")
}

func TestAskReturnsTheAnswerAndSendsTheOperatorToken(t *testing.T) {
	f := &fakeDoor{post: accept, streams: []http.HandlerFunc{events(`{"type":"phase"}`, evSynthesis, evDone)}}
	got, err := ask(t, f)
	if err != nil || got != "the answer" {
		t.Fatalf("answer = %q, %v", got, err)
	}
	for _, a := range f.auth {
		if a != "Bearer "+testToken {
			t.Errorf("Authorization = %q, want the operator's token on every call", a)
		}
	}
	if f.body["message"] != "is it safe?" || f.body["incognito"] != true {
		t.Errorf("body = %v, want the question, asked incognito", f.body)
	}
}

func TestAskMapsAFailureToItsReason(t *testing.T) {
	tests := []struct {
		name string
		door *fakeDoor
		want error
	}{
		{"unauthorized", &fakeDoor{post: status(http.StatusUnauthorized)}, ErrRefused},
		{"forbidden", &fakeDoor{post: status(http.StatusForbidden)}, ErrRefused},
		{"unknown crew", &fakeDoor{post: status(http.StatusNotFound)}, ErrUnreachable},
		{"door down", &fakeDoor{post: status(http.StatusServiceUnavailable)}, ErrUnreachable},
		{"bad request", &fakeDoor{post: status(http.StatusBadRequest)}, ErrNoAnswer},
		{"refused on the stream", &fakeDoor{post: accept, streams: []http.HandlerFunc{status(http.StatusForbidden)}}, ErrRefused},
		{"no conversation", &fakeDoor{post: func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) }}, ErrNoAnswer},
		{"error event", &fakeDoor{post: accept, streams: []http.HandlerFunc{events(`{"type":"error","error":"no model"}`)}}, ErrNoAnswer},
		{"closed with no answer", &fakeDoor{post: accept, streams: []http.HandlerFunc{events(evDone)}}, ErrNoAnswer},
		{"ended and finished", &fakeDoor{post: accept, streams: []http.HandlerFunc{events(`{"type":"phase"}`)}, state: stateIs("finished")}, ErrNoAnswer},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ask(t, tc.door)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if got, want := ReasonOf(err), ReasonOf(tc.want); got != want {
				t.Errorf("reason = %s, want %s", got, want)
			}
		})
	}
}

// doorFixture is the table of door responses both the operator's and the gateway's clients are
// tested against (testdata/door-responses.json): what each door response must become.
type doorFixture struct {
	Cases []struct {
		Name string `json:"name"`
		Post struct {
			Status int             `json:"status"`
			Body   json.RawMessage `json:"body"`
		} `json:"post"`
		Streams []struct {
			Status int      `json:"status"`
			Events []string `json:"events"`
		} `json:"streams"`
		State string `json:"state"`
		Want  struct {
			Reason string `json:"reason"`
			Answer string `json:"answer"`
		} `json:"want"`
	} `json:"cases"`
}

func TestAskFollowsTheSharedDoorResponses(t *testing.T) {
	raw, err := os.ReadFile("testdata/door-responses.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture doorFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			f := &fakeDoor{state: stateIs(tc.State)}
			f.post = func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.Post.Status)
				_, _ = w.Write(tc.Post.Body)
			}
			for _, s := range tc.Streams {
				if s.Status != http.StatusOK {
					f.streams = append(f.streams, status(s.Status))
					continue
				}
				f.streams = append(f.streams, events(s.Events...))
			}
			got, err := ask(t, f)
			if reason := ReasonOf(err); reason != tc.Want.Reason || got != tc.Want.Answer {
				t.Fatalf("got %q with reason %s (%v), want %q with %s", got, reason, err, tc.Want.Answer, tc.Want.Reason)
			}
		})
	}
}

func TestAskUnreachableWhenNothingListens(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	c := clientFor(srv)
	srv.Close()
	_, err := c.Ask(context.Background(), Ref{Namespace: "ns", Name: "pilot"}, "q")
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("error = %v, want unreachable", err)
	}
}

// A slow answer is followed by the door's state, not a clock: the stream ends while the turn is
// still running, the client opens it again, and the second reading carries the answer.
func TestAskFollowsARunningTurnToItsAnswer(t *testing.T) {
	var resumed string
	f := &fakeDoor{
		post: accept,
		streams: []http.HandlerFunc{
			events(`{"type":"phase"}`),
			func(w http.ResponseWriter, r *http.Request) {
				resumed = r.URL.Query().Get("lastEventId")
				events(evSynthesis, evDone)(w, r)
			},
		},
		state: stateIs("running"),
	}
	got, err := ask(t, f)
	if err != nil || got != "the answer" {
		t.Fatalf("answer = %q, %v", got, err)
	}
	if f.opened != 2 || resumed != "t:1" {
		t.Errorf("streams opened = %d, resumed at %q, want 2 and t:1", f.opened, resumed)
	}
}

func TestAskSafetyNetEndsAQuestionThatNeverEnds(t *testing.T) {
	f := &fakeDoor{post: accept, state: stateIs("running"),
		streams: []http.HandlerFunc{func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c := clientFor(srv)
	c.SafetyNet = 50 * time.Millisecond
	_, err := c.Ask(context.Background(), Ref{Namespace: "ns", Name: "pilot"}, "q")
	if !errors.Is(err, ErrNoAnswer) {
		t.Fatalf("error = %v, want no answer from the safety net", err)
	}
}

// Removes: TestAskWithoutATokenAsksAnonymously (replaced by TestAskReportsAnUnreadableToken and
// TestAskWithAnEmptyTokenAsksAnonymously), Jonathan's 2026-12-18 decision: an unreadable token is its own reason.
func TestAskReportsAnUnreadableToken(t *testing.T) {
	f := &fakeDoor{post: status(http.StatusUnauthorized)}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c := clientFor(srv)
	c.Token = func() (string, error) { return "", errors.New("open /token: no such file") }
	_, err := c.Ask(context.Background(), Ref{Namespace: "ns", Name: "pilot"}, "q")
	if !errors.Is(err, ErrTokenUnreadable) || errors.Is(err, ErrRefused) || ReasonOf(err) != ReasonTokenUnreadable {
		t.Fatalf("error = %v, want TokenUnreadable and not a refusal", err)
	}
	if len(f.auth) != 0 {
		t.Errorf("the door saw %d calls, want none when the token cannot be read", len(f.auth))
	}
}

func TestAskWithAnEmptyTokenAsksAnonymously(t *testing.T) {
	f := &fakeDoor{post: status(http.StatusUnauthorized)}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c := clientFor(srv)
	c.Token = func() (string, error) { return "", nil }
	_, err := c.Ask(context.Background(), Ref{Namespace: "ns", Name: "pilot"}, "q")
	if !errors.Is(err, ErrRefused) || f.auth[0] != "" {
		t.Fatalf("error = %v, auth = %q, want a refusal asked without a token", err, f.auth)
	}
}

func TestReasonOfAndRef(t *testing.T) {
	if ReasonOf(nil) != ReasonAnswered || ReasonOf(errors.New("x")) != ReasonNoAnswer {
		t.Error("ReasonOf: nil is Answered, an unknown error is NoAnswer")
	}
	if got := (Ref{Namespace: "a", Name: "b"}).String(); got != "a/b" {
		t.Errorf("Ref = %q", got)
	}
}

func TestFileTokenReadsEachTime(t *testing.T) {
	path := t.TempDir() + "/token"
	read := FileToken(path)
	if _, err := read(); err == nil {
		t.Fatal("a missing file is an error")
	}
	if err := writeFile(path, " abc\n"); err != nil {
		t.Fatal(err)
	}
	if got, _ := read(); got != "abc" {
		t.Errorf("token = %q", got)
	}
}

func writeFile(path, content string) error { return os.WriteFile(path, []byte(content), 0o600) }

func TestAskNamesItsRequestToTheStream(t *testing.T) {
	for name, want := range map[string]string{"a door that names requests": "r-1", "an older door": ""} {
		t.Run(name, func(t *testing.T) {
			var got url.Values
			f := &fakeDoor{
				post: func(w http.ResponseWriter, _ *http.Request) {
					_, _ = fmt.Fprintf(w, `{"conversationId":%q,"requestedAt":"2026-12-18T10:00:00Z","requestId":%q}`, testConv, want)
				},
				streams: []http.HandlerFunc{func(w http.ResponseWriter, r *http.Request) {
					got = r.URL.Query()
					events(evSynthesis, evDone)(w, r)
				}},
			}
			if _, err := ask(t, f); err != nil {
				t.Fatal(err)
			}
			if got.Get("requestId") != want || got.Has("requestId") != (want != "") {
				t.Errorf("stream query = %v, want requestId %q", got, want)
			}
		})
	}
}
