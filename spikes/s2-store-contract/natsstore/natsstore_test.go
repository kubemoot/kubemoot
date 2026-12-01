package natsstore_test

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/spikes/s2-store-contract/natsstore"
	"github.com/kubemoot/kubemoot/spikes/s2-store-contract/store"
	"github.com/kubemoot/kubemoot/spikes/s2-store-contract/store/contract"
)

var (
	srv *server.Server
	seq atomic.Int64
)

func TestMain(m *testing.M) {
	dir, _ := os.MkdirTemp("", "s2nats")
	var err error
	srv, err = server.NewServer(&server.Options{JetStream: true, StoreDir: dir, Port: -1, NoLog: true, NoSigs: true})
	if err != nil {
		panic(err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(10 * time.Second) {
		panic("nats not ready")
	}
	code := m.Run()
	srv.Shutdown()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func TestContract(t *testing.T) {
	contract.Run(t, func(t *testing.T, cfg store.Config) store.Store {
		nc, err := nats.Connect(srv.ClientURL())
		if err != nil {
			t.Fatal(err)
		}
		s, err := natsstore.New(context.Background(), nc, fmt.Sprintf("t%d", seq.Add(1)), cfg)
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}

// TestSemanticGap records what the declared capability means: with no word in
// common, the NATS implementation finds nothing, however close the meaning.
func TestSemanticGap(t *testing.T) {
	nc, _ := nats.Connect(srv.ClientURL())
	s, err := natsstore.New(context.Background(), nc, fmt.Sprintf("gap%d", seq.Add(1)), store.Config{People: true, HashKey: []byte("k"), VectorDim: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	moot := store.ScopeRef{Scope: store.ScopeMoot}
	if _, err := s.Write(context.Background(), moot, store.Fact{ID: "auto", Text: "The automobile needs service every spring", Vector: []float32{1, 0, 0}}); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Recall(context.Background(), moot, store.RecallQuery{Text: "my car", Vector: []float32{1, 0, 0}, K: 1})
	if err != nil || len(hits) != 0 {
		t.Fatalf("word overlap cannot find a synonym: %v %v", hits, err)
	}
}
