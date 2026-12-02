/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package nats

import (
	"context"
	"testing"

	"github.com/nats-io/nats.go"
)

func TestAPoolGivesOnePublisherPerAccountAndNoneWithoutAServer(t *testing.T) {
	p := NewPool("nats://x:4222", func(string) []nats.Option { return nil })
	first := p.In("a")
	if p.In("a") != first || first == p.In("b") || p.Cluster() == first {
		t.Error("one publisher per account, and the cluster account is its own")
	}
	if !p.Configured() {
		t.Error("a pool with a url is configured")
	}
	empty := NewPool("", nil)
	t.Setenv("NATS_URL", "")
	if NewPool("", nil).Configured() || empty.Configured() {
		t.Error("a pool with no server is a no-op")
	}
	var nilPool *Pool
	if nilPool.Configured() || nilPool.In("a") != nil {
		t.Error("a nil pool holds nothing")
	}
	if err := nilPool.RemoveCrewAssets(context.Background(), "a", "b"); err != nil {
		t.Errorf("no server, nothing to remove: %v", err)
	}
	nilPool.Close()
}

func TestASinglePoolIsOnePublisherForEveryAccount(t *testing.T) {
	pub := NewPublisher("")
	p := NewSinglePool(pub)
	if p.In("a") != pub || p.Cluster() != pub {
		t.Error("every account is the one publisher")
	}
}

// A plain subscription drops a message that carries a JetStream acknowledgement reply: some consumer
// was aimed at it. A push subscription drops a delivery that does not come from its own stream.
func TestTheProvenanceChecksDropForgedMessages(t *testing.T) {
	var got []string
	record := func(m *nats.Msg) { got = append(got, string(m.Data)) }
	core := dropForged("kubemoot.chat.ns.agent", record)
	core(&nats.Msg{Data: []byte("plain"), Reply: "_INBOX.x.y"})
	core(&nats.Msg{Data: []byte("forged"), Reply: "$JS.ACK.KUBEMOOT_DISCUSS_other.c.1.1.1.1.0"})
	push := dropForgedDelivery("KUBEMOOT_DISCUSS_mine", record)
	push(&nats.Msg{Data: []byte("own"), Reply: "$JS.ACK.KUBEMOOT_DISCUSS_mine.durable.1.1.1.1.0"})
	push(&nats.Msg{Data: []byte("other"), Reply: "$JS.ACK.KUBEMOOT_DISCUSS_other.c.1.1.1.1.0"})
	push(&nats.Msg{Data: []byte("not an ack"), Reply: "_INBOX.x.y"})
	if len(got) != 2 || got[0] != "plain" || got[1] != "own" {
		t.Errorf("accepted %v, want plain and own only", got)
	}
}
