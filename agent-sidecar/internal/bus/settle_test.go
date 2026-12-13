package bus_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/nats-io/nats.go"

	kbus "github.com/kubemoot/kubemoot/operator/pkg/bus"

	"github.com/kubemoot/kubemoot/agent-sidecar/internal/a2a"
	"github.com/kubemoot/kubemoot/agent-sidecar/internal/bus"
	"github.com/kubemoot/kubemoot/agent-sidecar/internal/bustest"
	"github.com/kubemoot/kubemoot/agent-sidecar/internal/turn"
)

// When the terminal signal cannot be published the message is asked for again and the turn runs again;
// the second delivery must not be taken for a duplicate of the first.
func TestATerminalSignalThatCouldNotBePublishedIsRetried(t *testing.T) {
	p := newPod(t, options{consumer: true, ackWait: 30 * time.Second}, answer("eventually"))
	var refused atomic.Bool
	p.pub.Send = func(m *nats.Msg) error {
		if !refused.Load() && contains(string(m.Data), `"messageType":"agree"`) {
			refused.Store(true)
			return errors.New("nats: connection closed")
		}
		return p.nc.PublishMsg(m)
	}
	p.advisory(t, "s1", agent)
	m := p.nextOf(t, agree)
	if m.Content != "eventually" || p.h.calls.Load() != 2 {
		t.Fatalf("want the answer from a second run, got %q after %d runs", m.Content, p.h.calls.Load())
	}
}

// awaitQueued waits until the agent says the turn of the thread is queued for a slot.
func (p *pod) awaitQueued(t *testing.T, thread string) {
	t.Helper()
	for {
		m := p.next(t)
		if m.ThreadID == thread && m.MessageType == waiting && m.Metadata["reason"] == "queued" {
			return
		}
	}
}

func TestATurnWaitingForASlotSaysSoAndCanBeStoppedWhileItWaits(t *testing.T) {
	gate := make(chan struct{})
	p := newPod(t, options{}, func(ctx context.Context, _ *sdk.Message, _ *turn.Meter) (a2a.Result, error) {
		select {
		case <-gate:
		case <-ctx.Done():
		}
		return answer("ok")(nil, nil, nil)
	})
	p.advisory(t, "q1", agent)
	p.nextOf(t, evaluating)
	p.advisory(t, "q2", agent)
	p.awaitQueued(t, "q2")
	p.send(t, "stop_requested", "human", "q2", nil)
	// A stop that reaches a queued turn leaves nothing to observe: no signal, no settled delivery, and
	// the "ignored" count also takes the agent's own echoed signals. The runner takes the bus messages
	// of one subscription in order, so a third thread that is seen to queue proves the stop was already
	// delivered before the slot comes free.
	// Guarantee: one core subscription runs its callback in order, and handle cancels a stopped thread's turns synchronously (source.go bind, runner.go stopThread).
	p.advisory(t, "q3", agent)
	p.awaitQueued(t, "q3")
	close(gate)
	p.nextOf(t, agree) // q1 finishes
	p.nextOf(t, agree) // q3 takes the slot after it
	if ran := p.h.threadsRun(); len(ran) != 2 || ran[0] != "q1" || ran[1] != "q3" {
		t.Fatalf("the stopped, queued turn must never reach the harness; the turns that ran: %v", ran)
	}
}

func TestShutdownCancelsTurnsInFlightAndWaitsForThem(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	p := newPodWith(t, ctx, options{}, func(c context.Context, _ *sdk.Message, _ *turn.Meter) (a2a.Result, error) {
		close(started)
		<-c.Done()
		return a2a.Result{}, c.Err()
	})
	p.advisory(t, "z1", agent)
	<-started
	cancel()
	done := make(chan struct{})
	go func() { p.runner.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(waitFor):
		t.Fatal("a turn in flight outlived the shutdown")
	}
	for {
		select {
		case m := <-p.got:
			if m.MessageType != evaluating {
				t.Fatalf("a turn cut by shutdown publishes no terminal signal, got %s", m.MessageType)
			}
		case <-time.After(300 * time.Millisecond):
			return
		}
	}
}

func TestALifecycleWithNoTimingsDefaultsInsteadOfPanicking(t *testing.T) {
	p := newPod(t, options{}, answer("x"))
	life := make(chan kbus.DiscussionMessage, 2)
	rc := bustest.Connect(t, p.url)
	if _, err := rc.Subscribe("kubemoot.lifecycle.>", func(m *nats.Msg) {
		var msg kbus.DiscussionMessage
		_ = json.Unmarshal(m.Data, &msg)
		life <- msg
	}); err != nil {
		t.Fatal(err)
	}
	_ = rc.Flush()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l := &bus.Lifecycle{Pub: p.pub, Ready: func() bool { return false }, NATS: func() bool { return true },
		Harness: func() bool { return true }}
	go l.Run(ctx)
	select {
	case m := <-life:
		if m.MessageType != kbus.DiscussionMessageMessageTypeWaking {
			t.Errorf("%s", m.MessageType)
		}
	case <-time.After(waitFor):
		t.Fatal("no waking signal")
	}
}
