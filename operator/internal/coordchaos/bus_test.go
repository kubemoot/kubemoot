/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package coordchaos

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/operator/pkg/natsconn/natstest"
)

// startNATS runs an in-process NATS server with JetStream on a port it picks itself and
// returns its URL. A port found free and handed to a separate process can be taken by
// another test binary before the server binds it, and the test then reads that binary's
// streams.
func startNATS(t *testing.T) string {
	t.Helper()
	return natstest.Start(t, natstest.Options{JetStream: true}).URL
}

func provision(t *testing.T, url string) (jetstream.JetStream, *nats.Conn) {
	t.Helper()
	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for name, subj := range map[string]string{streamCoordinator: "kubemoot.coordinator.>", streamDiscuss: "kubemoot.discuss.>"} {
		if _, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: name, Subjects: []string{subj}}); err != nil {
			t.Fatal(err)
		}
	}
	kv, err := js.CreateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: defaultLeaseBucket})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := kv.Put(ctx, "hello.hello.thread-1", []byte("hello-coordinator-abc")); err != nil {
		t.Fatal(err)
	}
	return js, nc
}

func publish(t *testing.T, js jetstream.JetStream, subject, body string) {
	t.Helper()
	if _, err := js.Publish(context.Background(), subject, []byte(body)); err != nil {
		t.Fatal(err)
	}
}

func TestNATSBusReadsBothStreamsAndCatchesUp(t *testing.T) {
	url := startNATS(t)
	js, _ := provision(t, url)
	since := time.Now().Add(-time.Minute)
	publish(t, js, "kubemoot.coordinator.hello.hello.thread-1",
		`{"v":1,"eventId":"thread-1/opened","type":"thread_opened","threadId":"thread-1","round":0,"data":{"conversationId":"c1","unknownField":1}}`)
	publish(t, js, "kubemoot.coordinator.hello.hello.thread-1",
		`{"v":1,"eventId":"thread-1/0/closed","type":"thread_closed","threadId":"thread-1","round":0,"data":{"reason":"synthesized"}}`)
	publish(t, js, "kubemoot.coordinator.other.crew.thread-9", `{"type":"thread_opened","threadId":"thread-9"}`)
	publish(t, js, "kubemoot.discuss.hello.hello.general.thread-1",
		`{"messageId":"m1","threadId":"thread-1","agentName":"c","messageType":"thread_start","metadata":{"conversationId":"c1"}}`)
	publish(t, js, "kubemoot.discuss.hello.hello.general.thread-1",
		`{"messageId":"m2","threadId":"thread-1","agentName":"c","messageType":"synthesis","content":"Paris"}`)
	publish(t, js, "kubemoot.discuss.hello.hello.general.thread-1", `not json`)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	bus, err := DialBus(ctx, url, "hello", "hello", since)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	if err := bus.CatchUp(ctx); err != nil {
		t.Fatal(err)
	}
	ev, msgs := bus.Store().Counts()
	if ev != 2 || msgs != 2 {
		t.Fatalf("store holds %d events and %d messages, want 2 and 2", ev, msgs)
	}
	if ids := bus.Store().ThreadsFor("c1"); len(ids) != 1 || ids[0] != "thread-1" {
		t.Fatalf("threads for c1: %v", ids)
	}
	th := bus.Store().Thread("thread-1")
	if !th.Closed() || th.MsgCount(MsgSynthesis) != 1 {
		t.Fatalf("thread: %+v", th)
	}
}

func TestNATSBusSeesLaterWritesAfterCatchUp(t *testing.T) {
	url := startNATS(t)
	js, _ := provision(t, url)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	bus, err := DialBus(ctx, url, "hello", "hello", time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	if err := bus.CatchUp(ctx); err != nil {
		t.Fatal(err)
	}
	publish(t, js, "kubemoot.coordinator.hello.hello.thread-2",
		`{"v":1,"eventId":"thread-2/opened","type":"thread_opened","threadId":"thread-2","data":{"conversationId":"c2"}}`)
	if err := bus.CatchUp(ctx); err != nil {
		t.Fatal(err)
	}
	if !bus.Store().Thread("thread-2").Has(EvThreadOpened) {
		t.Fatal("a write made after the first catch-up was not read by the next one")
	}
}

func TestNATSBusWithAZeroStartReadsOnlyWhatIsWrittenAfterwards(t *testing.T) {
	url := startNATS(t)
	js, _ := provision(t, url)
	publish(t, js, "kubemoot.coordinator.hello.hello.old-thread",
		`{"v":1,"eventId":"old/opened","type":"thread_opened","threadId":"old-thread","data":{"conversationId":"old"}}`)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	bus, err := DialBus(ctx, url, "hello", "hello", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	publish(t, js, "kubemoot.coordinator.hello.hello.new-thread",
		`{"v":1,"eventId":"new/opened","type":"thread_opened","threadId":"new-thread","data":{"conversationId":"new"}}`)
	if err := bus.CatchUp(ctx); err != nil {
		t.Fatal(err)
	}
	if bus.Store().Thread("old-thread").Has(EvThreadOpened) {
		t.Fatal("read an event written before the consumers started")
	}
	if !bus.Store().Thread("new-thread").Has(EvThreadOpened) {
		t.Fatal("missed an event written after the consumers started")
	}
}

func TestNATSBusLeaseHolder(t *testing.T) {
	url := startNATS(t)
	provision(t, url)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	bus, err := DialBus(ctx, url, "hello", "hello", time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	if got, err := bus.LeaseHolder(ctx, "thread-1"); err != nil || got != "hello-coordinator-abc" {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := bus.LeaseHolder(ctx, "no-such-thread"); err == nil {
		t.Fatal("a missing lease key returned no error")
	}
}

// A write acknowledged just before CatchUp must be read when it returns: the consumer's own
// pending count lags a publish, so only the stream's last message says what is left.
func TestNATSBusCatchUpCoversEveryWriteMadeJustBefore(t *testing.T) {
	url := startNATS(t)
	js, _ := provision(t, url)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	bus, err := DialBus(ctx, url, "hello", "hello", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	for i := 1; i <= 100; i++ {
		publish(t, js, "kubemoot.coordinator.hello.hello.thread-n",
			fmt.Sprintf(`{"v":1,"eventId":"thread-n/%d","type":"thread_opened","threadId":"thread-n","data":{"conversationId":"cn"}}`, i))
		if err := bus.CatchUp(ctx); err != nil {
			t.Fatal(err)
		}
		if events, _ := bus.Store().Counts(); events != i {
			t.Fatalf("after write %d the store holds %d events", i, events)
		}
	}
}

// With no start time the bus reads only what is written after it starts: a write that was already in
// the stream is not waited for, so CatchUp returns at once, and the store holds only the later one.
func TestNATSBusWithoutStartTimeWaitsOnlyForWritesAfterItStarted(t *testing.T) {
	url := startNATS(t)
	js, _ := provision(t, url)
	const subject = "kubemoot.coordinator.hello.hello.thread-p"
	publish(t, js, subject, `{"v":1,"eventId":"thread-p/1","type":"thread_opened","threadId":"thread-p"}`)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	bus, err := DialBus(ctx, url, "hello", "hello", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	if err := bus.CatchUp(ctx); err != nil {
		t.Fatal(err)
	}
	if events, _ := bus.Store().Counts(); events != 0 {
		t.Fatalf("a write made before the bus started was read: %d events", events)
	}
	publish(t, js, subject, `{"v":1,"eventId":"thread-p/2","type":"thread_opened","threadId":"thread-p"}`)
	if err := bus.CatchUp(ctx); err != nil {
		t.Fatal(err)
	}
	if events, _ := bus.Store().Counts(); events != 1 {
		t.Fatalf("want the one write made after the start, the store holds %d events", events)
	}
}
