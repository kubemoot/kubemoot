package bus_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/nats-io/nats.go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	kbus "github.com/kubemoot/kubemoot/operator/pkg/bus"

	"github.com/kubemoot/kubemoot/agent-sidecar/internal/a2a"
	"github.com/kubemoot/kubemoot/agent-sidecar/internal/bus"
	"github.com/kubemoot/kubemoot/agent-sidecar/internal/bustest"
	"github.com/kubemoot/kubemoot/agent-sidecar/internal/obs"
	"github.com/kubemoot/kubemoot/agent-sidecar/internal/turn"
)

// consumerInfo reads the agent's durable consumer.
func consumerInfo(t *testing.T, p *pod) *nats.ConsumerInfo {
	t.Helper()
	ci, err := p.js.ConsumerInfo(id.DiscussStream(), id.ConsumerName())
	if err != nil {
		t.Fatal(err)
	}
	return ci
}

func TestTheOperatorsDurableConsumerIsBoundAndTheMessageSettledAfterTheSignal(t *testing.T) {
	p := newPod(t, options{consumer: true}, answer("bound"))
	p.advisory(t, "j1", agent)
	p.nextOf(t, agree)
	deadline := time.Now().Add(waitFor)
	for consumerInfo(t, p).NumAckPending != 0 || consumerInfo(t, p).AckFloor.Consumer == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the message was never acknowledged: %+v", consumerInfo(t, p))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A turn that outlasts the consumer's AckWait runs once: the sidecar reports progress for as long as the
// turn lives, and a copy the server delivers again anyway is dropped as a duplicate. JetStream delivers
// at least once and can redeliver a message whose progress acks are on time (reproduced with a plain
// client on nats-server 2.15.3 and 2.15.4), so the turn running once is the sidecar's guarantee. The
// consumer here has the operator's shape (explicit acknowledgement, MaxDeliver 3) with an AckWait of
// 3 seconds and a turn of 5.
func TestAProgressAckKeepsALongTurnFromBeingDeliveredAgain(t *testing.T) {
	if testing.Short() {
		t.Skip("medium: 5s, waits past the redelivery interval")
	}
	var pp atomic.Pointer[pod]
	p := newPod(t, options{consumer: true, ackWait: 3 * time.Second, progressSec: 1}, func(ctx context.Context, _ *sdk.Message,
		_ *turn.Meter) (a2a.Result, error) {
		// The turn lives past the AckWait once the sidecar has reported progress for it more times than
		// the AckWait holds intervals: it ends on that observed state, not on a clock.
		awaitState(t, "progress reported past the AckWait", func() bool { return pp.Load().progressAcks(t) >= 5 })
		return answer("worth the wait")(nil, nil, nil)
	})
	pp.Store(p)
	p.advisory(t, "j2", agent)
	p.nextOf(t, agree)
	ci := consumerInfo(t, p)
	if n := p.h.calls.Load(); n != 1 {
		t.Fatalf("%d turns ran", n)
	}
	if d := p.deliveries(t, "duplicate"); float64(ci.NumRedelivered) > d {
		t.Fatalf("a redelivered turn was not dropped as a duplicate (%v dropped): %+v", d, ci)
	}
}

// The control for the test above: without progress acks the same turn is delivered again, which is
// what the sidecar prevents.
func TestWithoutProgressAcksTheSameTurnIsDeliveredAgain(t *testing.T) {
	var pp atomic.Pointer[pod]
	p := newPod(t, options{consumer: true, ackWait: time.Second, progressSec: 3600}, func(ctx context.Context, _ *sdk.Message,
		_ *turn.Meter) (a2a.Result, error) {
		// The turn lives until the server has delivered it again, the state the control is about.
		awaitState(t, "the turn delivered again", func() bool { return pp.Load().deliveries(t, "duplicate") > 0 })
		return answer("slow")(nil, nil, nil)
	})
	pp.Store(p)
	p.advisory(t, "j3", agent)
	p.nextOf(t, agree)
	if p.deliveries(t, "duplicate") == 0 {
		t.Fatal("the control must show a redelivery, or the test above proves nothing")
	}
}

func TestAMalformedMessageIsTerminatedNotRedelivered(t *testing.T) {
	p := newPod(t, options{consumer: true, ackWait: time.Second}, answer("never"))
	if err := p.nc.Publish(id.DiscussSubject(general, "j4"), []byte("{not json")); err != nil {
		t.Fatal(err)
	}
	awaitSettled(t, p) // a settled message cannot be delivered again
	ci := consumerInfo(t, p)
	if ci.NumRedelivered != 0 || ci.NumAckPending != 0 {
		t.Fatalf("a message that can never be processed must be settled: %+v", ci)
	}
	if p.h.calls.Load() != 0 {
		t.Fatal("no turn for garbage")
	}
}

func TestAMessageForAnotherAgentIsAcknowledgedAtOnce(t *testing.T) {
	p := newPod(t, options{consumer: true, ackWait: time.Second}, answer("never"))
	p.advisory(t, "j5", "someone-else")
	awaitSettled(t, p)
	if ci := consumerInfo(t, p); ci.NumPending != 0 || ci.NumAckPending != 0 || ci.NumRedelivered != 0 {
		t.Fatalf("%+v", ci)
	}
}

func TestOneTurnAtATimeAndTheWaitingMessageIsKeptAlive(t *testing.T) {
	if testing.Short() {
		t.Skip("medium: 4.6s, waits past the redelivery interval")
	}
	gate := make(chan struct{})
	p := newPod(t, options{consumer: true, ackWait: 3 * time.Second, progressSec: 1}, func(ctx context.Context, _ *sdk.Message,
		_ *turn.Meter) (a2a.Result, error) {
		<-gate
		return answer("ok")(nil, nil, nil)
	})
	p.advisory(t, "k1", agent)
	p.nextOf(t, evaluating)
	p.advisory(t, "k2", agent)
	// The behavior under test: the queued message outlives the 3s AckWait. Each of the two messages has
	// been reported as in progress at least four times (one second apart) once ten reports are counted.
	awaitState(t, "progress reported for both messages past the AckWait", func() bool { return p.progressAcks(t) >= 10 })
	if n := p.h.calls.Load(); n != 1 {
		t.Fatalf("concurrency 1 allows one running turn, %d are", n)
	}
	close(gate)
	p.nextOf(t, agree)
	p.nextOf(t, agree)
	// Each message ran once; a copy the server delivered again was dropped (see the progress ack test).
	if n := p.h.calls.Load(); n != 2 {
		t.Fatalf("two messages ran %d turns", n)
	}
	if ci := consumerInfo(t, p); float64(ci.NumRedelivered) > p.deliveries(t, "duplicate") {
		t.Fatalf("a redelivered message was not dropped as a duplicate: %+v", ci)
	}
}

func TestALargeContributionStaysInlineWhole(t *testing.T) {
	big := strings.Repeat("node-row\n", 800) // 7200 bytes
	p := newPod(t, options{}, answer(big))
	p.advisory(t, "l1", agent)
	m := p.nextOf(t, agree)
	if strings.TrimSpace(m.Content) != strings.TrimSpace(big) || strings.Contains(m.Content, "[ARTIFACT") {
		t.Fatalf("the contribution is posted whole, with no marker: %d bytes", len(m.Content))
	}
	if m.Metadata["artifact"] != nil {
		t.Fatalf("nothing is moved to a file: %v", m.Metadata["artifact"])
	}
}

func TestASmallContributionStaysInline(t *testing.T) {
	p := newPod(t, options{}, answer(strings.Repeat("x", 4000)))
	p.advisory(t, "l2", agent)
	m := p.nextOf(t, agree)
	if len(m.Content) != 4000 || m.Metadata["artifact"] != nil {
		t.Fatalf("%d %v", len(m.Content), m.Metadata["artifact"])
	}
}

func TestAContributionOverTheLimitIsCut(t *testing.T) {
	p := newPod(t, options{}, answer(strings.Repeat("y", 30_000)))
	p.advisory(t, "l3", agent)
	m := p.nextOf(t, agree)
	if len(m.Content) != 24_000 || m.Metadata["lastError"] != nil {
		t.Fatalf("%d %v", len(m.Content), m.Metadata)
	}
}

func TestTheTraceContinuesFromTheIncomingMessageThroughTheHarnessToEverySignal(t *testing.T) {
	otel.SetTracerProvider(sdktrace.NewTracerProvider())
	otel.SetTextMapPropagator(propagation.TraceContext{})
	const trace1 = "0af7651916cd43dd8448eb211c80319c"
	p := newPod(t, options{}, answer("traced"))
	hdr := nats.Header{}
	hdr.Set(obs.TraceparentHeader, "00-"+trace1+"-b7ad6b7169203331-01")
	p.sendWith(t, typeAdvisory, "coordinator", "m1", "", map[string]any{"innerCircle": []any{agent}}, hdr)
	for _, typ := range []kbus.DiscussionMessageMessageType{evaluating, agree} {
		m := p.nextOf(t, typ)
		if !strings.Contains(m.Traceparent, trace1) {
			t.Errorf("%s carries traceparent %q, want trace %s", typ, m.Traceparent, trace1)
		}
	}
	p.h.mu.Lock()
	defer p.h.mu.Unlock()
	if sc := trace.SpanContextFromContext(p.h.ctxs[0]); sc.TraceID().String() != trace1 {
		t.Errorf("the harness ran in trace %s, want %s", sc.TraceID(), trace1)
	}
}

func TestTheTraceCanComeFromTheBodyWhenTheHeaderIsAbsent(t *testing.T) {
	otel.SetTracerProvider(sdktrace.NewTracerProvider())
	otel.SetTextMapPropagator(propagation.TraceContext{})
	const trace2 = "1af7651916cd43dd8448eb211c80319d"
	p := newPod(t, options{}, answer("traced"))
	msg := kbus.DiscussionMessage{MessageID: "tb1", ThreadID: "m2", AgentName: coordinatorName, MessageType: typeAdvisory,
		Channel: general, Traceparent: "00-" + trace2 + "-b7ad6b7169203331-01"}
	data, _ := jsonOf(msg)
	if err := p.nc.Publish(id.DiscussSubject(general, "m2"), data); err != nil {
		t.Fatal(err)
	}
	if m := p.nextOf(t, agree); !strings.Contains(m.Traceparent, trace2) {
		t.Errorf("%q", m.Traceparent)
	}
}

func TestPublishedSignalsCarryTheTraceInTheNATSHeaderToo(t *testing.T) {
	otel.SetTracerProvider(sdktrace.NewTracerProvider())
	otel.SetTextMapPropagator(propagation.TraceContext{})
	p := newPod(t, options{}, answer("x"))
	rc := bustest.Connect(t, p.url)
	headers := make(chan string, 8)
	if _, err := rc.Subscribe("kubemoot.discuss.>", func(m *nats.Msg) {
		if strings.Contains(string(m.Data), `"agentName":"`+agent+`"`) {
			headers <- m.Header.Get(obs.TraceparentHeader)
		}
	}); err != nil {
		t.Fatal(err)
	}
	_ = rc.Flush()
	p.advisory(t, "m3", agent)
	select {
	case h := <-headers:
		if !strings.HasPrefix(h, "00-") {
			t.Errorf("header %q", h)
		}
	case <-time.After(waitFor):
		t.Fatal("no signal")
	}
}

func TestLifecycleAnnouncesWakingThenReadyAndKeepsTheHeartbeatFresh(t *testing.T) {
	p := newPod(t, options{}, answer("x"))
	life := make(chan kbus.DiscussionMessage, 4)
	rc := bustest.Connect(t, p.url)
	if _, err := rc.Subscribe("kubemoot.lifecycle.>", func(m *nats.Msg) {
		bustest.Validate(t, "discussion-message.json", m.Data)
		var msg kbus.DiscussionMessage
		_ = json.Unmarshal(m.Data, &msg)
		life <- msg
	}); err != nil {
		t.Fatal(err)
	}
	_ = rc.Flush()
	var isReady atomic.Bool
	l := &bus.Lifecycle{Pub: p.pub, Ready: isReady.Load, NATS: func() bool { return true }, Harness: isReady.Load,
		Poll: 50 * time.Millisecond, Beat: 100 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go l.Run(ctx)
	if m := <-life; m.MessageType != kbus.DiscussionMessageMessageTypeWaking {
		t.Fatalf("first %s", m.MessageType)
	}
	select {
	case m := <-life:
		t.Fatalf("not ready yet, but the agent said %s", m.MessageType)
	case <-time.After(200 * time.Millisecond):
	}
	isReady.Store(true)
	if m := <-life; m.MessageType != kbus.DiscussionMessageMessageTypeReady {
		t.Fatalf("then %s", m.MessageType)
	}
	bustest.Validate(t, "agent-heartbeat.json", heartbeatEntry(t, p))
}

// heartbeatEntry waits for the agent's liveness entry and returns its value.
func heartbeatEntry(t *testing.T, p *pod) []byte {
	t.Helper()
	deadline := time.Now().Add(waitFor)
	for time.Now().Before(deadline) {
		if kv, err := p.js.KeyValue(id.StateBucket()); err == nil {
			if entry, err := kv.Get(id.HeartbeatKey()); err == nil {
				return entry.Value()
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("no heartbeat entry")
	return nil
}
