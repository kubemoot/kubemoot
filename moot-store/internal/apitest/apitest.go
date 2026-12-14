// Package apitest serves a store over the real HTTP handler with the four callers the conformance suite
// expects and a door whose assertions it can sign, so one suite runs against any backend.
package apitest

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/conformance"
	"github.com/kubemoot/kubemoot/moot-store/internal/api"
	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/moot-store/internal/workload"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// The callers' tokens and crews.
const (
	TokenCrewA   = "token-crew-a"
	TokenCrewB   = "token-crew-b"
	TokenGateway = "token-gateway"
	TokenOper    = "token-operator"
	CrewA        = "conf-a"
	CrewB        = "conf-b"
	namespace    = "conformance"
)

// StoreConfig is the store configuration the suite expects: people on, a pinned vector dimension.
func StoreConfig() store.Config {
	return store.Config{People: true, HashKey: []byte("conformance-key-0123456789"), VectorDim: 3,
		ConversationRetention: time.Hour, PersonFactRetention: time.Hour}
}

// Callers is the registry the suite's tokens resolve through.
func Callers() workload.StaticVerifier {
	agent := func(crew string) workload.Workload {
		return workload.Workload{Namespace: namespace, ServiceAccount: crew, Component: workload.AgentRuntime, Crew: crew}
	}
	return workload.StaticVerifier{
		TokenCrewA:   agent(CrewA),
		TokenCrewB:   agent(CrewB),
		TokenGateway: {Namespace: namespace, ServiceAccount: "gateway", Component: workload.Gateway},
		TokenOper:    {Namespace: "kubemoot-system", ServiceAccount: "operator", Component: workload.Operator},
	}
}

// Served is a running store API and the suite's configuration for it.
type Served struct {
	Config conformance.Config
	// Signer signs the door's assertions the store accepts.
	Signer *identity.PersonSigner
}

type options struct {
	wrap     func(http.Handler) http.Handler
	verifier workload.WorkloadVerifier
	noKey    bool
}

// Option changes what is served, so a test can serve a store that is wrong.
type Option func(*options)

// Wrapping puts a handler in front of the store's API.
func Wrapping(w func(http.Handler) http.Handler) Option { return func(o *options) { o.wrap = w } }

// WithCallers replaces the registry of callers.
func WithCallers(v workload.WorkloadVerifier) Option { return func(o *options) { o.verifier = v } }

// WithoutDoorKey serves a store that was never given the door's key.
func WithoutDoorKey() Option { return func(o *options) { o.noKey = true } }

// Serve starts the API over s and returns the suite's configuration for it. The server ends with the test.
func Serve(t testing.TB, s store.Store, opts ...Option) Served {
	t.Helper()
	o := options{verifier: Callers()}
	for _, f := range opts {
		f(&o)
	}
	priv, pub, err := identity.PersonKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	signer, err := identity.NewPersonSigner(priv, namespace, nil)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := identity.NewPersonVerifier([]string{pub}, namespace, nil)
	if err != nil {
		t.Fatal(err)
	}
	var apiOpts []api.Option
	if !o.noKey {
		apiOpts = append(apiOpts, api.WithPersonAssertions(verifier))
	}
	var h http.Handler = api.New(s, o.verifier, slog.New(slog.NewTextHandler(io.Discard, nil)), apiOpts...)
	if o.wrap != nil {
		h = o.wrap(h)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return Served{Signer: signer, Config: conformance.Config{
		URL:       ts.URL,
		CrewA:     conformance.Caller{Token: TokenCrewA, Crew: CrewA},
		CrewB:     conformance.Caller{Token: TokenCrewB, Crew: CrewB},
		Gateway:   TokenGateway,
		Operator:  TokenOper,
		Assertion: func(who string) (string, error) { return signer.Assert(who, "conformance", time.Now().Add(time.Hour)) },
	}}
}
