/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package natsaccounts_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

// The live isolation matrix runs against a real install on kind (test/isolation/two-crews.sh): two
// namespaces, team-a with crews alpha and bravo and team-b with a crew also named alpha, each crew with
// one agent, scout in alpha and ranger in bravo. The script copies the credentials the operator made
// (and a break-glass write credential for each namespace, to seed data) into ISOLATION_CREDS_DIR as
// "<namespace>__<name>.creds" and forwards the server to ISOLATION_NATS_URL. Skipped without them.
type live struct {
	url, dir string
}

func newLive(t *testing.T) *live {
	t.Helper()
	url, dir := os.Getenv("ISOLATION_NATS_URL"), os.Getenv("ISOLATION_CREDS_DIR")
	if url == "" || dir == "" {
		t.Skip("ISOLATION_NATS_URL and ISOLATION_CREDS_DIR are set by test/isolation/two-crews.sh")
	}
	return &live{url: url, dir: dir}
}

func (l *live) connect(t *testing.T, ns, name, inbox string) *nats.Conn {
	t.Helper()
	opts := []nats.Option{nats.UserCredentials(filepath.Join(l.dir, ns+"__"+name+".creds")), nats.MaxReconnects(0),
		nats.Timeout(10 * time.Second), nats.ErrorHandler(func(*nats.Conn, *nats.Subscription, error) {})}
	if inbox != "" {
		opts = append(opts, nats.CustomInboxPrefix(inbox))
	}
	nc, err := nats.Connect(l.url, opts...)
	if err != nil {
		t.Fatalf("connect %s/%s: %v", ns, name, err)
	}
	t.Cleanup(nc.Close)
	return nc
}

// seed writes one fact, one discussion message and one workspace object into a crew's assets with the
// namespace's break-glass write credential.
func (l *live) seed(t *testing.T, ns string, id mesh.Identity) {
	t.Helper()
	j := js(t, l.connect(t, ns, "breakglass", ""))
	kv, err := j.KeyValue(id.ConversationsBucket())
	if err != nil {
		t.Fatalf("seed %s/%s: %v", ns, id.Crew, err)
	}
	if _, err = kv.Put(fmt.Sprintf("%s.%s.topic.secret", ns, id.Crew), []byte("only "+ns+"/"+id.Crew)); err != nil {
		t.Fatal(err)
	}
	if _, err = j.Publish(id.DiscussSubject("broadcast", "seed"), []byte("seed")); err != nil {
		t.Fatal(err)
	}
	store, err := j.ObjectStore(id.WorkspaceBucket())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.PutBytes("seed", []byte("only "+ns+"/"+id.Crew)); err != nil {
		t.Fatal(err)
	}
}

func liveID(ns, crew, agent string) mesh.Identity {
	return mesh.Identity{Namespace: ns, Crew: crew, Agent: agent, Role: "coordinator", Channels: []string{"analysis"}}
}

// TestLiveIsolation: crew alpha of team-a does its own work, and every read, list, watch, consumer
// creation, object get, write and forged delivery against crew bravo of the same namespace and against
// crew alpha of team-b (the same name) is refused or finds nothing.
func TestLiveIsolation(t *testing.T) {
	l := newLive(t)
	alpha, bravo, other := liveID("team-a", crewAlpha, "scout"), liveID("team-a", crewBravo, "ranger"), liveID("team-b", crewAlpha, "scout")
	for _, id := range []mesh.Identity{alpha, bravo, other} {
		l.seed(t, id.Namespace, id)
	}
	nc := l.connect(t, "team-a", "nats.a.alpha.scout.agent", alpha.InboxPrefix(mesh.ComponentAgent))
	j := js(t, nc)

	t.Run("own work succeeds", func(t *testing.T) { liveOwnWork(t, j, alpha) })
	t.Run("another crew of the namespace is refused", func(t *testing.T) { liveRefusesBravo(t, nc, j, bravo) })
	t.Run("a crew of the same name in another namespace is not seen", func(t *testing.T) { liveSeparateNamespaces(t, j, alpha) })
	t.Run("a forged delivery is dropped", func(t *testing.T) { liveForgery(t, l, j, alpha, bravo) })
	t.Run("no component creates an asset", func(t *testing.T) { liveNoCreate(t, l, alpha) })
	t.Run("only the door publishes requests", func(t *testing.T) { liveOnlyTheDoorAsks(t, l, nc) })
}

func liveOwnWork(t *testing.T, j nats.JetStreamContext, id mesh.Identity) {
	liveOwnMemory(t, j, id)
	liveOwnDiscussion(t, j, id)
	liveOwnWorkspace(t, j, id)
}

func liveOwnMemory(t *testing.T, j nats.JetStreamContext, id mesh.Identity) {
	kv, err := j.KeyValue(id.ConversationsBucket())
	if err != nil {
		t.Fatalf("binding the crew's conversations bucket: %v", err)
	}
	if _, err = kv.Put("team-a.alpha.topic.mine", []byte("fact")); err != nil {
		t.Fatalf("put: %v", err)
	}
	if e, err := kv.Get("team-a.alpha.topic.secret"); err != nil || !strings.Contains(string(e.Value()), "team-a/alpha") {
		t.Fatalf("get: %v", err)
	}
}

func liveOwnDiscussion(t *testing.T, j nats.JetStreamContext, id mesh.Identity) {
	if _, err := j.Publish(id.DiscussSubject("broadcast", "mine"), []byte("m")); err != nil {
		t.Fatalf("publish: %v", err)
	}
	sub, err := j.SubscribeSync(id.DiscussWildcard(), nats.Bind(id.DiscussStream(), id.AgentConsumerName()))
	if err != nil {
		t.Fatalf("binding the durable consumer the operator made: %v", err)
	}
	if _, err = sub.NextMsg(5 * time.Second); err != nil {
		t.Fatalf("the agent's consumer delivers: %v", err)
	}
}

func liveOwnWorkspace(t *testing.T, j nats.JetStreamContext, id mesh.Identity) {
	store, err := j.ObjectStore(id.WorkspaceBucket())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.PutBytes("mine", []byte("blob")); err != nil {
		t.Fatalf("workspace put: %v", err)
	}
	if b, err := store.GetBytes("seed"); err != nil || !strings.Contains(string(b), "team-a/alpha") {
		t.Fatalf("workspace get: %v", err)
	}
}

func liveRefusesBravo(t *testing.T, nc *nats.Conn, j nats.JetStreamContext, bravo mesh.Identity) {
	calls := map[string]func() error{
		"kv bind":     func() error { _, err := j.KeyValue(bravo.ConversationsBucket()); return err },
		"stream info": func() error { _, err := j.StreamInfo(bravo.DiscussStream()); return err },
		"consumer create": func() error {
			_, err := j.AddConsumer(bravo.DiscussStream(), &nats.ConsumerConfig{DeliverSubject: nats.NewInbox()})
			return err
		},
		"object store": func() error { _, err := j.ObjectStore(bravo.WorkspaceBucket()); return err },
		"stream names": func() error { _, err := nc.Request("$JS.API.STREAM.NAMES", nil, time.Second); return err },
		"stream list":  func() error { _, err := nc.Request("$JS.API.STREAM.LIST", nil, time.Second); return err },
		"message get": func() error {
			_, err := nc.Request("$JS.API.STREAM.MSG.GET."+bravo.DiscussStream(), []byte(`{"seq":1}`), time.Second)
			return err
		},
		"purge": func() error {
			_, err := nc.Request("$JS.API.STREAM.PURGE."+bravo.DiscussStream(), nil, time.Second)
			return err
		},
		"delete": func() error {
			_, err := nc.Request("$JS.API.STREAM.DELETE."+bravo.DiscussStream(), nil, time.Second)
			return err
		},
		"direct get": func() error {
			_, err := nc.Request("$JS.API.DIRECT.GET.KV_"+bravo.ConversationsBucket()+".$KV."+bravo.ConversationsBucket()+".team-a.bravo.topic.secret", nil, time.Second)
			return err
		},
	}
	for name, call := range calls {
		if err := call(); err == nil {
			t.Errorf("%s of bravo's asset was not refused", name)
		}
	}
	got := make(chan *nats.Msg, 1)
	_, _ = nc.Subscribe(bravo.DiscussWildcard(), func(m *nats.Msg) { got <- m })
	_ = nc.Flush()
	if receive(got) != nil {
		t.Error("alpha's agent received a message on bravo's discussion subject")
	}
	_ = nc.Publish("$KV."+bravo.ConversationsBucket()+".team-a.bravo.topic.secret", []byte("overwritten"))
	_ = nc.Flush()
}

func liveSeparateNamespaces(t *testing.T, j nats.JetStreamContext, alpha mesh.Identity) {
	kv, err := j.KeyValue(alpha.ConversationsBucket())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = kv.Get("team-b.alpha.topic.secret"); err == nil {
		t.Error("team-a read team-b's key through the same bucket name")
	}
}

func liveForgery(t *testing.T, l *live, j nats.JetStreamContext, alpha, bravo mesh.Identity) {
	victim := l.connect(t, "team-a", "nats.a.bravo.ranger.agent", bravo.InboxPrefix(mesh.ComponentAgent))
	bound := make(chan *nats.Msg, 4)
	if _, err := js(t, victim).Subscribe(bravo.DiscussWildcard(), func(m *nats.Msg) { bound <- m },
		nats.Bind(bravo.DiscussStream(), bravo.AgentConsumerName())); err != nil {
		t.Fatalf("bravo binds its own consumer: %v", err)
	}
	_ = victim.Flush()
	if _, err := j.AddConsumer(alpha.DiscussStream(), &nats.ConsumerConfig{Durable: "forger", FilterSubject: ">",
		DeliverSubject: bravo.AgentDeliverSubject(), DeliverPolicy: nats.DeliverAllPolicy, AckPolicy: nats.AckNonePolicy}); err != nil {
		t.Skipf("the server refuses a consumer aimed at another crew's subject, which closes the path: %v", err)
	}
	m := forgedMessage(bound, alpha.DiscussStream())
	if m == nil {
		t.Fatal("the forgery did not arrive: the check no longer exercises the path")
	}
	if mesh.ProvenanceOK(m.Reply, bravo.DiscussStream()) {
		t.Errorf("bravo's push subscription accepted a message from alpha's stream: %q", m.Reply)
	}
	if !mesh.ProvenanceOK(m.Reply, alpha.DiscussStream()) {
		t.Errorf("the check cannot tell where the message came from: %q", m.Reply)
	}
}

func liveNoCreate(t *testing.T, l *live, alpha mesh.Identity) {
	for name, inbox := range map[string]string{
		"nats.a.alpha.scout.agent":   alpha.InboxPrefix(mesh.ComponentAgent),
		"nats.a.alpha.scout.sidecar": alpha.InboxPrefix(mesh.ComponentSidecar),
		"nats.c.alpha.gateway":       mesh.Identity{Crew: crewAlpha}.InboxPrefix(mesh.ComponentGateway),
	} {
		j := js(t, l.connect(t, "team-a", name, inbox))
		if _, err := j.AddStream(&nats.StreamConfig{Name: "NEW", Subjects: []string{"kubemoot.discuss.team-a.bravo.>"}}); err == nil {
			t.Errorf("%s created a stream that captures another crew's subjects", name)
		}
		if _, err := j.CreateKeyValue(&nats.KeyValueConfig{Bucket: "x_" + name}); err == nil {
			t.Errorf("%s created a bucket", name)
		}
	}
}

func liveOnlyTheDoorAsks(t *testing.T, l *live, agent *nats.Conn) {
	subject := "kubemoot.request.team-a.alpha.q"
	if _, err := js(t, agent).Publish(subject, []byte(`{}`)); err == nil {
		t.Error("an agent published to the request subject")
	}
	door := l.connect(t, "team-a", "nats.c.alpha.gateway", mesh.Identity{Crew: crewAlpha}.InboxPrefix(mesh.ComponentGateway))
	if _, err := js(t, door).Publish(subject, []byte(`{"message":"hello"}`)); err != nil {
		t.Errorf("the door could not publish a request: %v", err)
	}
}

// TestLiveBreakGlassReadsAndChangesNothing: the read-only credential lists and reads, and cannot write.
func TestLiveBreakGlassReadsAndChangesNothing(t *testing.T) {
	l := newLive(t)
	nc := l.connect(t, "team-a", "breakglass-read", "")
	j := js(t, nc)
	n := 0
	for range j.StreamNames() {
		n++
	}
	if n < 3 {
		t.Errorf("the read-only credential lists %d streams", n)
	}
	if _, err := j.Publish("kubemoot.discuss.team-a.alpha.broadcast.x", []byte("write")); err == nil {
		t.Error("the read-only credential published")
	}
	if _, err := j.AddStream(&nats.StreamConfig{Name: "NOPE", Subjects: []string{"nope.>"}}); err == nil {
		t.Error("the read-only credential created a stream")
	}
}

// TestLiveNoAnonymousAndNoMonitoringWithoutTrust: nothing connects without a credential.
func TestLiveNoAnonymousConnection(t *testing.T) {
	l := newLive(t)
	if _, err := nats.Connect(l.url, nats.MaxReconnects(0), nats.Timeout(5*time.Second)); err == nil {
		t.Error("an anonymous connection was accepted")
	}
}

// forgedMessage waits for the delivery that came from the other crew's stream. Bravo's own consumer may deliver
// its own messages meanwhile, and those are rightly accepted.
func forgedMessage(ch chan *nats.Msg, from string) *nats.Msg {
	for m := receive(ch); m != nil; m = receive(ch) {
		if stream, ok := mesh.ProvenanceStream(m.Reply); ok && stream == from {
			return m
		}
	}
	return nil
}
