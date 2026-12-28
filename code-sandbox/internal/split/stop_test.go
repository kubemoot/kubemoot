package split

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/runner"
)

type outcome struct {
	stdout string
	err    error
}

func (p *pod) start(code string) <-chan outcome {
	done := make(chan outcome, 1)
	go func() {
		res, err := p.server.Execute(context.Background(), langSh, code)
		done <- outcome{res.Stdout, err}
	}()
	return done
}

// waitFor returns once ok holds; the deadline is a safety net.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never happened: %s", what)
		}
	}
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func TestStopEndsTheRunningProgramAndStartsNoOther(t *testing.T) {
	p := newPod(t)
	marks := t.TempDir()
	first, second := filepath.Join(marks, "first"), filepath.Join(marks, "second")
	running := p.start("touch " + first + "; sleep 15; echo finished")
	waitFor(t, "the first program to start", func() bool { return exists(first) })
	queued := p.start("touch " + second)
	waitFor(t, "the second call to wait", func() bool { return p.client.turn.waiting.Load() == 1 })

	began := time.Now()
	if err := p.client.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
	expectEndedByStop(t, began, running, queued)
	expectStopped(t, p, second)
}

func expectEndedByStop(t *testing.T, began time.Time, running, queued <-chan outcome) {
	t.Helper()
	if got := <-queued; got.err == nil || !strings.Contains(got.err.Error(), "stopping") {
		t.Errorf("the queued call: %+v", got)
	}
	if got := <-running; strings.Contains(got.stdout, "finished") {
		t.Errorf("the running program ran to its end: %+v", got)
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("stopping took %s", took)
	}
}

// expectStopped fails if the runner or the server still takes a call, or the program marking mark ran.
func expectStopped(t *testing.T, p *pod, mark string) {
	t.Helper()
	select {
	case <-p.agent.Stopped():
	default:
		t.Error("the runner does not say it stopped")
	}
	// A call that reaches the runner after the stop, from whoever holds the key, starts nothing.
	other := &runner.Runner{Timeout: time.Second, MaxOutput: 10, Remote: NewClient(p.client.addr, testKey)}
	if _, err := other.Execute(context.Background(), langSh, "touch "+mark); err == nil ||
		!strings.Contains(err.Error(), "stopping") {
		t.Errorf("a late call: %v", err)
	}
	if _, err := p.server.Execute(context.Background(), langSh, "touch "+mark); err == nil {
		t.Error("the server took a call after the stop")
	}
	if exists(mark) {
		t.Error("a program started after the stop")
	}
}

func TestStopNeedsTheChannelKey(t *testing.T) {
	p := newPod(t)
	for _, key := range []string{"", "wrong"} {
		p.client.key, p.client.turn = key, newGate()
		if err := p.client.Stop(context.Background()); err == nil || !strings.Contains(err.Error(), "401") {
			t.Errorf("key %q: %v", key, err)
		}
	}
	rec := httptest.NewRecorder()
	p.agent.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, stopPath, nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("no header: status %d", rec.Code)
	}
	select {
	case <-p.agent.Stopped():
		t.Fatal("stopped without the key")
	default:
	}
}

func TestStoppingAnUnreachableRunnerIsAnError(t *testing.T) {
	c := NewClient("127.0.0.1:1", testKey)
	if err := c.Stop(context.Background()); err == nil {
		t.Fatal("no error")
	}
	if _, err := c.turn.enter(context.Background(), time.Second); err != errStopping {
		t.Errorf("the client still takes calls: %v", err)
	}
}
