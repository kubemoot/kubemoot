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
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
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
	signer, verifier, err := devDoor()
	if err != nil {
		return err
	}
	h := api.New(s, devCallers(), slog.New(slog.NewTextHandler(os.Stderr, nil)), api.WithPersonAssertions(verifier))
	return (&http.Server{Handler: devMux(h, signer), ReadHeaderTimeout: 10 * time.Second}).Serve(ln)
}

// devDoor is the door's key pair for the development store: the signer mints the assertions a test
// forwards, the verifier is the store's.
func devDoor() (*identity.PersonSigner, *identity.PersonVerifier, error) {
	priv, pub, err := identity.PersonKeyPair()
	if err != nil {
		return nil, nil, err
	}
	signer, err := identity.NewPersonSigner(priv, devNamespace, nil)
	if err != nil {
		return nil, nil, err
	}
	verifier, err := identity.NewPersonVerifier([]string{pub}, devNamespace, nil)
	return signer, verifier, err
}

// devAssertion answers GET /dev/assertion?principal=&conversation=&ttl= (a Go duration, default the longest an
// assertion may live) with a door's assertion, standing
// in for the door in a test of a caller. The real store has no such route.
func devAssertion(signer *identity.PersonSigner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		life := identity.PersonAssertionMaxLifetime
		if raw := r.URL.Query().Get("ttl"); raw != "" {
			d, perr := time.ParseDuration(raw)
			if perr != nil {
				http.Error(w, perr.Error(), http.StatusBadRequest)
				return
			}
			life = d
		}
		tok, err := signer.Assert(r.URL.Query().Get("principal"), r.URL.Query().Get("conversation"),
			time.Now().Add(life))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(tok))
	}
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

// devMux serves the store's API, its probes and the development door.
func devMux(h http.Handler, signer *identity.PersonSigner) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/v1/", h)
	mux.Handle("/healthz", h)
	mux.Handle("/readyz", h)
	mux.HandleFunc("GET /dev/assertion", devAssertion(signer))
	return mux
}
