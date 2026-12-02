// Package workload answers one question for the store: which component is
// calling, and for which crew. It is the WorkloadVerifier seam the identity
// design reserved: today a Kubernetes ServiceAccount token checked by
// TokenReview and looked up in the Moot's caller registry; Agent Substrate's
// adapter (an actor token) replaces the verifier without touching a handler.
//
// Identity is never read from a request body or a header a client can set. The
// crew a caller may touch comes from the registry entry of its ServiceAccount,
// never from what the request names.
package workload

import (
	"errors"
	"net/http"
)

// Component is the kind of caller; it decides which operations it may make.
type Component string

// The components that call the store.
const (
	// AgentRuntime is an agent's runtime: memory of its own crew, the Moot's
	// memory to read, and the person memory of the turn it is answering.
	AgentRuntime Component = "agent-runtime"
	// Gateway is the Moot's discussion gateway: conversations, erasure, audit.
	Gateway Component = "gateway"
	// Operator is the Kubemoot operator: fitness history, audit, promotion,
	// reindexing, erasure.
	Operator Component = "operator"
)

// Valid reports whether c is a known component.
func (c Component) Valid() bool {
	switch c {
	case AgentRuntime, Gateway, Operator:
		return true
	}
	return false
}

// Workload is a verified caller.
type Workload struct {
	Namespace      string
	ServiceAccount string
	Component      Component
	// Crew is the one crew an agent-runtime caller belongs to; empty for the
	// Moot-wide components.
	Crew string
}

// Errors a verifier returns; the API maps each to a status.
var (
	// ErrUnauthenticated means no credential, or one that is not valid: 401.
	ErrUnauthenticated = errors.New("a valid ServiceAccount token is required")
	// ErrUnknownWorkload means the credential is valid but its ServiceAccount is
	// not in the Moot's caller registry: 403.
	ErrUnknownWorkload = errors.New("this workload is not registered with the store")
	// ErrVerifierUnavailable means the check could not be made: 503, fail closed.
	ErrVerifierUnavailable = errors.New("the caller could not be verified")
)

// WorkloadVerifier says which workload makes a request.
type WorkloadVerifier interface {
	Verify(r *http.Request) (Workload, error)
}
