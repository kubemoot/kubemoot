package conformance_test

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/moot-store/conformance"
	"github.com/kubemoot/kubemoot/moot-store/internal/apitest"
	"github.com/kubemoot/kubemoot/moot-store/internal/natsstore"
)

var (
	srv *server.Server
	seq atomic.Int64
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "mootstore-conformance")
	if err != nil {
		panic(err)
	}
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

// natsStore is a fresh NATS-backed store in memory.
func natsStore(t testing.TB) *natsstore.Store {
	t.Helper()
	nc, err := nats.Connect(srv.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("conf%d", seq.Add(1))
	s, err := natsstore.New(context.Background(), nc, natsstore.Options{Prefix: prefix, Memory: true}, apitest.StoreConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// TestNATSStorePassesTheSuite holds the NATS backend, served by the real handler, to the whole suite.
func TestNATSStorePassesTheSuite(t *testing.T) {
	conformance.Run(t, apitest.Serve(t, natsStore(t)).Config)
}

// TestTheSuiteRunsTwiceAgainstOneStore proves a store that holds an earlier run's data is fine.
func TestTheSuiteRunsTwiceAgainstOneStore(t *testing.T) {
	cfg := apitest.Serve(t, natsStore(t)).Config
	conformance.Run(t, cfg)
	conformance.Run(t, cfg)
}

func TestEveryCheckHasADistinctName(t *testing.T) {
	seen := map[string]bool{}
	for _, n := range conformance.Names() {
		if n == "" || seen[n] {
			t.Errorf("check name %q is empty or repeated", n)
		}
		seen[n] = true
	}
}
