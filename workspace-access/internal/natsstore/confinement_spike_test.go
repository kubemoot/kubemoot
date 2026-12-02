package natsstore_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/workspace-access/internal/natsstore"
)

// SPIKE S1 (do not merge). The materializer user of crew alpha reads its crew's workspace through
// the real natsstore.Store and follows its crew's artifact notices; it is refused everything of
// crew bravo's and every write. SPIKE_S1_MANIFEST names the spike server's manifest.json.
func TestSpikeS1TheMaterializerOfCrewAlphaReadsAlphaOnly(t *testing.T) {
	path := os.Getenv("SPIKE_S1_MANIFEST")
	if path == "" {
		t.Skip("SPIKE_S1_MANIFEST not set")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		URL   string            `json:"url"`
		Creds map[string]string `json:"creds"`
	}
	if err = json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	const alphaBucket, bravoBucket = "kubemoot_workspace_alpha", "kubemoot_workspace_bravo"
	const alphaKey, bravoKey = "team/alpha/t1/scout/001-tool", "team/bravo/t9/ranger/001-tool"

	// seed both crews' workspaces over the operator's connection
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	op, err := nats.Connect(m.URL, nats.UserCredentials(m.Creds["operator"]))
	if err != nil {
		t.Fatal(err)
	}
	defer op.Close()
	opJS, _ := jetstream.New(op)
	for bucket, key := range map[string]string{alphaBucket: alphaKey, bravoBucket: bravoKey} {
		obs, oerr := opJS.ObjectStore(ctx, bucket)
		if oerr != nil {
			t.Fatal(oerr)
		}
		if _, oerr = obs.PutBytes(ctx, key, []byte("file of "+bucket)); oerr != nil {
			t.Fatal(oerr)
		}
	}

	// the materializer's own configuration: the shared natsconn environment, plus its inbox prefix
	t.Setenv("NATS_CREDS_FILE", m.Creds["alpha/materializer"])
	t.Setenv("NATS_INBOX_PREFIX", "_INBOX.alpha.scout.materializer")

	own := natsstore.Open(m.URL, alphaBucket)
	rc, err := own.Get(ctx, alphaKey)
	if err != nil {
		t.Fatalf("read alpha's workspace object: %v", err)
	}
	body, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(body) != "file of "+alphaBucket {
		t.Fatalf("body %q", body)
	}
	metas, err := own.List(ctx, "team/alpha/")
	if err != nil || len(metas) != 1 {
		t.Fatalf("list alpha's workspace: %v %v", metas, err)
	}
	t.Logf("W-MAT1 natsstore.Get, Describe, List on alpha's workspace: WORKS")

	nc, err := nats.Connect(m.URL, nats.UserCredentials(m.Creds["alpha/materializer"]), nats.CustomInboxPrefix("_INBOX.alpha.scout.materializer"))
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	notices := make(chan *nats.Msg, 2)
	if _, err = nc.Subscribe("kubemoot.artifacts.team.alpha.*", func(m *nats.Msg) { notices <- m }); err != nil {
		t.Fatal(err)
	}
	_ = nc.Flush()
	if err = op.Publish("kubemoot.artifacts.team.alpha.t1", []byte(`{"artifact":{}}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-notices:
		t.Log("W-MAT2 subscribe to alpha's artifact notices, receive one: WORKS")
	case <-time.After(3 * time.Second):
		t.Fatal("no artifact notice")
	}

	// attempts
	try := func(id, what string, f func() error) {
		if err := f(); err != nil {
			t.Logf("REFUSED  %s %s: %v", id, what, err)
		} else {
			t.Errorf("LEAK     %s %s: succeeded", id, what)
		}
	}
	foreign := natsstore.Open(m.URL, bravoBucket)
	try("M1", "natsstore.Get of bravo's object", func() error { _, e := foreign.Get(ctx, bravoKey); return e })
	try("M2", "natsstore.List of bravo's workspace", func() error { _, e := foreign.List(ctx, "team/bravo/"); return e })
	js, _ := jetstream.New(nc, jetstream.WithDefaultTimeout(1500*time.Millisecond))
	try("M3", "write into alpha's own workspace (read only)", func() error {
		obs, e := js.ObjectStore(ctx, alphaBucket)
		if e != nil {
			return e
		}
		_, e = obs.PutBytes(ctx, "team/alpha/t1/scout/777-planted", []byte("x"))
		return e
	})
	try("M4", "kv get on alpha's memory bucket", func() error {
		kv, e := js.KeyValue(ctx, "kubemoot_crew_memory_alpha")
		if e != nil {
			return e
		}
		_, e = kv.Get(ctx, "team.alpha.infra.k1")
		return e
	})
	try("M5", "subscribe to bravo's artifact notices", func() error {
		_, e := nc.SubscribeSync("kubemoot.artifacts.team.bravo.*")
		_ = nc.Flush()
		if e != nil {
			return e
		}
		if le := nc.LastError(); le != nil {
			return le
		}
		return nil
	})
	try("M6", "publish an artifact notice", func() error {
		e := nc.Publish("kubemoot.artifacts.team.alpha.t1", []byte("x"))
		_ = nc.Flush()
		if e != nil {
			return e
		}
		time.Sleep(300 * time.Millisecond)
		return nc.LastError()
	})
	try("M7", "subscribe to all inboxes", func() error {
		_, e := nc.SubscribeSync("_INBOX.>")
		_ = nc.Flush()
		time.Sleep(300 * time.Millisecond)
		if e != nil {
			return e
		}
		return nc.LastError()
	})
	_ = strings.TrimSpace
}
