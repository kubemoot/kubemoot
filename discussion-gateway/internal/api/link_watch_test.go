package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func TestLinkOutageIsLostOnlyAfterTheBoundOfAnUnbrokenOutage(t *testing.T) {
	var o linkOutage
	t0 := time.Unix(1000, 0)
	bound := 10 * time.Second
	steps := []struct {
		at   time.Duration
		up   bool
		lost bool
	}{
		{0, true, false},
		{1 * time.Second, false, false},
		{9 * time.Second, false, false},
		{9500 * time.Millisecond, true, false}, // back: the outage ends
		{10 * time.Second, false, false},       // a new outage starts here
		{19 * time.Second, false, false},
		{20 * time.Second, false, true},
		{21 * time.Second, false, true},
	}
	for _, s := range steps {
		if got := o.lost(s.up, t0.Add(s.at), bound); got != s.lost {
			t.Fatalf("at %v up=%v: lost = %v, want %v", s.at, s.up, got, s.lost)
		}
	}
}

func TestWatchLinkFiresWhenTheConnectionIsGoneAndStaysQuietWhileItIsUp(t *testing.T) {
	nc, js := jetStreamServer(t)

	lost := watchLink(context.Background(), js, 300*time.Millisecond)
	select {
	case <-lost:
		t.Fatal("link reported lost while connected")
	case <-time.After(5 * linkPoll):
	}
	nc.Close()
	select {
	case <-lost:
	case <-time.After(10 * time.Second):
		t.Fatal("link not reported lost after the connection closed")
	}
}

// downLink is a JetStream whose connection reports as down while the consumers it creates
// still work, so a follower sees a lost link and nothing else.
type downLink struct {
	jetstream.JetStream
	conn *nats.Conn
}

func (d downLink) Conn() *nats.Conn { return d.conn }

func TestProcessMessagesReturnsNATSLostWhenTheLinkWatchFires(t *testing.T) {
	lost := make(chan struct{})
	close(lost)
	f := follower{tf: &threadFinder{conversationID: "c"}, dedup: newMessageDeduper(),
		activity: newActivityReporter(unknownLiveness{}), lost: lost}
	err := processMessages(context.Background(), make(chan jetstream.Msg), f, func(SSEEvent) {})
	if !errors.Is(err, errNATSLost) {
		t.Fatalf("err = %v, want errNATSLost", err)
	}
}

func TestNewsFollowerReturnsNATSLostWhenTheLinkStaysDown(t *testing.T) {
	oldBound := resumeBound
	resumeBound = 200 * time.Millisecond
	t.Cleanup(func() { resumeBound = oldBound })
	nc, js := jetStreamServer(t)
	dead, err := nats.Connect(nc.URL())
	if err != nil {
		t.Fatal(err)
	}
	dead.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	scope := pilotScope()
	cfg := eventsConsumerConfig(scope, 0)
	consumer, err := js.CreateOrUpdateConsumer(ctx, streamName, cfg)
	if err != nil {
		t.Fatal(err)
	}
	f := &newsFollower{js: downLink{JetStream: js, conn: dead}, scope: scope, who: everyConversation,
		threads: newThreadIndex(), seen: newMessageDeduper().bounded(maxSeenMessages)}
	err = f.follow(ctx, consumer, func(string, bus.ConversationEvent) {})
	if !errors.Is(err, errNATSLost) {
		t.Fatalf("err = %v, want errNATSLost", err)
	}
}
