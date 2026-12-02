package natsstore

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

func bindJetStream(t *testing.T) jetstream.JetStream {
	t.Helper()
	js, err := jetstream.New(testConn(t))
	if err != nil {
		t.Fatal(err)
	}
	return js
}

// testConn starts a JetStream server and returns a connection to it.
func testConn(t *testing.T) *nats.Conn {
	t.Helper()
	srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(),
		NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	srv.Start()
	t.Cleanup(srv.Shutdown)
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("no server")
	}
	nc, err := nats.Connect(srv.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	return nc
}

// In bind mode the crews are the "crew.<name>" keys of the meta bucket.
func TestBindModeListsTheCrewsFromMeta(t *testing.T) {
	js := bindJetStream(t)
	ctx := context.Background()
	meta, err := js.CreateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: bus.MootStoreName(bus.MootStorePrefix, "meta")})
	if err != nil {
		t.Fatal(err)
	}
	for _, crew := range []string{"alpha", "bravo"} {
		if _, err = meta.Put(ctx, bus.MootStoreCrewKeyPrefix+crew, []byte(crew)); err != nil {
			t.Fatal(err)
		}
	}
	s := &Store{js: js, opt: Options{Prefix: DefaultPrefix, Bind: true}, meta: meta}
	if crews, err := s.crewNames(ctx); err != nil || len(crews) != 2 {
		t.Fatalf("crews %v %v", crews, err)
	}
}

// The store's stream names are the ones the operator makes and grants.
func TestTheStoresStreamNamesAreTheOperators(t *testing.T) {
	if got := DefaultPrefix + "_turns"; got != bus.MootStoreStream("turns") {
		t.Errorf("the store's turns stream %s is not the operator's %s", got, bus.MootStoreStream("turns"))
	}
	if got := DefaultPrefix + ".audit.>"; got != bus.MootStoreSubject("audit") {
		t.Errorf("the store's audit subject %s is not the operator's", got)
	}
}
