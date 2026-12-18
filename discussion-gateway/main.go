package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-logr/logr"
	"github.com/kubemoot/kubemoot/discussion-gateway/internal/api"
	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
	"github.com/kubemoot/kubemoot/discussion-gateway/internal/grants"
	natsclient "github.com/kubemoot/kubemoot/discussion-gateway/internal/nats"
	"github.com/kubemoot/kubemoot/operator/pkg/httporigin"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
)

func main() {
	ctrl.SetLogger(zap.New(zap.UseDevMode(false)))
	log := ctrl.Log.WithName("main")

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	natsURL := os.Getenv("NATS_URL")

	// Every subject this gateway uses is scoped to its namespace; without one
	// it would publish unscoped subjects, so refuse to start.
	namespace, err := crewscope.NamespaceFromEnvironment()
	if err != nil {
		log.Error(err, "Cannot determine the namespace")
		os.Exit(1)
	}

	// Connect at startup; /ready reports whether the connection is up, so the Service
	// sends requests only to a gateway that can queue and stream them.
	nc := natsclient.NewClient(natsURL)
	if err := nc.Start(); err != nil {
		log.Error(err, "Cannot open the NATS connection", "nats", natsURL)
	}
	defer nc.Close()

	// Graceful shutdown
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// A shutdown ends open streams at once, so their clients reconnect to another
	// gateway and resume instead of waiting out the drain; questions still queue.
	// Browser pages may read a stream only from the origins listed here; empty sends no CORS headers.
	origins, rejected := httporigin.Parse(os.Getenv("ALLOWED_ORIGINS"))
	if len(rejected) > 0 {
		log.Info("Ignoring ALLOWED_ORIGINS entries that are not an exact origin", "entries", rejected)
	}
	settings, err := identity.FromEnv(os.Getenv, kubernetesClient)
	if err != nil {
		log.Error(err, "Cannot set up caller verification; refusing to serve open")
		os.Exit(1)
	}
	handler := api.NewHandler(nc, namespace).AllowOrigins(origins).EndStreamsOn(ctx).
		WithAccess(settings.Authenticator, settings.Authorizer).
		ExposeLabel(exposesLabel(os.Getenv))
	if signer, err := personSigner(os.Getenv, os.ReadFile, namespace); err != nil {
		log.Error(err, "Cannot read the Moot's person assertion key; refusing to serve without it")
		os.Exit(1)
	} else if signer != nil {
		handler.WithPersonSigner(signer)
	}
	if err := withMemoryStore(handler); err != nil {
		log.Error(err, "Cannot reach the Moot's store; refusing to serve without it")
		os.Exit(1)
	}
	// The door serves every crew of its Moot's namespace and knows them: an ask names one that exists
	// and is served, and the crew's own restriction narrows who may ask it.
	dir, err := crewDirectory(namespace)
	if err != nil {
		log.Error(err, "Cannot read the namespace's crews; refusing to serve without them")
		os.Exit(1)
	}
	handler.WithCrews(dir, settings.Restrictor)
	withRecruitments(handler, namespace, log)
	withPeers(ctx, handler, namespace, log)
	leaseSrv := startCredentials(ctx, handler, log)
	mux := http.NewServeMux()
	handler.RegisterRoutes(mux)

	servers := startServers(ctx, log, port, mux)

	<-ctx.Done()
	log.Info("Shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shutdownServers(shutdownCtx, log, servers)
	shutdownLease(shutdownCtx, leaseSrv, log)

	fmt.Println("Stopped")
}

// peersPolicyFileEnv names the file the operator writes the Moot's policy for calls between crews to.
const peersPolicyFileEnv = "PEERS_POLICY_FILE"

// withPeers makes the door answer calls between crews. The calling crew's token is checked with a
// TokenReview for the one audience that is this Moot's door; a door that verifies no one has no one to
// check it with and refuses every call. A call that was running when the door stopped is taken up again.
func withPeers(ctx context.Context, handler *api.Handler, namespace string, log logr.Logger) {
	settings := api.PeerSettings{PolicyFile: os.Getenv(peersPolicyFileEnv)}
	if os.Getenv(identity.EnvEnforce) == identity.EnvTrue {
		client, err := kubernetesClient()
		if err != nil {
			log.Error(err, "Cannot set up the check of calls between crews; refusing to serve open")
			os.Exit(1)
		}
		settings.Verifier = identity.Reviewer{Client: client, Audiences: []string{identity.PeerAudience(namespace)}}
	}
	handler.WithPeers(settings)
	taken, err := handler.ResumePeerCalls(ctx)
	if err != nil {
		log.Error(err, "Could not take up the calls between crews that were running")
		return
	}
	log.Info("Took up calls between crews that were running", "calls", taken)
	standings, err := handler.ResumeStandings(ctx)
	if err != nil {
		log.Error(err, "Could not take up the standing of the conversations that were open")
		return
	}
	log.Info("Took up the standing of conversations that were open", "conversations", standings)
}

// kubernetesClient is the in-cluster client the gateway checks tokens with.
func kubernetesClient() (kubernetes.Interface, error) {
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return nil, err
	}
	return kubernetes.NewForConfig(cfg)
}

// crewDirectory is the namespace's Crews, read from the Kubernetes API.
func crewDirectory(namespace string) (*api.KubeCrews, error) {
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return nil, err
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return api.NewKubeCrews(dyn, namespace), nil
}

// withRecruitments gives the door the namespace's requests for help, or stops it: a door that was meant to let a
// person decide must not serve as if it could not.
func withRecruitments(handler *api.Handler, namespace string, log logr.Logger) {
	store, err := recruitmentStore(namespace)
	if err != nil {
		log.Error(err, "Cannot read the namespace's recruitments; refusing to serve without them")
		os.Exit(1)
	}
	handler.WithRecruitments(store)
}

// recruitmentStore is the namespace's Recruitments, read from the Kubernetes API.
func recruitmentStore(namespace string) (*api.KubeRecruitments, error) {
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return nil, err
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return api.NewKubeRecruitments(dyn, namespace), nil
}

// startCredentials turns on keeping callers' tokens for the turn when a verifier passes them
// to tools, and starts the lease listener when the ServiceAccount allowed to lease is named.
// It returns the lease server, nil when there is none. A bad setting stops the gateway: a
// crew that was meant to pass tokens must not serve as if it did not.
func startCredentials(ctx context.Context, handler *api.Handler, log logr.Logger) *http.Server {
	cfg, err := credentialConfigFromEnv(os.Getenv)
	if err != nil {
		log.Error(err, "Cannot read the credential settings")
		os.Exit(1)
	}
	if !cfg.keepsTokens() && !cfg.leases() {
		return nil
	}
	store := grants.NewMemory(cfg.maxGrants, nil)
	go store.Run(ctx.Done(), sweepInterval)
	if cfg.keepsTokens() {
		handler.WithGrants(store, cfg.issuers)
	}
	if !cfg.leases() {
		log.Info("Keeping callers' tokens for the turn, with no lease listener: " + envBrokerSubject + " is not set")
		return nil
	}
	return serveLeases(cfg, store, handler, log)
}

// serveLeases starts the lease listener, with the connected account lease when the gateway has
// a broker for it. A setting that cannot be used stops the gateway.
func serveLeases(cfg credentialConfig, store grants.Store, handler *api.Handler, log logr.Logger) *http.Server {
	client, err := leaseClient()
	if err != nil {
		log.Error(err, "Cannot set up the lease listener")
		os.Exit(1)
	}
	accounts, owners := accountLeases(cfg, handler, log)
	srv := cfg.leaseServer(store, client, accounts, owners)
	go func() {
		log.Info("Starting the credential lease listener", "port", cfg.internalPort)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error(err, "Lease listener failed")
			os.Exit(1)
		}
	}()
	return srv
}

// accountLeases is the broker client and the owner reader of the connected account lease; nil
// for a gateway that has no broker.
func accountLeases(cfg credentialConfig, handler *api.Handler, log logr.Logger) (
	identity.AccountLeaser, api.OwnerReader) {
	if !cfg.leasesAccounts() {
		return nil, nil
	}
	leaser, err := identity.AccountLeaserFromEnv(os.Getenv)
	if err == nil && leaser != nil {
		var owners api.OwnerReader
		if owners, err = handler.ConversationOwners(); err == nil {
			return leaser, owners
		}
	}
	log.Error(err, "Cannot set up the connected account lease")
	os.Exit(1)
	return nil, nil
}

// shutdownLease stops the lease listener, when there is one.
func shutdownLease(ctx context.Context, srv *http.Server, log logr.Logger) {
	if srv == nil {
		return
	}
	if err := srv.Shutdown(ctx); err != nil {
		log.Error(err, "Lease listener shutdown error")
	}
}

// exposesLabel reports whether the crew tells its agents who is asking, so the gateway stamps a
// caller's label on the questions it queues. Only the exact value "true" turns it on.
func exposesLabel(getenv func(string) string) bool {
	return getenv(identity.EnvExposeLabel) == identity.EnvTrue
}

// personSigner is the door's signer of person assertions, built from the key file the operator
// mounts. It is nil when the environment names no file, and an error when it names one that cannot be
// used: a door meant to sign must not serve as if it did not.
func personSigner(getenv func(string) string, readFile func(string) ([]byte, error), namespace string,
) (*identity.PersonSigner, error) {
	path := getenv(identity.EnvPersonKeyFile)
	if path == "" {
		return nil, nil
	}
	key, err := readFile(path)
	if err != nil {
		return nil, err
	}
	return identity.NewPersonSigner(string(key), namespace, nil)
}

// errNoStoreEnv is the answer when the environment names no Moot store. Every Moot has one, and the
// operator gives its door the address, so a door without it is misconfigured and does not serve.
var errNoStoreEnv = errors.New("the environment names no Moot store")

// withMemoryStore gives the door the Moot's store the environment describes.
func withMemoryStore(h *api.Handler) error {
	store := mootstore.FromEnv(os.Getenv)
	if store == nil {
		return errNoStoreEnv
	}
	h.WithMemoryStore(store)
	return nil
}
