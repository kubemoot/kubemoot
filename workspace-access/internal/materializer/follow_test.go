package materializer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/workspace-access/internal/artifact"
)

const noticeSubject = "kubemoot.artifacts.team.alpha"

func natsServer(t *testing.T) *nats.Conn {
	t.Helper()
	s, err := server.NewServer(&server.Options{Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(10 * time.Second) {
		t.Fatal("no nats server")
	}
	t.Cleanup(func() { s.Shutdown(); s.WaitForShutdown() })
	nc, err := nats.Connect(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	return nc
}

func notice(t *testing.T, key string) []byte {
	t.Helper()
	b, err := artifact.Marshal(artifact.Reference{Key: key})
	if err != nil {
		t.Fatal(err)
	}
	return []byte(b)
}

func materialized(base, key string) bool {
	_, err := os.Stat(filepath.Join(base, filepath.FromSlash(key)))
	return err == nil
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("never happened: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// aimForeignConsumer makes the forgery: crew bravo's stream holds a message, and a consumer of that stream
// delivers it to subject, which a component of another crew listens on. It returns when the server has
// delivered it.
func aimForeignConsumer(t *testing.T, nc *nats.Conn, subject string, body []byte) {
	t.Helper()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = js.AddStream(&nats.StreamConfig{Name: "KUBEMOOT_DISCUSS_bravo", Subjects: []string{"kubemoot.discuss.team.bravo.>"}}); err != nil {
		t.Fatal(err)
	}
	if _, err = js.Publish("kubemoot.discuss.team.bravo.general.t1", body); err != nil {
		t.Fatal(err)
	}
	ci, err := js.AddConsumer("KUBEMOOT_DISCUSS_bravo", &nats.ConsumerConfig{DeliverSubject: subject,
		AckPolicy: nats.AckNonePolicy, DeliverPolicy: nats.DeliverAllPolicy, InactiveThreshold: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the forged message is delivered", func() bool {
		info, err := js.ConsumerInfo("KUBEMOOT_DISCUSS_bravo", ci.Name)
		return err == nil && info.Delivered.Consumer >= 1
	})
}

// Another crew's consumer, on its own stream, can be aimed at a subject this component listens on.
// What it delivers carries the ack reply of the other stream; nothing of it may be materialized.
func TestANoticeDeliveredByAnotherStreamsConsumerIsDropped(t *testing.T) {
	nc := natsServer(t)
	base := t.TempDir()
	const good, forged = "team/alpha/t1/scout/tool-1", "team/alpha/t1/ranger/forged-1"
	m := &Materializer{BaseDir: base, Store: &fakeStore{objects: map[string]string{good: "ok", forged: "bad"}}}
	if _, err := m.Follow(context.Background(), nc, noticeSubject+".>"); err != nil {
		t.Fatal(err)
	}
	// A push consumer delivers only to a subject with an exact subscriber (a wildcard one does not
	// count as its interest), so another listener on the exact subject stands for any component that has
	// one; the wildcard subscription of Follow then receives the delivery too.
	if _, err := nc.Subscribe(noticeSubject+".t1", func(*nats.Msg) {}); err != nil {
		t.Fatal(err)
	}
	if err := nc.Flush(); err != nil {
		t.Fatal(err)
	}
	aimForeignConsumer(t, nc, noticeSubject+".t1", notice(t, forged))
	// A real notice sent afterwards is the barrier.
	if err := nc.Publish(noticeSubject+".t1", notice(t, good)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the real notice is materialized", func() bool { return materialized(base, good) })
	if materialized(base, forged) {
		t.Fatal("the forged notice was materialized")
	}
}

func TestANoticeWithAnAckReplyIsDroppedAndOthersAreIgnoredQuietly(t *testing.T) {
	base := t.TempDir()
	m := &Materializer{BaseDir: base, Store: &fakeStore{objects: map[string]string{testKey: "x"}}}
	h := m.Handle(context.Background())
	h(&nats.Msg{Subject: noticeSubject, Reply: "$JS.ACK.S.C.1.1.1.1.0", Data: notice(t, testKey)})
	if materialized(base, testKey) {
		t.Fatal("a notice with an ack reply must be dropped")
	}
	h(&nats.Msg{Subject: noticeSubject, Data: []byte("not json")})
	h(&nats.Msg{Subject: noticeSubject, Data: []byte(`{"artifact":{"key":"../../etc/x"}}`)})
	h(&nats.Msg{Subject: noticeSubject, Data: notice(t, testKey)})
	if !materialized(base, testKey) {
		t.Fatal("a plain notice must be materialized")
	}
}
