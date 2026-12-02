// Command moot-store is the Moot store service: one per Moot, the one place
// that owns the schema and the data rule for conversations, memory and records.
// The discussion gateway, the operator and the agent runtime call it over a
// small authenticated API.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/kubemoot/kubemoot/moot-store/internal/api"
	"github.com/kubemoot/kubemoot/moot-store/internal/config"
	"github.com/kubemoot/kubemoot/moot-store/internal/natsstore"
	"github.com/kubemoot/kubemoot/moot-store/internal/pgstore"
	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/moot-store/internal/sweep"
	"github.com/kubemoot/kubemoot/moot-store/internal/version"
	"github.com/kubemoot/kubemoot/moot-store/internal/workload"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("moot-store stopped", "error", err.Error())
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.OS()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	verifier, err := newVerifier(cfg.CallersFile)
	if err != nil {
		return err
	}
	go sweep.Run(ctx, s, cfg.SweepInterval, log)
	log.Info("moot-store starting", "version", version.Version, "backend", cfg.Backend, "addr", cfg.Addr,
		"people", cfg.Store.People, "semanticRecall", s.Capabilities().SemanticRecall)
	opts, err := personOptions(cfg, log)
	if err != nil {
		return err
	}
	return serve(ctx, cfg, api.New(s, verifier, log, opts...))
}

// personOptions turns the door's public keys into the check on an agent runtime's person scope.
// With no key the store runs and refuses every runtime's person request: it never takes a
// runtime's word for who a person is.
func personOptions(cfg config.Settings, log *slog.Logger) ([]api.Option, error) {
	if len(cfg.PersonKeys) == 0 {
		log.Warn("no person assertion key: an agent runtime has no person scope")
		return nil, nil
	}
	v, err := identity.NewPersonVerifier(cfg.PersonKeys, cfg.Namespace, nil)
	if err != nil {
		return nil, err
	}
	return []api.Option{api.WithPersonAssertions(v)}, nil
}

func openStore(ctx context.Context, cfg config.Settings) (store.Store, error) {
	if cfg.Backend == config.BackendPostgres {
		return pgstore.New(ctx, cfg.PostgresDSN, cfg.Store)
	}
	nc, err := natsconn.FromEnv(os.Getenv).Connect(nats.Name("moot-store"), nats.RetryOnFailedConnect(true),
		nats.ReconnectWait(2*time.Second), nats.MaxReconnects(-1))
	if err != nil {
		return nil, err
	}
	return natsstore.New(ctx, nc, natsstore.Options{Bind: true}, cfg.Store)
}

func newVerifier(callersFile string) (workload.WorkloadVerifier, error) {
	reg, err := workload.LoadRegistry(callersFile)
	if err != nil {
		return nil, err
	}
	kc, err := rest.InClusterConfig()
	if err != nil {
		return nil, err
	}
	client, err := kubernetes.NewForConfig(kc)
	if err != nil {
		return nil, err
	}
	return workload.TokenReviewVerifier{Reviewer: workload.NewTokenReviewer(client), Registry: reg}, nil
}

func serve(ctx context.Context, cfg config.Settings, h http.Handler) error {
	srv := &http.Server{
		Addr: cfg.Addr, Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second,
	}
	errc := make(chan error, 1)
	go func() {
		if cfg.TLSCertFile != "" {
			errc <- srv.ListenAndServeTLS(cfg.TLSCertFile, cfg.TLSKeyFile)
			return
		}
		errc <- srv.ListenAndServe()
	}()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
