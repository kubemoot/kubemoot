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

	"github.com/kubemoot/kubemoot/moot-store/internal/natsstore"
	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/moot-store/internal/store/contract"
)

var (
	srv *server.Server
	seq atomic.Int64
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "mootstore-nats")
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

func open(t testing.TB, prefix string, cfg store.Config) (*natsstore.Store, *nats.Conn) {
	t.Helper()
	nc, err := nats.Connect(srv.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	s, err := natsstore.New(context.Background(), nc, natsstore.Options{Prefix: prefix, Memory: true}, cfg)
	if err != nil {
		nc.Close()
		t.Fatal(err)
	}
	return s, nc
}

func uniquePrefix() string { return fmt.Sprintf("t%d", seq.Add(1)) }

// TestContract runs the one contract suite against the NATS store.
func TestContract(t *testing.T) {
	contract.Run(t, func(t *testing.T, cfg store.Config) store.Store {
		s, _ := open(t, uniquePrefix(), cfg)
		return s
	})
}

func TestDimensionIsPinned(t *testing.T) {
	prefix := uniquePrefix()
	contract.RunPinned(t, func(cfg store.Config) (store.Store, error) {
		nc, err := nats.Connect(srv.ClientURL())
		if err != nil {
			return nil, err
		}
		return natsstore.New(context.Background(), nc, natsstore.Options{Prefix: prefix, Memory: true}, cfg)
	})
}
