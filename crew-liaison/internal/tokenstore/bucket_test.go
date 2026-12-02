package tokenstore_test

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"
)

// makeBucket creates a bucket the way the operator does for the liaison: per-value expiry on, the
// longest life of any value as the bucket's own. The liaison never creates one.
func makeBucket(t *testing.T, cfg natsconn.Config, name string, maxTTL time.Duration) {
	t.Helper()
	conn, err := cfg.Connect()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	js, err := jetstream.New(conn)
	if err != nil {
		t.Fatal(err)
	}
	_, err = js.CreateKeyValue(context.Background(), jetstream.KeyValueConfig{Bucket: name, History: 1, TTL: maxTTL,
		LimitMarkerTTL: time.Minute, MaxValueSize: 16 << 10, MaxBytes: 64 << 20, Storage: jetstream.FileStorage})
	if err != nil {
		t.Fatal(err)
	}
}
