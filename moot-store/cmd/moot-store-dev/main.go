// Command moot-store-dev is the store for tests of its callers: an embedded
// NATS server, the NATS store in memory storage, and a fixed token for each
// kind of caller. It listens on a loopback port it prints, and it is never
// built into an image. The agent runtime's integration test starts it.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/moot-store/internal/api"
	"github.com/kubemoot/kubemoot/moot-store/internal/natsstore"
	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/moot-store/internal/workload"
)

// devNamespace is the namespace of the development callers.
const devNamespace = "dev"

func main() {
	people := flag.Bool("people", true, "store.people")
	flag.Parse()
	if err := run(*people); err != nil {
		fmt.Fprintln(os.Stderr, "moot-store-dev:", err)
		os.Exit(1)
	}
}

func run(people bool) error {
	dir, err := os.MkdirTemp("", "moot-store-dev")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ns, err := server.NewServer(&server.Options{JetStream: true, StoreDir: dir, Port: -1, NoLog: true, NoSigs: true})
	if err != nil {
		return err
	}
	go ns.Start()
	if !ns.ReadyForConnections(10 * time.Second) {
		return fmt.Errorf("the embedded NATS server did not start")
	}
	defer ns.Shutdown()
	nc, err := nats.Connect(ns.ClientURL())
	if err != nil {
		return err
	}
	cfg := store.Config{People: people, HashKey: []byte("moot-store-dev-key-0123456789"), VectorDim: 3,
		ConversationRetention: 30 * 24 * time.Hour, PersonFactRetention: 30 * 24 * time.Hour}
	s, err := natsstore.New(context.Background(), nc, natsstore.Options{Memory: true}, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	fmt.Printf("NATS %s\n", ns.ClientURL())
	fmt.Printf("LISTENING http://%s\n", ln.Addr())
	h := api.New(s, devCallers(), slog.New(slog.NewTextHandler(os.Stderr, nil)))
	return (&http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}).Serve(ln)
}

// devCallers are the fixed tokens a test sends: one runtime per crew, a
// gateway and an operator.
func devCallers() workload.StaticVerifier {
	agent := func(crew string) workload.Workload {
		return workload.Workload{Namespace: devNamespace, ServiceAccount: crew, Component: workload.AgentRuntime, Crew: crew}
	}
	return workload.StaticVerifier{
		"token-agent-alpha": agent("alpha"),
		"token-agent-bravo": agent("bravo"),
		"token-gateway":     {Namespace: devNamespace, ServiceAccount: "gateway", Component: workload.Gateway},
		"token-operator":    {Namespace: "kubemoot-system", ServiceAccount: "operator", Component: workload.Operator},
	}
}
