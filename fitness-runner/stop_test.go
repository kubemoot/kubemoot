/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
)

const (
	stopTestConversation = "conv-stop"
	stopTestPath         = "/api/v1/discussions/test-crew"
)

// stopDoor is a crew door that accepts one question, streams the given events and counts
// the stops it receives. A held door keeps the stream open until the reader leaves.
type stopDoor struct {
	events   string
	held     bool
	streamed chan struct{}
	stops    atomic.Int32
	statuses []int
}

func (d *stopDoor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodPost && r.URL.Path == stopTestPath:
		_, _ = fmt.Fprintf(w, `{"conversationId":%q}`, stopTestConversation)
	case r.Method == http.MethodPost && r.URL.Path == stopTestPath+"/"+stopTestConversation+"/stop":
		n := int(d.stops.Add(1))
		w.WriteHeader(d.statuses[min(n, len(d.statuses))-1])
	case strings.HasSuffix(r.URL.Path, "/stream"):
		d.stream(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (d *stopDoor) stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprint(w, d.events)
	w.(http.Flusher).Flush()
	if d.streamed != nil {
		close(d.streamed)
	}
	if d.held {
		<-r.Context().Done()
	}
}

func startStopDoor(t *testing.T, d *stopDoor) string {
	t.Helper()
	if len(d.statuses) == 0 {
		d.statuses = []int{http.StatusOK}
	}
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	return srv.URL + stopTestPath
}

func stopTestQuestion() fitnessscript.FitnessTest {
	return fitnessscript.FitnessTest{Constants: map[string]string{constQuestion: "Which pods are down?"}}
}

func TestRunFitnessTest_StopsTheQuestionWhenTimeRunsOut(t *testing.T) {
	door := &stopDoor{held: true}
	outcome := RunFitnessTest(context.Background(), stopTestQuestion(), startStopDoor(t, door), 100*time.Millisecond)
	if outcome.Answered {
		t.Error("a run that ran out of time is not answered")
	}
	if got := door.stops.Load(); got != 1 {
		t.Errorf("stops sent = %d, want 1", got)
	}
}

func TestRunFitnessTest_StopsTheQuestionWhenTheRunIsCancelled(t *testing.T) {
	door := &stopDoor{held: true, streamed: make(chan struct{})}
	endpoint := startStopDoor(t, door)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-door.streamed
		cancel()
	}()
	outcome := RunFitnessTest(ctx, stopTestQuestion(), endpoint, time.Minute)
	if outcome.Answered {
		t.Error("a cancelled run is not answered")
	}
	if got := door.stops.Load(); got != 1 {
		t.Errorf("stops sent = %d, want 1", got)
	}
}

func TestRunFitnessTest_SendsNoStopAfterAnAnswer(t *testing.T) {
	door := &stopDoor{events: "event: done\ndata: {\"type\":\"done\"}\n\n"}
	outcome := RunFitnessTest(context.Background(), stopTestQuestion(), startStopDoor(t, door), 10*time.Second)
	if !outcome.Answered {
		t.Error("a stream that ends with done is answered")
	}
	if got := door.stops.Load(); got != 0 {
		t.Errorf("stops sent = %d, want 0", got)
	}
}

func TestStopConversation(t *testing.T) {
	tests := []struct {
		name      string
		statuses  []int
		wantStops int32
		wantErr   string
	}{
		{"stopped", []int{http.StatusOK}, 1, ""},
		{"sent and not confirmed", []int{http.StatusAccepted}, 1, ""},
		{"taken a moment ago is stopped again", []int{http.StatusConflict, http.StatusConflict, http.StatusOK}, 3, ""},
		{"refused", []int{http.StatusForbidden}, 1, "status 403"},
		{"unknown conversation", []int{http.StatusNotFound}, 1, "status 404"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			door := &stopDoor{statuses: tt.statuses}
			err := stopConversation(context.Background(), &http.Client{}, startStopDoor(t, door),
				stopTestConversation, time.Millisecond)
			checkStopError(t, err, tt.wantErr)
			if got := door.stops.Load(); got != tt.wantStops {
				t.Errorf("stops sent = %d, want %d", got, tt.wantStops)
			}
		})
	}
}

func TestStopConversation_EndsWhenItsTimeRunsOut(t *testing.T) {
	door := &stopDoor{statuses: []int{http.StatusConflict}}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := stopConversation(ctx, &http.Client{}, startStopDoor(t, door), stopTestConversation, time.Hour)
	checkStopError(t, err, "had not begun")
}

func TestStopConversation_ReportsADoorItCannotReach(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	endpoint := srv.URL + stopTestPath
	srv.Close()
	err := stopConversation(context.Background(), &http.Client{}, endpoint, stopTestConversation, time.Millisecond)
	checkStopError(t, err, "/stop")
}

func TestCollectDiscussionStream_DoesNotReconnectAfterACancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	events, timedOut := collectDiscussionStream(ctx, &http.Client{}, startStopDoor(t, &stopDoor{})+"/stream", time.Minute)
	if len(events) != 0 || timedOut {
		t.Errorf("events = %d, timedOut = %v, want none and false", len(events), timedOut)
	}
	if waited := time.Since(started); waited > 500*time.Millisecond {
		t.Errorf("a cancelled run waited %s before it ended, want no reconnect wait", waited)
	}
}

func TestStopNote(t *testing.T) {
	for want, err := range map[string]error{
		"no longer works on it": nil,
		"not confirmed":         fmt.Errorf("POST: %w", context.DeadlineExceeded),
		"could not be stopped":  stopStatus(http.StatusForbidden),
	} {
		if got := stopNote(err); !strings.Contains(got, want) {
			t.Errorf("stopNote(%v) = %q, want it to contain %q", err, got, want)
		}
	}
}

func checkStopError(t *testing.T, err error, want string) {
	t.Helper()
	switch {
	case want == "" && err != nil:
		t.Errorf("unexpected error: %v", err)
	case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
		t.Errorf("error = %v, want one that contains %q", err, want)
	}
}
