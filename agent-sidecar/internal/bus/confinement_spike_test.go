package bus_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	kbus "github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"

	"github.com/kubemoot/kubemoot/agent-sidecar/internal/bus"
)

// SPIKE S1 (do not merge). The sidecar user of crew alpha runs the real Publisher and binds its
// durable consumer the way Runner.bind does, then attempts crew bravo's assets. It runs against
// the spike server (operator/cmd/spike-s1-nats -layout crew); SPIKE_S1_MANIFEST names its manifest.

type spikeManifest struct {
	URL   string            `json:"url"`
	Creds map[string]string `json:"creds"`
}

func spikeConnect(t *testing.T, m spikeManifest, key, inbox string) *nats.Conn {
	t.Helper()
	opts := []nats.Option{nats.UserCredentials(m.Creds[key]), nats.NoReconnect(), nats.Timeout(5 * time.Second)}
	if inbox != "" {
		opts = append(opts, nats.CustomInboxPrefix(inbox))
	}
	nc, err := nats.Connect(m.URL, opts...)
	if err != nil {
		t.Fatalf("connect %s: %v", key, err)
	}
	t.Cleanup(nc.Close)
	return nc
}

func TestSpikeS1TheSidecarOfCrewAlphaIsConfinedToCrewAlpha(t *testing.T) {
	path := os.Getenv("SPIKE_S1_MANIFEST")
	if path == "" {
		t.Skip("SPIKE_S1_MANIFEST not set")
	}
	t.Setenv(mesh.PerCrewAssetsEnv, "true")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m spikeManifest
	if err = json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	alpha := mesh.Identity{Namespace: "team", Crew: "alpha", Agent: "scout", Role: "coordinator", Channels: []string{"analysis"}}
	bravo := mesh.Identity{Namespace: "team", Crew: "bravo", Agent: "ranger", Role: "coordinator", Channels: []string{"analysis"}}

	op := spikeConnect(t, m, "operator", "")
	nc := spikeConnect(t, m, "alpha/sidecar", alpha.InboxPrefix(mesh.ComponentSidecar))
	js, err := nc.JetStream(nats.MaxWait(1500 * time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	opJS, _ := op.JetStream()

	// --- alpha's own work, through the real Publisher ---
	pub := &bus.Publisher{Conn: nc, JS: js, ID: alpha, Role: "coordinator", Harness: "spike"}
	if err = pub.Lifecycle(context.Background(), kbus.DiscussionMessageMessageType("waking")); err != nil {
		t.Fatalf("lifecycle: %v", err)
	}
	if err = pub.Signal(context.Background(), bus.Thread{ID: "t1", Channel: "broadcast"}, kbus.DiscussionMessageMessageType("agree"), "ok", nil); err != nil {
		t.Fatalf("signal: %v", err)
	}
	if err = pub.WriteHeartbeat(bus.Heartbeat{NATS: true, HarnessReady: true, Interval: 30 * time.Second}); err != nil {
		t.Fatalf("heartbeat (kv put on the crew's state bucket): %v", err)
	}
	if err = nc.Flush(); err != nil {
		t.Fatal(err)
	}
	si, err := opJS.StreamInfo(alpha.CrewDiscussStream())
	if err != nil || si.State.Msgs < 1 {
		t.Fatalf("the signal reached alpha's stream: %v %+v", err, si)
	}
	t.Logf("W-SC1 sidecar Publisher: lifecycle publish, signal publish (captured by %s, %d msgs), heartbeat kv put: WORKS",
		alpha.CrewDiscussStream(), si.State.Msgs)

	got := make(chan *nats.Msg, 4)
	sub, err := js.Subscribe(alpha.DiscussWildcard(), func(m *nats.Msg) { got <- m },
		nats.Bind(alpha.CrewDiscussStream(), alpha.ConsumerName()), nats.ManualAck())
	if err != nil {
		t.Fatalf("bind the sidecar's durable consumer: %v", err)
	}
	defer sub.Unsubscribe()
	if _, err = opJS.Publish("kubemoot.discuss.team.alpha.broadcast.t2", []byte(`{"threadId":"t2"}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-got:
		if err = m.Ack(); err != nil {
			t.Fatalf("ack: %v", err)
		}
		t.Logf("W-SC2 sidecar binds its durable push consumer, receives and acks: WORKS (%s)", m.Subject)
	case <-time.After(5 * time.Second):
		t.Fatal("no delivery to the bound consumer")
	}

	// --- attempts on bravo ---
	var refused, leaked []string
	try := func(id, what string, f func() (string, error)) {
		out, err := f()
		switch {
		case err != nil:
			refused = append(refused, fmt.Sprintf("%s %s: %v", id, what, err))
		case out != "":
			leaked = append(leaked, fmt.Sprintf("%s %s: %s", id, what, out))
		default:
			refused = append(refused, fmt.Sprintf("%s %s: nothing returned", id, what))
		}
	}
	try("S1", "bind bravo's sidecar consumer", func() (string, error) {
		_, err := js.Subscribe(bravo.DiscussWildcard(), func(*nats.Msg) {}, nats.Bind(bravo.CrewDiscussStream(), bravo.ConsumerName()))
		return "bound", err
	})
	try("S2", "consumer info on bravo's stream", func() (string, error) {
		ci, err := js.ConsumerInfo(bravo.CrewDiscussStream(), bravo.ConsumerName())
		if err != nil {
			return "", err
		}
		return ci.Name, nil
	})
	try("S3", "kv get of bravo's heartbeat key", func() (string, error) {
		kv, err := js.KeyValue(bravo.CrewStateBucket())
		if err != nil {
			return "", err
		}
		e, err := kv.Get(bravo.HeartbeatKey())
		if err != nil {
			return "", err
		}
		return string(e.Value()), nil
	})
	try("S4", "kv keys of alpha's own state bucket (the list the sidecar can reach)", func() (string, error) {
		kv, err := js.KeyValue(alpha.CrewStateBucket())
		if err != nil {
			return "", err
		}
		keys, err := kv.Keys()
		if err != nil {
			return "", err
		}
		for _, k := range keys {
			if strings.Contains(k, "ranger") {
				return strings.Join(keys, ","), nil
			}
		}
		return "", nil
	})
	try("S5", "publish a signal onto bravo's discussion subject", func() (string, error) {
		_, err := js.Publish("kubemoot.discuss.team.bravo.broadcast.forged", []byte("x"))
		return "published", err
	})
	try("S6", "create a bucket (CreateKeyValue, what stateBucket falls back to)", func() (string, error) {
		_, err := js.CreateKeyValue(&nats.KeyValueConfig{Bucket: "stolen"})
		return "created", err
	})
	try("S7", "subscribe to _INBOX.>", func() (string, error) {
		s, err := nc.SubscribeSync("_INBOX.>")
		if err != nil {
			return "", err
		}
		_ = nc.Flush()
		if err = nc.LastError(); err != nil {
			return "", err
		}
		_ = s.Unsubscribe()
		return "subscribed", nil
	})
	try("S8", "read bravo's object store", func() (string, error) {
		_, err := js.ObjectStore("kubemoot_workspace_bravo")
		return "bound", err
	})
	if _, err = js.ObjectStore(alpha.CrewWorkspaceBucket()); err != nil {
		t.Errorf("the sidecar binds its own crew's workspace: %v", err)
	} else {
		t.Log("W-SC3 sidecar binds alpha's own workspace object store: WORKS")
	}
	for _, r := range refused {
		t.Log("REFUSED ", r)
	}
	for _, l := range leaked {
		t.Error("LEAK    ", l)
	}
}
