package api

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
)

// fetchOne reads the one message of a stream through a consumer of that stream, as the gateway reads
// its own: the message carries the acknowledgement reply of the stream it came from.
func fetchOne(t *testing.T, js jetstream.JetStream, stream string) jetstream.Msg {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := js.CreateConsumer(ctx, stream, jetstream.ConsumerConfig{AckPolicy: jetstream.AckNonePolicy})
	if err != nil {
		t.Fatal(err)
	}
	batch, err := c.Fetch(1, jetstream.FetchMaxWait(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	for m := range batch.Messages() {
		return m
	}
	t.Fatalf("%s holds no message", stream)
	return nil
}

// sequence is a messages iterator that returns what it was given, then stops.
type sequence struct{ msgs []jetstream.Msg }

func (s *sequence) Next(...jetstream.NextOpt) (jetstream.Msg, error) {
	if len(s.msgs) == 0 {
		return nil, jetstream.ErrMsgIteratorClosed
	}
	m := s.msgs[0]
	s.msgs = s.msgs[1:]
	return m, nil
}
func (s *sequence) Stop()  {}
func (s *sequence) Drain() {}

// A consumer another crew made on its own stream can deliver into a subject this gateway listens on;
// what it delivers names the other stream in its acknowledgement reply. The gateway reads only
// messages that name the crew's own stream.
func TestAMessageFromAnotherCrewsStreamIsDroppedAndTheCrewsOwnIsKept(t *testing.T) {
	_, js := jetStreamServer(t)
	publishDiscuss(t, js, startOf("t1"))
	publishOn(t, js, "kubemoot.discuss.ns.other.broadcast.t9", startOf("t9"))
	own := fetchOne(t, js, testScope.DiscussStream())
	foreign := fetchOne(t, js, crewscope.Scope{Crew: "other"}.DiscussStream())
	if !fromOwnStream(own, testScope.DiscussStream()) {
		t.Fatal("a message from the crew's own stream was dropped")
	}
	if fromOwnStream(foreign, testScope.DiscussStream()) {
		t.Fatal("a message another crew's stream delivered was accepted")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var got []jetstream.Msg
	for m := range startMessagePump(ctx, &sequence{msgs: []jetstream.Msg{foreign, own, foreign}}, testScope.DiscussStream()) {
		got = append(got, m)
	}
	if len(got) != 1 || got[0].Subject() != own.Subject() {
		t.Fatalf("the pump passed %d messages, want only the crew's own", len(got))
	}
}

func TestAReadOfTheCrewsStreamPassesItsOwnMessagesThrough(t *testing.T) {
	_, js := jetStreamServer(t)
	publishDiscuss(t, js, startOf("t1"))
	publishOn(t, js, "kubemoot.discuss.ns.other.broadcast.t9", startOf("t9"))
	seen := 0
	err := readStreamSubject(context.Background(), js, testScope.DiscussStream(), testScope.DiscussFilter(), func(jetstream.Msg) { seen++ })
	if err != nil || seen != 1 {
		t.Fatalf("seen %d, err %v: the read of a stream sees that stream's messages only", seen, err)
	}
}

func TestAnUnreadableReplyIsNotTheCrewsOwn(t *testing.T) {
	for _, reply := range []string{"", "_INBOX.x", "$JS.ACK.KUBEMOOT_DISCUSS_pilot", "$JS.ACK.KUBEMOOT_DISCUSS_other.c.1.1.1.1.0"} {
		if fromOwnStream(replyOnly{reply: reply}, testScope.DiscussStream()) {
			t.Errorf("reply %q was accepted", reply)
		}
	}
}

// replyOnly is a message that has nothing but a reply.
type replyOnly struct {
	jetstream.Msg
	reply string
}

func (r replyOnly) Reply() string   { return r.reply }
func (r replyOnly) Subject() string { return "kubemoot.discuss.ns.pilot.broadcast.t" }
