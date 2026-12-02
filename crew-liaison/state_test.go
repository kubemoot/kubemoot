package main

import (
	"context"
	"encoding/base64"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/crew-liaison/internal/signin"
	"github.com/kubemoot/kubemoot/crew-liaison/internal/tokenstore"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn/natstest"
)

func sealKeys() string {
	return "k1:" + base64.StdEncoding.EncodeToString(make([]byte, 32))
}

func TestShareReplayStaysLocalWithoutASharedStore(t *testing.T) {
	cfg := &signin.DoorConfig{SealKeys: sealKeys()}
	op, _ := tokenstore.Config{Backend: tokenstore.BackendMemory}.Open()
	if err := shareReplay(cfg, op, logr.Discard()); err != nil || cfg.Replay != nil {
		t.Fatalf("memory backend: %v %v", cfg.Replay, err)
	}
	if err := shareReplay(cfg, nil, logr.Discard()); err != nil || cfg.Replay != nil {
		t.Fatalf("no state: %v %v", cfg.Replay, err)
	}
}

func TestShareReplayUsesNATS(t *testing.T) {
	env := natstest.Start(t, natstest.Options{JetStream: true})
	conn, err := env.Config.Connect()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	js, _ := jetstream.New(conn)
	if _, err = js.CreateKeyValue(context.Background(), jetstream.KeyValueConfig{Bucket: "kubemoot_liaison_door",
		History: 1, LimitMarkerTTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
	op, err := tokenstore.Config{Backend: tokenstore.BackendNATS, NATS: env.Config}.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer op.Close()
	cfg := &signin.DoorConfig{SealKeys: sealKeys()}
	if err := shareReplay(cfg, op, logr.Discard()); err != nil || cfg.Replay == nil {
		t.Fatalf("nats backend: %v", err)
	}
	bad := &signin.DoorConfig{SealKeys: "not a key"}
	if err := shareReplay(bad, op, logr.Discard()); err == nil {
		t.Fatal("bad seal keys must fail")
	}
}
