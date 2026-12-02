/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package natsaccounts

import (
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func startEnv(t *testing.T, layout Layout) *Env {
	t.Helper()
	if testing.Short() {
		t.Skip("medium: starts a nats-server")
	}
	e, err := Start(t.TempDir(), layout, "team", []Crew{{Name: "alpha", Agent: "scout"}, {Name: "bravo", Agent: "ranger"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e
}

func connect(t *testing.T, e *Env, key, inbox string) *nats.Conn {
	t.Helper()
	opts := []nats.Option{nats.NoReconnect()}
	if inbox != "" {
		opts = append(opts, nats.CustomInboxPrefix(inbox))
	}
	nc, err := e.Connect(key, opts...)
	if err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	t.Cleanup(nc.Close)
	return nc
}

// SPIKE S1: the flows the design keeps across crews still work with per-crew assets in one account.
func TestTheOperatorsConnectionToTheNamespaceAccountSeesEveryCrew(t *testing.T) {
	e := startEnv(t, LayoutPerCrew)
	op := connect(t, e, "operator", "")
	js, err := op.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	var streams []string
	for n := range js.StreamNames() {
		streams = append(streams, n)
	}
	for _, c := range e.Crews {
		id := e.Identity(c)
		for _, want := range []string{id.CrewDiscussStream(), "KV_" + id.CrewMemoryBucket(), "OBJ_" + id.CrewWorkspaceBucket()} {
			found := false
			for _, s := range streams {
				found = found || s == want
			}
			if !found {
				t.Errorf("the operator's connection does not see stream %s (saw %v)", want, streams)
			}
		}
		// the operator's own duties in the crew: a durable consumer, a write to the crew's memory, a publish
		if _, err = js.ConsumerInfo(id.CrewDiscussStream(), id.ConsumerName()); err != nil {
			t.Errorf("consumer %s: %v", id.ConsumerName(), err)
		}
		kv, kerr := js.KeyValue(id.CrewMemoryBucket())
		if kerr != nil {
			t.Fatal(kerr)
		}
		if _, err = kv.Put("team."+c.Name+".infra.k", []byte("v")); err != nil {
			t.Errorf("operator put in %s: %v", id.CrewMemoryBucket(), err)
		}
		if _, err = js.Publish(id.DiscussSubject("broadcast", "t1"), []byte("reminder")); err != nil {
			t.Errorf("operator publish on %s: %v", c.Name, err)
		}
	}
}

func TestTheDashboardLiveFeedReachesTheObserverOfAnotherAccount(t *testing.T) {
	e := startEnv(t, LayoutPerCrew)
	obs := connect(t, e, "observer", "_INBOX.observer")
	sub, err := obs.SubscribeSync(e.FeedLocal())
	if err != nil {
		t.Fatal(err)
	}
	_ = obs.Flush()
	// each crew's agent publishes as it would
	for _, c := range e.Crews {
		id := e.Identity(c)
		nc := connect(t, e, c.Name+"/agent", id.InboxPrefix("agent"))
		js, _ := nc.JetStream()
		if _, err = js.Publish(id.DiscussSubject("broadcast", "t7"), []byte("hello from "+c.Name)); err != nil {
			t.Fatalf("%s publish: %v", c.Name, err)
		}
	}
	seen := map[string]string{}
	for i := 0; i < 2; i++ {
		m, merr := sub.NextMsg(3 * time.Second)
		if merr != nil {
			t.Fatalf("live feed: %v (saw %v)", merr, seen)
		}
		seen[m.Subject] = string(m.Data)
	}
	want := map[string]string{
		"from.team.kubemoot.discuss.team.alpha.broadcast.t7": "hello from alpha",
		"from.team.kubemoot.discuss.team.bravo.broadcast.t7": "hello from bravo",
	}
	for s, d := range want {
		if seen[s] != d {
			t.Errorf("subject %s: got %q want %q (saw %v)", s, seen[s], d, seen)
		}
	}
	// the observer may not publish (the server answers with a permissions violation), and has no way
	// into the namespace account's JetStream assets
	violations := make(chan error, 4)
	watcher, werr := e.Connect("observer", nats.NoReconnect(), nats.CustomInboxPrefix("_INBOX.observer"),
		nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) { violations <- err }))
	if werr != nil {
		t.Fatal(werr)
	}
	defer watcher.Close()
	_ = watcher.Publish("kubemoot.discuss.team.alpha.broadcast.forged", []byte("x"))
	_ = watcher.Flush()
	select {
	case <-violations:
	case <-time.After(2 * time.Second):
		t.Error("the observer published without a violation")
	}
	ojs, _ := obs.JetStream(nats.MaxWait(1500 * time.Millisecond))
	if _, err = ojs.StreamInfo("KUBEMOOT_DISCUSS_alpha"); err == nil {
		t.Error("the observer reads a stream of the namespace account")
	}
}

func TestAnAccountThatImportsTheLiveFeedWithoutTheActivationTokenGetsNothing(t *testing.T) {
	e := startEnv(t, LayoutPerCrew)
	key, err := e.AddAccount("ROGUE", func(a *Authority, acc *Account) error {
		return a.ImportStream(acc, e.NS, e.FeedSubject(), "stolen.>", "")
	})
	if err != nil {
		t.Skipf("the server refused the account: %v", err)
	}
	rogue, err := e.Connect(key)
	if err != nil {
		t.Fatal(err)
	}
	defer rogue.Close()
	sub, _ := rogue.SubscribeSync("stolen.>")
	_ = rogue.Flush()
	id := e.Identity(e.Crews[0])
	nc := connect(t, e, "alpha/agent", id.InboxPrefix("agent"))
	_ = nc.Publish(id.DiscussSubject("broadcast", "t8"), []byte("secret"))
	_ = nc.Flush()
	if m, err := sub.NextMsg(1500 * time.Millisecond); err == nil {
		t.Errorf("the rogue account received %s", m.Subject)
	}
}

func TestACredentialPastItsExpiryIsRefused(t *testing.T) {
	e := startEnv(t, LayoutPerCrew)
	c, err := e.NS.MintUser(UserSpec{Name: "short", Permissions: e.Identity(e.Crews[0]).CrewPermissions("agent"), Expires: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err = e.writeCreds("short", c); err != nil {
		t.Fatal(err)
	}
	nc, err := e.Connect("short", nats.NoReconnect())
	if err != nil {
		t.Fatalf("a fresh credential must connect: %v", err)
	}
	nc.Close()
	time.Sleep(2500 * time.Millisecond)
	if nc2, err := e.Connect("short", nats.NoReconnect()); err == nil {
		nc2.Close()
		t.Error("an expired credential connected")
	}
}

func TestAnAnonymousConnectionIsRefused(t *testing.T) {
	e := startEnv(t, LayoutPerCrew)
	if nc, err := nats.Connect(e.URL, nats.NoReconnect()); err == nil {
		nc.Close()
		t.Error("an anonymous connection was accepted in operator mode")
	}
}
