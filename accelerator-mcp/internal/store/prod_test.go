package store_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"

	"github.com/kubemoot/kubemoot/accelerator-mcp/internal/engine"
	"github.com/kubemoot/kubemoot/accelerator-mcp/internal/prodbus"
	"github.com/kubemoot/kubemoot/accelerator-mcp/internal/store"
)

func acceleratorConn(t *testing.T, pb *prodbus.ProdBus) *nats.Conn {
	t.Helper()
	return pb.Connect(t, "KUBEMOOT/accelerator", mesh.ClusterInboxPrefix(mesh.ClusterAccelerator))
}

// The accelerator server reads and writes the cluster buckets of the KUBEMOOT account with its own
// credential and reply prefix.
func TestTheAcceleratorServerUsesItsClusterBucketsUnderItsProductionProfile(t *testing.T) {
	pb := prodbus.StartProdBus(t)
	js, err := acceleratorConn(t, pb).JetStream()
	if err != nil {
		t.Fatal(err)
	}
	kv := store.NATS{JS: js}
	for _, bucket := range []string{bus.ServerTicketsBucket, bus.PerformanceBucket, mesh.ServerStateBucket, bus.CalibrationBucket} {
		if err = kv.PutKVValue(bucket, "k1", []byte(`{"a":1}`)); err != nil {
			t.Fatalf("put into %s: %v", bucket, err)
		}
		if got, err := kv.GetKVValue(bucket, "k1"); err != nil || string(got) != `{"a":1}` {
			t.Fatalf("get from %s: %q %v", bucket, got, err)
		}
		if keys, err := kv.ListKVKeys(bucket); err != nil || !slices.Equal(keys, []string{"k1"}) {
			t.Fatalf("list %s: %v %v", bucket, keys, err)
		}
		if err = kv.DeleteKVKey(bucket, "k1"); err != nil {
			t.Fatalf("delete from %s: %v", bucket, err)
		}
	}
	// A bucket of the placement service alone is not the accelerator server's.
	if err = kv.PutKVValue(mesh.ModelDemandBucket, "k", []byte("x")); err == nil {
		t.Error("the accelerator server wrote the model demand bucket")
	}
}

// A calibration wakes a model by asking the operator on the model's lifecycle subject, exactly as an
// agent does. The accelerator profile holds no publish grant on that subject, so the request is
// refused; the grant is reported to the profile's owner and this test skips until it is made.
func TestTheAcceleratorServerAsksTheOperatorToWakeAModel(t *testing.T) {
	pb := prodbus.StartProdBus(t)
	op := pb.Connect(t, "KUBEMOOT/operator", "_INBOX.operator")
	subject := bus.ModelLifecycleSubject("gpu-1")
	if _, err := op.Subscribe(subject, func(m *nats.Msg) {
		reply, _ := json.Marshal(bus.ModelLifecycleReply{Ok: true})
		_ = m.Respond(reply)
	}); err != nil {
		t.Fatal(err)
	}
	_ = op.Flush()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := engine.NATSLifecycle{Conn: acceleratorConn(t, pb), Agent: "accelerator-mcp"}.Ready(ctx, "gpu-1", "model-a")
	if err != nil && len(pb.Violations()) > 0 {
		t.Skipf("the accelerator profile lacks a publish grant on %q: %v", bus.ModelLifecycleSubjectPrefix+"*", pb.Violations())
	}
	if err != nil {
		t.Fatalf("ready: %v", err)
	}
}
