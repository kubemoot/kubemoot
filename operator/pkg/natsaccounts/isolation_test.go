/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package natsaccounts_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts/natstest"
)

// world is two namespaces: team-a holds crews alpha and bravo, team-b holds a crew also named alpha.
type world struct {
	srv      *natstest.Server
	accounts map[string]*natsaccounts.Account
	operator map[string]*nats.Conn
	creds    map[string]natsaccounts.Creds
}

func (w *world) agent(ns, crew string) mesh.Identity {
	return mesh.Identity{Namespace: ns, Crew: crew, Agent: "scout", Role: "coordinator", Channels: []string{"analysis"}}
}

func (w *world) connect(t *testing.T, key string, inbox string) *nats.Conn {
	t.Helper()
	nc, err := w.srv.ConnectCreds(w.creds[key], nats.CustomInboxPrefix(inbox), nats.MaxReconnects(0),
		nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) { t.Logf("async: %v", err) }))
	if err != nil {
		t.Fatalf("connect %s: %v", key, err)
	}
	t.Cleanup(nc.Close)
	return nc
}

// The world's JetStream sizes come from what its assets reserve, and the server's file store is capped
// at their sum, so the tests ask nothing of the host's free disk: with the server's default cap (a share
// of the free disk under the temp directory) a runner with a small temp disk could not enable JetStream
// for every account, and each test failed with "jetstream not enabled".
var (
	namespaceDisk = natsaccounts.NamespaceReserved() + crewsPerNamespace*natsaccounts.DefaultAssetLimits().CrewReserved()
	worldStore    = int64(len(worldNamespaces))*namespaceDisk + kubemootDisk
)

const (
	crewsPerNamespace = 2
	kubemootDisk      = 64 << 20
)

var worldNamespaces = []string{"team-a", "team-b"}

func newWorld(t *testing.T) *world {
	t.Helper()
	if testing.Short() {
		t.Skip("medium tier: starts a nats-server")
	}
	w := &world{srv: natstest.StartWithStore(t, worldStore), accounts: map[string]*natsaccounts.Account{}, operator: map[string]*nats.Conn{},
		creds: map[string]natsaccounts.Creds{}}
	kmSeed, _ := natsaccounts.NewAccountSeed()
	kmPub, _ := natsaccounts.PublicKey(kmSeed)
	var feeds []natsaccounts.Import
	for _, ns := range worldNamespaces {
		seed, _ := natsaccounts.NewAccountSeed()
		acc, err := w.srv.Authority.Account(seed, natsaccounts.NamespaceAccountSpec(ns, namespaceDisk, kmPub, nil))
		if err != nil {
			t.Fatal(err)
		}
		w.accounts[ns] = acc
		imp, err := natsaccounts.FeedImports(acc, ns, kmPub)
		if err != nil {
			t.Fatal(err)
		}
		feeds = append(feeds, imp...)
		w.srv.Push(t, acc)
	}
	km, err := w.srv.Authority.Account(kmSeed, natsaccounts.KubemootAccountSpec(kubemootDisk, feeds))
	if err != nil {
		t.Fatal(err)
	}
	w.accounts["KUBEMOOT"] = km
	w.srv.Push(t, km)
	all := mesh.Permissions{Publish: []string{">"}, Subscribe: []string{">"}}
	for name, acc := range w.accounts {
		c, err := acc.MintUser(natsaccounts.UserSpec{Name: "operator-" + name, Permissions: all, TTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		w.creds["operator/"+name] = c
		w.operator[name] = w.connect(t, "operator/"+name, nats.NewInbox())
		awaitJetStream(t, w.operator[name])
	}
	for ns, crews := range map[string][]string{"team-a": {crewAlpha, crewBravo}, "team-b": {crewAlpha}} {
		w.provision(t, ns, crews)
	}
	return w
}

func (w *world) provision(t *testing.T, ns string, crews []string) {
	t.Helper()
	ctx := context.Background()
	op := w.operator[ns]
	if err := natsaccounts.EnsureNamespaceAssets(ctx, op); err != nil {
		t.Fatal(err)
	}
	for _, crew := range crews {
		if err := natsaccounts.EnsureCrewAssets(ctx, op, ns, crew, natsaccounts.DefaultAssetLimits()); err != nil {
			t.Fatal(err)
		}
		id := w.agent(ns, crew)
		if err := natsaccounts.EnsureAgentConsumers(ctx, op, id); err != nil {
			t.Fatal(err)
		}
		for _, comp := range append(append([]string{}, mesh.AgentComponents...), mesh.Components...) {
			c, err := w.accounts[ns].MintUser(natsaccounts.UserSpec{Name: crew + "/" + comp,
				Permissions: id.CrewPermissions(comp), TTL: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			w.creds[ns+"/"+crew+"/"+comp] = c
		}
	}
}

// js returns the connection's JetStream context. Every account is serving JetStream by then: newWorld
// waits for each one with awaitJetStream.
func js(t *testing.T, nc *nats.Conn) nats.JetStreamContext {
	t.Helper()
	j, err := nc.JetStream(nats.MaxWait(700 * time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// jetStreamReadyDeadline is a safety net: the normal path returns on the first answer.
const jetStreamReadyDeadline = 30 * time.Second

// awaitJetStream returns once the account of the connection answers a JetStream API request. A pushed
// account certificate enables JetStream a moment after the push is acknowledged, and until the account
// serves its API a request finds no responder (nc.JetStream asks the server nothing, so only a request
// shows the state). The connection must be allowed the account-info request: the operator's user is, a
// crew's user is not by design, so the wait runs on the operator's connection to each account.
func awaitJetStream(t *testing.T, nc *nats.Conn) {
	t.Helper()
	j, err := nc.JetStream(nats.MaxWait(700 * time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	retryWhileUnserved(t, jetStreamReadyDeadline, func() error { _, err := j.AccountInfo(); return err })
}

// retryWhileUnserved calls probe until it succeeds. "No responders", a timeout and "JetStream not
// enabled" mean the service is not up yet and are tried again: the server answers the last while the
// pushed account is known but its JetStream is still being enabled. Any other error is a real answer and
// fails the test. The deadline is a safety net.
func retryWhileUnserved(t *testing.T, within time.Duration, probe func() error) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		err := probe()
		if err == nil {
			return
		}
		if !notServedYet(err) {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the service never answered: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// notServedYet reports whether err means the JetStream API is not serving the account yet.
func notServedYet(err error) bool {
	return errors.Is(err, nats.ErrNoResponders) || errors.Is(err, nats.ErrTimeout) ||
		errors.Is(err, nats.ErrJetStreamNotEnabled)
}

// TestRetryWhileUnservedWaitsForTheFirstAnswer: the wait calls the probe again after each "no
// responders" or timeout and stops at the first success, so it blocks until the service answers.
func TestRetryWhileUnservedWaitsForTheFirstAnswer(t *testing.T) {
	calls := 0
	retryWhileUnserved(t, time.Minute, func() error {
		calls++
		switch calls {
		case 1:
			return nats.ErrNoResponders
		case 2:
			return nats.ErrTimeout
		case 3:
			return nats.ErrJetStreamNotEnabled
		}
		return nil
	})
	if calls != 4 {
		t.Fatalf("the probe ran %d times, want 4 (three refusals, then the answer)", calls)
	}
}

// TestNotServedYetTellsAStateFromAnAnswer: the three not-yet states are waited out; a real answer such
// as a permission violation or a missing stream is not.
func TestNotServedYetTellsAStateFromAnAnswer(t *testing.T) {
	for _, err := range []error{nats.ErrNoResponders, nats.ErrTimeout, nats.ErrJetStreamNotEnabled,
		fmt.Errorf("account info: %w", nats.ErrJetStreamNotEnabled)} {
		if !notServedYet(err) {
			t.Errorf("%v is a not-yet state", err)
		}
	}
	for _, err := range []error{nats.ErrPermissionViolation, nats.ErrStreamNotFound, errors.New("boom"), nil} {
		if notServedYet(err) {
			t.Errorf("%v is an answer, not a not-yet state", err)
		}
	}
}

// TestOwnWorkSucceeds: the components do their normal work inside their crew's assets.
func TestOwnWorkSucceeds(t *testing.T) {
	w := newWorld(t)
	id := w.agent("team-a", crewAlpha)
	nc := w.connect(t, "team-a/alpha/agent", id.InboxPrefix(mesh.ComponentAgent))
	j := js(t, nc)
	ownConversations(t, j, id)
	ownDiscussion(t, j, id)
	ownWorkspace(t, j, id)
}

func ownConversations(t *testing.T, j nats.JetStreamContext, id mesh.Identity) {
	t.Helper()
	kv, err := j.KeyValue(id.ConversationsBucket())
	if err != nil {
		t.Fatalf("binding the crew's conversations bucket: %v", err)
	}
	if _, err = kv.Put("team-a.alpha.topic.key", []byte("fact")); err != nil {
		t.Fatalf("put: %v", err)
	}
	if e, err := kv.Get("team-a.alpha.topic.key"); err != nil || string(e.Value()) != "fact" {
		t.Fatalf("get: %v", err)
	}
}

func ownDiscussion(t *testing.T, j nats.JetStreamContext, id mesh.Identity) {
	t.Helper()
	if _, err := j.Publish(id.DiscussSubject("broadcast", "t1"), []byte(`{"x":1}`)); err != nil {
		t.Fatalf("publish into the crew's discussion stream: %v", err)
	}
	sub, err := j.SubscribeSync(id.DiscussWildcard(), nats.Bind(id.DiscussStream(), id.AgentConsumerName()))
	if err != nil {
		t.Fatalf("binding the durable consumer the operator made: %v", err)
	}
	m, err := sub.NextMsg(2 * time.Second)
	if err != nil {
		t.Fatalf("the agent's own consumer receives the crew's message: %v", err)
	}
	if !mesh.ProvenanceOK(m.Reply, id.DiscussStream()) {
		t.Fatalf("a delivery from the crew's own stream must pass the provenance check, reply %q", m.Reply)
	}
	_ = m.Ack()
}

func ownWorkspace(t *testing.T, j nats.JetStreamContext, id mesh.Identity) {
	t.Helper()
	os, err := j.ObjectStore(id.WorkspaceBucket())
	if err != nil {
		t.Fatalf("workspace: %v", err)
	}
	if _, err = os.PutBytes("k", []byte("blob")); err != nil {
		t.Fatalf("workspace put: %v", err)
	}
	if b, err := os.GetBytes("k"); err != nil || string(b) != "blob" {
		t.Fatalf("workspace get: %v", err)
	}
}

// TestNoOneCreatesAnAsset: an agent-side user cannot create a stream, a bucket or an object store.
func TestNoOneCreatesAnAsset(t *testing.T) {
	w := newWorld(t)
	id := w.agent("team-a", crewAlpha)
	for _, comp := range []string{"agent", "sidecar", "materializer", "scheduled", "workspace-read", "fitness"} {
		nc := w.connect(t, "team-a/alpha/"+comp, inboxOf(id, comp))
		j := js(t, nc)
		if _, err := j.AddStream(&nats.StreamConfig{Name: "NEW", Subjects: []string{"kubemoot.discuss.team-a.bravo.>"}}); err == nil {
			t.Errorf("%s created a stream that captures another crew's subjects", comp)
		}
		if _, err := j.CreateKeyValue(&nats.KeyValueConfig{Bucket: "x_" + comp}); err == nil {
			t.Errorf("%s created a bucket", comp)
		}
		if _, err := j.CreateObjectStore(&nats.ObjectStoreConfig{Bucket: "x_" + comp}); err == nil {
			t.Errorf("%s created an object store", comp)
		}
	}
}

// TestCrewsInOneNamespaceAreConfined: alpha's agent cannot read, list, watch, consume or write bravo's assets.
func TestCrewsInOneNamespaceAreConfined(t *testing.T) {
	w := newWorld(t)
	alpha, bravo := w.agent("team-a", crewAlpha), w.agent("team-a", crewBravo)
	opJS := js(t, w.operator["team-a"])
	bkv, _ := opJS.KeyValue(bravo.ConversationsBucket())
	_, _ = bkv.Put("team-a.bravo.topic.secret", []byte("bravo only"))
	_, _ = opJS.Publish(bravo.DiscussSubject("broadcast", "t1"), []byte("bravo thread"))

	nc := w.connect(t, "team-a/alpha/agent", alpha.InboxPrefix(mesh.ComponentAgent))
	j := js(t, nc)
	checks := map[string]func() error{
		"kv bind":     func() error { _, err := j.KeyValue(bravo.ConversationsBucket()); return err },
		"stream info": func() error { _, err := j.StreamInfo(bravo.DiscussStream()); return err },
		"consumer create": func() error {
			_, err := j.AddConsumer(bravo.DiscussStream(), &nats.ConsumerConfig{DeliverSubject: nats.NewInbox()})
			return err
		},
		"stream names": func() error {
			_, err := nc.Request("$JS.API.STREAM.NAMES", nil, 500*time.Millisecond)
			return err
		},
		"stream list": func() error {
			_, err := nc.Request("$JS.API.STREAM.LIST", nil, 500*time.Millisecond)
			return err
		},
		"msg get": func() error {
			_, err := nc.Request("$JS.API.STREAM.MSG.GET."+bravo.DiscussStream(), []byte(`{"seq":1}`), 500*time.Millisecond)
			return err
		},
		"purge": func() error {
			_, err := nc.Request("$JS.API.STREAM.PURGE."+bravo.DiscussStream(), nil, 500*time.Millisecond)
			return err
		},
		"delete stream": func() error {
			_, err := nc.Request("$JS.API.STREAM.DELETE."+bravo.DiscussStream(), nil, 500*time.Millisecond)
			return err
		},
		"object store": func() error { _, err := j.ObjectStore(bravo.WorkspaceBucket()); return err },
		"raw kv put": func() error {
			return nc.Publish("$KV."+bravo.ConversationsBucket()+".team-a.bravo.topic.secret", []byte("overwritten"))
		},
	}
	for name, call := range checks {
		if err := call(); err == nil && name != "raw kv put" {
			t.Errorf("%s of bravo's asset was not refused", name)
		}
	}
	_ = nc.Flush()
	if e, err := bkv.Get("team-a.bravo.topic.secret"); err != nil || string(e.Value()) != "bravo only" {
		t.Fatalf("bravo's value changed or vanished: %v", err)
	}
	got := make(chan *nats.Msg, 1)
	_, _ = nc.Subscribe(bravo.DiscussWildcard(), func(m *nats.Msg) { got <- m })
	_, _ = opJS.Publish(bravo.DiscussSubject("broadcast", "t2"), []byte("again"))
	select {
	case <-got:
		t.Fatal("alpha's agent received a message on bravo's discussion subject")
	case <-time.After(500 * time.Millisecond):
	}
}

// TestNamespacesAreSeparate: a crew of the same name in another namespace shares nothing, not even a name.
func TestNamespacesAreSeparate(t *testing.T) {
	w := newWorld(t)
	other := w.agent("team-b", crewAlpha)
	bkv, _ := js(t, w.operator["team-b"]).KeyValue(other.ConversationsBucket())
	if _, err := bkv.Put("team-b.alpha.topic.secret", []byte("team b")); err != nil {
		t.Fatal(err)
	}
	mine := w.agent("team-a", crewAlpha)
	nc := w.connect(t, "team-a/alpha/agent", mine.InboxPrefix(mesh.ComponentAgent))
	kv, err := js(t, nc).KeyValue(mine.ConversationsBucket()) // the same name, in team-a's account
	if err != nil {
		t.Fatal(err)
	}
	if _, err = kv.Get("team-b.alpha.topic.secret"); err == nil {
		t.Fatal("team-a read team-b's key through the same bucket name")
	}
	keys, _ := kv.Keys()
	for _, k := range keys {
		if k == "team-b.alpha.topic.secret" {
			t.Fatal("team-b's key is listed in team-a's bucket")
		}
	}
	sys := make(chan *nats.Msg, 1)
	_, _ = nc.Subscribe("$SYS.>", func(m *nats.Msg) { sys <- m })
	select {
	case <-sys:
		t.Fatal("an agent received a system subject")
	case <-time.After(300 * time.Millisecond):
	}
}

// TestForgedDeliveryIsDropped runs the forgery the spike found: a consumer created on the agent's own
// stream, whose delivery subject is one another agent listens on (the shared deployed-events subject, and bravo's own consumer delivery subject). The server checks the delivery
// subject only for cycles, so it accepts the consumer and delivers; the receivers' provenance checks
// drop what arrives, both a plain subscription and the push subscription of the other crew's own consumer.
func TestForgedDeliveryIsDropped(t *testing.T) {
	w := newWorld(t)
	alpha, bravo := w.agent("team-a", crewAlpha), w.agent("team-a", crewBravo)
	core, bound := victimSubscriptions(t, w, bravo)
	nc := w.connect(t, "team-a/alpha/agent", alpha.InboxPrefix(mesh.ComponentAgent))
	j := js(t, nc)
	if _, err := j.Publish(alpha.DiscussSubject("broadcast", "t9"), []byte("alpha content")); err != nil {
		t.Fatal(err)
	}
	for i, target := range []string{mesh.OnboardingDeployed, bravo.AgentDeliverSubject()} {
		_, err := j.AddConsumer(alpha.DiscussStream(), &nats.ConsumerConfig{Durable: fmt.Sprintf("forger%d", i),
			FilterSubject: ">", DeliverSubject: target, DeliverPolicy: nats.DeliverAllPolicy, AckPolicy: nats.AckNonePolicy})
		if err != nil {
			t.Fatalf("the server refuses a consumer aimed at a subject another agent listens on, which closes the path: %v", err)
		}
	}
	forgedCore, forgedBound := receive(core), receive(bound)
	if forgedCore == nil || forgedBound == nil {
		t.Fatalf("the forgery did not arrive (core %v, bound %v): the test no longer exercises the path", forgedCore, forgedBound)
	}
	if mesh.CoreReplyOK(forgedCore.Reply) {
		t.Errorf("a plain subscription accepted a message with the ack reply %q", forgedCore.Reply)
	}
	if mesh.ProvenanceOK(forgedBound.Reply, bravo.DiscussStream()) {
		t.Errorf("bravo's push subscription accepted a message from alpha's stream: %q", forgedBound.Reply)
	}
	if !mesh.ProvenanceOK(forgedBound.Reply, alpha.DiscussStream()) {
		t.Errorf("the check cannot tell where the message came from: %q", forgedBound.Reply)
	}
}

// victimSubscriptions gives bravo's agent the two subscriptions the forgery can reach: a plain one on the
// operator's deployed events and the push subscription of its own durable consumer. The deployed subject is
// shared by every agent of the account, not bravo's alone, and no stream captures it: the forgery aims at it
// because it is a plain subscription an agent holds, so the receiver's ack-reply check is what stops it.
func victimSubscriptions(t *testing.T, w *world, bravo mesh.Identity) (core, bound chan *nats.Msg) {
	t.Helper()
	victim := w.connect(t, "team-a/bravo/agent", bravo.InboxPrefix(mesh.ComponentAgent))
	core, bound = make(chan *nats.Msg, 4), make(chan *nats.Msg, 4)
	if _, err := victim.Subscribe(mesh.OnboardingDeployed, func(m *nats.Msg) { core <- m }); err != nil {
		t.Fatal(err)
	}
	if _, err := js(t, victim).Subscribe(bravo.DiscussWildcard(), func(m *nats.Msg) { bound <- m },
		nats.Bind(bravo.DiscussStream(), bravo.AgentConsumerName())); err != nil {
		t.Fatalf("bravo binds its own consumer: %v", err)
	}
	_ = victim.Flush()
	return core, bound
}

func receive(ch chan *nats.Msg) *nats.Msg {
	select {
	case m := <-ch:
		return m
	case <-time.After(3 * time.Second):
		return nil
	}
}

// TestWakeServiceCrossesAccounts: a crew asks the KUBEMOOT account's operator to wake a model, and
// gets the answer, through the one service the KUBEMOOT account exports. Nothing else crosses.
func TestWakeServiceCrossesAccounts(t *testing.T) {
	w := newWorld(t)
	_, err := w.operator["KUBEMOOT"].Subscribe("kubemoot.server.model.*", func(m *nats.Msg) { _ = m.Respond([]byte("awake")) })
	if err != nil {
		t.Fatal(err)
	}
	_ = w.operator["KUBEMOOT"].Flush()
	id := w.agent("team-a", crewAlpha)
	nc := w.connect(t, "team-a/alpha/agent", id.InboxPrefix(mesh.ComponentAgent))
	m, err := nc.Request("kubemoot.server.model.vllm-1", []byte("wake"), 2*time.Second)
	if err != nil || string(m.Data) != "awake" {
		t.Fatalf("wake request: %v", err)
	}
}

// TestLiveFeedIsReadOnlyAndNeedsTheToken: the KUBEMOOT observer reads each namespace's feed and nothing else.
func TestLiveFeedIsReadOnlyAndNeedsTheToken(t *testing.T) {
	w := newWorld(t)
	obs, err := w.accounts["KUBEMOOT"].MintUser(natsaccounts.UserSpec{Name: "observer",
		Permissions: mesh.Permissions{Publish: []string{"_INBOX.observer.>"}, Subscribe: []string{"from.>", "_INBOX.observer.>"}},
		TTL:         time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	w.creds["observer"] = obs
	nc := w.connect(t, "observer", "_INBOX.observer")
	got := make(chan string, 4)
	_, _ = nc.Subscribe("from.>", func(m *nats.Msg) { got <- m.Subject })
	_ = nc.Flush()
	id := w.agent("team-a", crewAlpha)
	_, _ = js(t, w.operator["team-a"]).Publish(id.DiscussSubject("broadcast", "t1"), []byte("hello"))
	select {
	case s := <-got:
		if s != "from.team-a."+id.DiscussSubject("broadcast", "t1") {
			t.Fatalf("subject %q", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the observer did not receive the live feed")
	}
	if err = nc.Publish(id.DiscussSubject("broadcast", "t1"), []byte("forged by the observer")); err == nil {
		_ = nc.Flush()
	}
	// The observer's account has no such subject, and its user may not publish there anyway.
	if _, err = js(t, nc).Publish(id.DiscussSubject("broadcast", "t1"), []byte("x")); err == nil {
		t.Fatal("the observer published into a namespace")
	}
}

// TestCredentialsExpireAndRevoke: an expired credential is refused; a revoked one stops working.
func TestCredentialsExpireAndRevoke(t *testing.T) {
	w := newWorld(t)
	id := w.agent("team-a", crewAlpha)
	short, err := w.accounts["team-a"].MintUser(natsaccounts.UserSpec{Name: "short", Permissions: id.CrewPermissions("agent"), TTL: 1500 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.srv.ConnectCreds(short); err != nil {
		t.Fatalf("a fresh credential connects: %v", err)
	}
	time.Sleep(2500 * time.Millisecond)
	if _, err = w.srv.ConnectCreds(short); err == nil {
		t.Fatal("an expired credential connected")
	}
	if _, err = nats.Connect(w.srv.URL); err == nil {
		t.Fatal("an anonymous connection was accepted")
	}

	victim := w.creds["team-a/alpha/sidecar"]
	if _, err = w.srv.ConnectCreds(victim); err != nil {
		t.Fatal(err)
	}
	seed, spec := w.accounts["team-a"].Seed(), natsaccounts.NamespaceAccountSpec("team-a", 2<<30, w.accounts["KUBEMOOT"].Public,
		map[string]time.Time{victim.Public: time.Now().Add(time.Second)})
	revoked, err := w.srv.Authority.Account(seed, spec)
	if err != nil {
		t.Fatal(err)
	}
	w.srv.Push(t, revoked)
	// The server applies a pushed account update a moment after it acknowledges it; wait for the
	// refusal itself (the state), with a deadline only as a safety net.
	deadline := time.Now().Add(15 * time.Second)
	for {
		c, err := w.srv.ConnectCreds(victim)
		if err != nil {
			return
		}
		c.Close()
		if time.Now().After(deadline) {
			t.Fatal("a revoked credential still connects after the account update")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// inboxOf is the reply prefix of a component of the identity: crew-level components belong to no agent.
func inboxOf(id mesh.Identity, comp string) string {
	if slices.Contains(mesh.Components, comp) {
		id.Agent = ""
	}
	return id.InboxPrefix(comp)
}

// TestAConsumersDeliveryIsNotCapturedByAStream: the delivery subject of a consumer an agent creates on its own
// stream may name a subject another stream or bucket captures. Each target is tried alone, in a world of its own.
func TestAConsumersDeliveryIsNotCapturedByAStream(t *testing.T) {
	for name, target := range map[string]struct{ subject, stream string }{
		"a peer's discussion stream":    {"kubemoot.discuss.team-a.bravo.broadcast.forged", "KUBEMOOT_DISCUSS_bravo"},
		"the request stream":            {"kubemoot.request.team-a.alpha.q", "KUBEMOOT_REQUEST_alpha"},
		"a peer's conversations bucket": {"$KV.kubemoot_conversations_bravo.team-a.bravo.topic.k", "KV_kubemoot_conversations_bravo"},
	} {
		t.Run(name, func(t *testing.T) { assertDeliveryNotCaptured(t, target.subject, target.stream) })
	}
}

// No stream of a crew has a literal subject: a stream with one stores what a consumer delivers to it.
func TestNoStreamOfACrewHasALiteralSubject(t *testing.T) {
	for _, cfg := range natsaccounts.CrewStreams(mesh.Identity{Namespace: nsTeam, Crew: crewAlpha}, natsaccounts.DefaultAssetLimits()) {
		for _, subject := range cfg.Subjects {
			if !strings.ContainsAny(subject, "*>") {
				t.Errorf("stream %s has the literal subject %q", cfg.Name, subject)
			}
		}
	}
}

// assertDeliveryNotCaptured has an agent create a consumer on its own stream that delivers to subject, and checks that
// the stream the subject belongs to stores nothing from it.
func assertDeliveryNotCaptured(t *testing.T, subject, stream string) {
	t.Helper()
	w := newWorld(t)
	alpha := w.agent("team-a", crewAlpha)
	nc := w.connect(t, "team-a/alpha/agent", alpha.InboxPrefix(mesh.ComponentAgent))
	j := js(t, nc)
	opJS := js(t, w.operator["team-a"])
	if _, err := j.Publish(alpha.DiscussSubject("broadcast", "t"), []byte("forged content")); err != nil {
		t.Fatal(err)
	}
	si, err := opJS.StreamInfo(stream)
	if err != nil {
		t.Fatal(err)
	}
	before := si.State.Msgs
	_, err = j.AddConsumer(alpha.DiscussStream(), &nats.ConsumerConfig{Durable: "inject", FilterSubject: ">",
		DeliverSubject: subject, DeliverPolicy: nats.DeliverAllPolicy, AckPolicy: nats.AckNonePolicy})
	if err != nil {
		t.Logf("the server refused the delivery subject, which closes the path: %v", err)
		return
	}
	time.Sleep(2 * time.Second)
	if si, err = opJS.StreamInfo(stream); err != nil {
		t.Fatal(err)
	}
	if si.State.Msgs != before {
		t.Errorf("%s holds %d messages, was %d: a consumer's delivery was captured", stream, si.State.Msgs, before)
	}
}
