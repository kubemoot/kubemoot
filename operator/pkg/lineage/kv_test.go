/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package lineage

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func testBucket(t *testing.T) jetstream.KeyValue {
	t.Helper()
	srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	srv.Start()
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("NATS server did not start")
	}
	t.Cleanup(srv.Shutdown)
	nc, err := nats.Connect(srv.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	kv, err := js.CreateKeyValue(context.Background(), jetstream.KeyValueConfig{Bucket: "owners"})
	if err != nil {
		t.Fatal(err)
	}
	return kv
}

func TestKVKeepsOneConversationsRecordsApart(t *testing.T) {
	ctx := context.Background()
	store := KV{Bucket: testBucket(t)}
	a := rec("a", "t1", "b", "t2", "a", "b")
	a.Conversation, a.RequestID = "conv-1", "r1"
	b := rec("a", "t1", "c", "t3", "a", "c")
	b.Conversation, b.RequestID = "conv-1", "r2"
	other := rec("a", "t9", "b", "t8", "a", "b")
	other.Conversation, other.RequestID = "conv-10", "r3"
	for _, r := range []Record{a, b, other} {
		if err := store.Put(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.Of(ctx, "conv-1")
	if err != nil || len(got) != 2 {
		t.Fatalf("a conversation reads its own records and no other's (conv-10 shares a prefix): %v %v", got, err)
	}
	a.Outcome = OutcomeSettled
	if err := store.Put(ctx, a); err != nil {
		t.Fatal(err)
	}
	if got, _ = store.Of(ctx, "conv-1"); len(got) != 2 {
		t.Fatalf("a rewritten record is still one record: %v", got)
	}
	if err := store.Erase(ctx, "conv-1"); err != nil {
		t.Fatal(err)
	}
	if got, _ = store.Of(ctx, "conv-1"); len(got) != 0 {
		t.Fatalf("erased: %v", got)
	}
	if got, _ = store.Of(ctx, "conv-10"); len(got) != 1 {
		t.Fatalf("erase reached another conversation: %v", got)
	}
}

func TestKVOfAConversationWithNoRecordsIsEmpty(t *testing.T) {
	got, err := KV{Bucket: testBucket(t)}.Of(context.Background(), "none")
	if err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
}

// All lists the records of every conversation, which a restarted door reads to take up unfinished calls.
func TestKVAllListsEveryConversationsRecords(t *testing.T) {
	store := KV{Bucket: testBucket(t)}
	ctx := context.Background()
	for i, conv := range []string{"conv-1", "conv-10", "conv-2"} {
		rec := Record{RequestID: fmt.Sprintf("r%d", i), Conversation: conv, CallerCrew: "a", CalleeCrew: "b"}
		if err := store.Put(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.All(ctx)
	if err != nil || len(got) != 3 {
		t.Fatalf("All: %d records, %v", len(got), err)
	}
}

// Claim gives each racing caller of one thread its own slot and refuses past the limit, in any order.
func TestClaimAdmitsExactlyTheLimitUnderRace(t *testing.T) {
	store := KV{Bucket: testBucket(t)}
	const limit, callers = 3, 12
	results := make(chan error, callers)
	for i := 0; i < callers; i++ {
		go func() {
			_, err := Claim(context.Background(), store, Record{Conversation: "c", CallerCrew: "a", CallerThread: "t", CalleeCrew: "b"}, limit)
			results <- err
		}()
	}
	admitted, refused := 0, 0
	for i := 0; i < callers; i++ {
		switch err := <-results; {
		case err == nil:
			admitted++
		case errors.Is(err, ErrCallLimit):
			refused++
		default:
			t.Fatal(err)
		}
	}
	if admitted != limit || refused != callers-limit {
		t.Fatalf("admitted %d refused %d", admitted, refused)
	}
	records, err := store.Of(context.Background(), "c")
	if err != nil || len(records) != limit {
		t.Fatalf("stored %d: %v", len(records), err)
	}
}

func TestCreateRefusesAnExistingRecord(t *testing.T) {
	store := KV{Bucket: testBucket(t)}
	r := Record{RequestID: "r", Conversation: "c"}
	if err := store.Create(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(context.Background(), r); !errors.Is(err, ErrExists) {
		t.Fatalf("second create: %v", err)
	}
}
