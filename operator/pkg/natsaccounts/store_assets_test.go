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
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
)

func plainJetStream(t *testing.T) (*nats.Conn, jetstream.JetStream) {
	t.Helper()
	if testing.Short() {
		t.Skip("medium tier: starts a nats-server")
	}
	srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(),
		NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	srv.Start()
	t.Cleanup(srv.Shutdown)
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("the server did not start")
	}
	nc, err := nats.Connect(srv.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	return nc, js
}

// The store's assets are made once however often they are ensured, with a record for each crew.
func TestTheMootStoreAssetsAreMadeOnce(t *testing.T) {
	nc, js := plainJetStream(t)
	ctx := context.Background()
	for range 2 {
		if err := natsaccounts.EnsureMootStoreAssets(ctx, nc, []string{crewAlpha, crewBravo}, nil); err != nil {
			t.Fatal(err)
		}
	}
	meta, err := js.KeyValue(ctx, bus.MootStoreName(bus.MootStorePrefix, "meta"))
	if err != nil {
		t.Fatal(err)
	}
	for _, crew := range []string{crewAlpha, crewBravo} {
		if _, err = meta.Get(ctx, bus.MootStoreCrewKeyPrefix+crew); err != nil {
			t.Errorf("no record of crew %s: %v", crew, err)
		}
	}
	if _, err = js.Stream(ctx, bus.MootStoreStream("audit")); err != nil {
		t.Errorf("no audit stream: %v", err)
	}
}

// A crew that is no longer listed loses its store assets and its record, and a listed crew keeps its own.
func TestAMootStoreCrewThatIsGoneLosesItsAssets(t *testing.T) {
	nc, js := plainJetStream(t)
	ctx := context.Background()
	if err := natsaccounts.EnsureMootStoreAssets(ctx, nc, []string{crewAlpha, crewBravo}, nil); err != nil {
		t.Fatal(err)
	}
	if err := natsaccounts.EnsureMootStoreAssets(ctx, nc, []string{crewAlpha}, nil); err != nil {
		t.Fatal(err)
	}
	meta, _ := js.KeyValue(ctx, bus.MootStoreName(bus.MootStorePrefix, "meta"))
	_, recordErr := meta.Get(ctx, bus.MootStoreCrewKeyPrefix+crewBravo)
	_, bucketErr := js.KeyValue(ctx, bus.MootStoreName(bus.MootStorePrefix, "cfact", crewBravo))
	_, streamErr := js.Stream(ctx, bus.MootStoreName(bus.MootStorePrefix, "fit", crewBravo))
	if recordErr == nil || bucketErr == nil || streamErr == nil {
		t.Errorf("a removed crew keeps its record (%v), bucket (%v) or stream (%v)", recordErr == nil, bucketErr == nil, streamErr == nil)
	}
	if _, err := js.KeyValue(ctx, bus.MootStoreName(bus.MootStorePrefix, "cfact", crewAlpha)); err != nil {
		t.Errorf("a listed crew lost its bucket: %v", err)
	}
}

// Each crew adds to what the store reserves in the account.
func TestTheMootStoreReservationGrowsWithItsCrews(t *testing.T) {
	if natsaccounts.MootStoreReserved(2) <= natsaccounts.MootStoreReserved(1) || natsaccounts.MootStoreReserved(0) <= 0 {
		t.Error("the reservation does not follow the crews")
	}
}

// Every stream, KV bucket and object store of the account is deleted, and none remains: JetStream
// keeps buckets and stores as streams, so one pass reaches them all.
func TestDeleteAllAssetsLeavesNothingInTheAccount(t *testing.T) {
	nc, js := plainJetStream(t)
	ctx := context.Background()
	if err := natsaccounts.EnsureMootStoreAssets(ctx, nc, []string{crewAlpha, crewBravo}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: "PLAIN", Subjects: []string{"plain.>"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := js.CreateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: "kvb"}); err != nil {
		t.Fatal(err)
	}
	if _, err := js.CreateObjectStore(ctx, jetstream.ObjectStoreConfig{Bucket: "objb"}); err != nil {
		t.Fatal(err)
	}
	if err := natsaccounts.DeleteAllAssets(ctx, nc); err != nil {
		t.Fatal(err)
	}
	var left []string
	for n := range js.StreamNames(ctx).Name() {
		left = append(left, n)
	}
	if len(left) != 0 {
		t.Fatalf("streams remain after the purge: %v", left)
	}
	if err := natsaccounts.DeleteAllAssets(ctx, nc); err != nil {
		t.Fatalf("an empty account is not an error: %v", err)
	}
}

// Only the answers of an account without JetStream count as one: a timeout is a failure like any other.
func TestNoJetStreamKnowsTheServersTwoAnswers(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"silence":     {fmt.Errorf("stream: %w", nats.ErrNoResponders), true},
		"not enabled": {errors.Join(nil, jetstream.ErrJetStreamNotEnabledForAccount), true},
		"timeout":     {nats.ErrTimeout, false},
		"none":        {nil, false},
	} {
		if got := natsaccounts.NoJetStream(c.err); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
