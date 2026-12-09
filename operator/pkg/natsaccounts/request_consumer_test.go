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
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
)

const (
	requestTestNS   = "ns-a"
	requestTestCrew = "crew-x"
	oldAckWait      = 30 * time.Minute
)

func requestConsumerOf(t *testing.T, js jetstream.JetStream, id mesh.Identity) jetstream.ConsumerInfo {
	t.Helper()
	c, err := js.Consumer(context.Background(), id.RequestStream(), id.RequestConsumer())
	if err != nil {
		t.Fatal(err)
	}
	return *c.CachedInfo()
}

// The request queue holds one request at a time and offers an unanswered one again within a minute, so a
// coordinator that died holding it never blocks the crew for long.
func TestTheRequestConsumerOffersAnUnansweredRequestWithinAMinute(t *testing.T) {
	nc, js := plainJetStream(t)
	ctx := context.Background()
	if err := natsaccounts.EnsureCrewAssets(ctx, nc, requestTestNS, requestTestCrew, natsaccounts.DefaultAssetLimits()); err != nil {
		t.Fatal(err)
	}
	info := requestConsumerOf(t, js, mesh.Identity{Namespace: requestTestNS, Crew: requestTestCrew})
	if info.Config.AckWait != natsaccounts.RequestAckWait || info.Config.AckWait > time.Minute {
		t.Errorf("AckWait = %v, want %v, at most a minute", info.Config.AckWait, natsaccounts.RequestAckWait)
	}
	if info.Config.MaxAckPending != 1 {
		t.Errorf("MaxAckPending = %d, want 1", info.Config.MaxAckPending)
	}
}

// A consumer an earlier operator made with the long wait is brought to the short one on the next ensure,
// with its delivery position and its pending request kept.
func TestAnExistingRequestConsumerIsUpdatedToTheShortAckWait(t *testing.T) {
	nc, js := plainJetStream(t)
	ctx := context.Background()
	id := mesh.Identity{Namespace: requestTestNS, Crew: requestTestCrew}
	if err := natsaccounts.EnsureCrewAssets(ctx, nc, requestTestNS, requestTestCrew, natsaccounts.DefaultAssetLimits()); err != nil {
		t.Fatal(err)
	}
	old := requestConsumerOf(t, js, id).Config
	old.AckWait = oldAckWait
	if _, err := js.UpdateConsumer(ctx, id.RequestStream(), old); err != nil {
		t.Fatalf("setting up the old consumer: %v", err)
	}
	if got := requestConsumerOf(t, js, id).Config.AckWait; got != oldAckWait {
		t.Fatalf("setup: AckWait = %v", got)
	}

	if err := natsaccounts.EnsureRequestConsumer(ctx, nc, id); err != nil {
		t.Fatalf("ensuring over the old consumer: %v", err)
	}
	if got := requestConsumerOf(t, js, id).Config.AckWait; got != natsaccounts.RequestAckWait {
		t.Errorf("AckWait = %v after the ensure, want %v", got, natsaccounts.RequestAckWait)
	}
}
