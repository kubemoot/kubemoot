package workload

import (
	"context"
	"errors"
	"net/http"

	"k8s.io/client-go/kubernetes"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// Audience is the audience of the ServiceAccount token a caller presents to the
// store. A projected token for it cannot be replayed against the API server or
// another service.
const Audience = "kubemoot-moot-store"

// TokenReviewer checks a Kubernetes bearer token. identity.Reviewer is the
// implementation: one TokenReview path shared with the operator's other doors.
type TokenReviewer interface {
	Review(ctx context.Context, token string) (*identity.Identity, error)
}

// NewTokenReviewer builds the shared reviewer for the store's audience.
func NewTokenReviewer(client kubernetes.Interface) TokenReviewer {
	return identity.Reviewer{Client: client, Audiences: []string{Audience}}
}

// TokenReviewVerifier is the WorkloadVerifier for Kubernetes ServiceAccount tokens.
type TokenReviewVerifier struct {
	Reviewer TokenReviewer
	Registry *Registry
}

// Verify reviews the bearer token and looks its ServiceAccount up in the registry.
func (v TokenReviewVerifier) Verify(r *http.Request) (Workload, error) {
	id, err := v.Reviewer.Review(r.Context(), identity.BearerToken(r))
	switch {
	case errors.Is(err, identity.ErrNoCredential), errors.Is(err, identity.ErrInvalid):
		return Workload{}, ErrUnauthenticated
	case err != nil:
		return Workload{}, errors.Join(ErrVerifierUnavailable, err)
	case !id.IsWorkload():
		return Workload{}, ErrUnauthenticated
	}
	w, ok := v.Registry.Lookup(id.Subject)
	if !ok {
		return Workload{}, ErrUnknownWorkload
	}
	return w, nil
}

// StaticVerifier maps fixed tokens to workloads. It is for tests and the
// development binary; the service itself never wires it.
type StaticVerifier map[string]Workload

// Verify looks the bearer token up.
func (v StaticVerifier) Verify(r *http.Request) (Workload, error) {
	w, ok := v[identity.BearerToken(r)]
	if !ok {
		return Workload{}, ErrUnauthenticated
	}
	return w, nil
}
