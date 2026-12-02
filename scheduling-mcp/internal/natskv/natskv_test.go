package natskv

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
)

const bucket = "kubemoot_scheduled_alpha"

func jetStream(t *testing.T) nats.JetStreamContext {
	t.Helper()
	s, err := server.NewServer(&server.Options{Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(10 * time.Second) {
		t.Fatal("no nats server")
	}
	t.Cleanup(func() { s.Shutdown(); s.WaitForShutdown() })
	nc, err := nats.Connect(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	return js
}

func fastWaits(t *testing.T, n int) {
	t.Helper()
	f, a := firstWait, attempts
	firstWait, attempts = time.Millisecond, n
	t.Cleanup(func() { firstWait, attempts = f, a })
}

func operatorsBucket(t *testing.T) (*KV, context.Context) {
	t.Helper()
	js := jetStream(t)
	if _, err := js.CreateKeyValue(&nats.KeyValueConfig{Bucket: bucket}); err != nil {
		t.Fatal(err)
	}
	return New(js, bucket), context.Background()
}

func TestTheOperatorsBucketPutsGetsAndDeletes(t *testing.T) {
	kv, ctx := operatorsBucket(t)
	if err := kv.Put(ctx, "a", []byte("v-a")); err != nil {
		t.Fatal(err)
	}
	if got, err := kv.Get(ctx, "a"); err != nil || string(got) != "v-a" {
		t.Fatalf("get a: %q %v", got, err)
	}
	if got, err := kv.Get(ctx, "missing"); err != nil || got != nil {
		t.Fatalf("a record that is not there is nil, nil: %q %v", got, err)
	}
	if err := kv.Delete(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if got, _ := kv.Get(ctx, "a"); got != nil {
		t.Fatalf("a deleted record reads as absent, got %q", got)
	}
}

func TestTheOperatorsBucketListsItsKeys(t *testing.T) {
	kv, ctx := operatorsBucket(t)
	if keys, err := kv.Keys(ctx); err != nil || len(keys) != 0 {
		t.Fatalf("an empty bucket has no keys: %v %v", keys, err)
	}
	for _, k := range []string{"a", "b"} {
		if err := kv.Put(ctx, k, []byte("v-"+k)); err != nil {
			t.Fatal(err)
		}
	}
	keys, err := kv.Keys(ctx)
	slices.Sort(keys)
	if err != nil || !slices.Equal(keys, []string{"a", "b"}) {
		t.Fatalf("keys: %v %v", keys, err)
	}
}

func TestAMissingBucketIsNeverCreated(t *testing.T) {
	js := jetStream(t)
	fastWaits(t, 3)
	kv := New(js, bucket)
	if err := kv.Put(context.Background(), "a", []byte("v")); err == nil {
		t.Fatal("a write into a bucket the operator has not created must fail")
	}
	if _, err := kv.Keys(context.Background()); err == nil {
		t.Fatal("listing a bucket that is not there must fail, not read as empty")
	}
	if _, err := js.KeyValue(bucket); err == nil {
		t.Fatal("the store created the bucket")
	}
}

func TestABucketCreatedWhileWaitingIsBound(t *testing.T) {
	js := jetStream(t)
	fastWaits(t, 200)
	go func() {
		time.Sleep(30 * time.Millisecond)
		_, _ = js.CreateKeyValue(&nats.KeyValueConfig{Bucket: bucket})
	}()
	if err := New(js, bucket).Put(context.Background(), "a", []byte("v")); err != nil {
		t.Fatalf("the bucket appeared during the wait: %v", err)
	}
}
