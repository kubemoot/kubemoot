/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package nats

import (
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/internal/retention"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn/natstest"
)

// startServer runs a throwaway in-process NATS server with JetStream and returns its URL.
func startServer(t *testing.T) string {
	t.Helper()
	// In process, on a port the server picks itself: a port found free and handed to a
	// separate process can be taken by another test binary before the server binds it.
	return natstest.Start(t, natstest.Options{JetStream: true}).URL
}

func TestKVEntriesListsOnlyThePrefixWithItsWriteTime(t *testing.T) {
	p, entries := listConversationEntries(t)
	defer p.Close()
	checkLiveEntries(t, entries)
	if got, err := p.KVEntries("no_such_bucket", "x."); err != nil || got != nil {
		t.Errorf("a missing bucket lists nothing, got %v %v", got, err)
	}
}

func listConversationEntries(t *testing.T) (*Publisher, []retention.KVEntry) {
	t.Helper()
	url := startServer(t)
	p := NewPublisher(url)
	for _, k := range []string{"conv.ns.a.1", "conv.ns.a.2", "conv.ns.b.1", "conv.ns.ab.1"} {
		if err := p.PutKVValue("kubemoot_conversations", k, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.DeleteKVKey("kubemoot_conversations", "conv.ns.a.2"); err != nil {
		t.Fatal(err)
	}
	entries, err := p.KVEntries("kubemoot_conversations", "conv.ns.a.")
	if err != nil {
		t.Fatal(err)
	}
	return p, entries
}

func checkLiveEntries(t *testing.T, entries []retention.KVEntry) {
	t.Helper()
	if len(entries) != 1 || entries[0].Key != "conv.ns.a.1" {
		t.Fatalf("want only the live key conv.ns.a.1, got %+v", entries)
	}
	if time.Since(entries[0].Written) > time.Minute || entries[0].Written.IsZero() {
		t.Errorf("write time not read: %v", entries[0].Written)
	}
}

func TestPurgeStreamBeforeRemovesOnlyOldMessagesOfTheSubject(t *testing.T) {
	url := startServer(t)
	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, _ := nc.JetStream()
	if _, err := js.AddStream(&nats.StreamConfig{Name: "KUBEMOOT_DISCUSS", Subjects: []string{"kubemoot.discuss.>"}}); err != nil {
		t.Fatal(err)
	}
	pub := func(subject string, n int) (last uint64) {
		for i := 0; i < n; i++ {
			ack, err := js.Publish(subject, []byte("m"))
			if err != nil {
				t.Fatal(err)
			}
			last = ack.Sequence
		}
		return last
	}
	mine, other := "kubemoot.discuss.ns.a.general.t1", "kubemoot.discuss.ns.b.general.t1"
	pub(mine, 3)
	pub(other, 2)
	// The cutoff sits just before the time the server stored the first newer message: the
	// old ones are before it and the new ones after it, whatever the pace of the machine.
	// Publishes are acknowledged one after another, so the old ones are microseconds older.
	first := pub(mine, 1)
	stored, err := js.GetMsg("KUBEMOOT_DISCUSS", first)
	if err != nil {
		t.Fatal(err)
	}
	cutoff := stored.Time.Add(-time.Nanosecond)
	pub(mine, 1)

	p := NewPublisher(url)
	defer p.Close()
	n, err := p.PurgeStreamBefore("KUBEMOOT_DISCUSS", "kubemoot.discuss.ns.a.>", cutoff)
	if err != nil || n != 3 {
		t.Fatalf("want 3 removed, got %d %v", n, err)
	}
	for subject, want := range map[string]int{"kubemoot.discuss.ns.a.>": 2, "kubemoot.discuss.ns.b.>": 2} {
		if got, _, _ := subjectCount(js, "KUBEMOOT_DISCUSS", subject); got != want {
			t.Errorf("%s holds %d, want %d", subject, got, want)
		}
	}
	checkPurgeEverythingOlder(t, p, js)
}

// checkPurgeEverythingOlder removes all of the crew's messages, leaving the others, and
// treats a missing stream as empty.
func checkPurgeEverythingOlder(t *testing.T, p *Publisher, js nats.JetStreamContext) {
	t.Helper()
	n, err := p.PurgeStreamBefore("KUBEMOOT_DISCUSS", "kubemoot.discuss.ns.a.>", time.Now().Add(time.Hour))
	if err != nil || n != 2 {
		t.Fatalf("want the last 2 removed, got %d %v", n, err)
	}
	if got, _, _ := subjectCount(js, "KUBEMOOT_DISCUSS", "kubemoot.discuss.ns.b.>"); got != 2 {
		t.Errorf("the other crew lost messages: %d", got)
	}
	if n, err := p.PurgeStreamBefore("NO_SUCH_STREAM", "x.>", time.Now()); n != 0 || err != nil {
		t.Errorf("a missing stream removes nothing, got %d %v", n, err)
	}
}
