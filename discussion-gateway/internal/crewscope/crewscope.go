// Package crewscope builds the NATS subjects the discussion gateway uses for one
// crew in one namespace. Every subject carries the namespace first, then the crew,
// so the same crew name can run in many namespaces without crosstalk.
//
// IMPORTANT: the subject formats, token validation and namespace resolution are
// shared with kubemoot/operator/pkg/crewscope, kubemoot/scheduling-mcp/internal/scope
// and kubemoot/workspace-access/internal/scope (per-module builds cannot share
// source). If you change one, change the others.
package crewscope

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

// NamespaceEnv is the environment variable the operator sets from the downward API.
const NamespaceEnv = "KUBEMOOT_NAMESPACE"

// ServiceAccountNamespaceFile is the fallback source of the pod's namespace.
const ServiceAccountNamespaceFile = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"

const (
	subjectRequest     = "kubemoot.request"
	subjectDiscuss     = "kubemoot.discuss"
	subjectCoordinator = "kubemoot.coordinator"
)

// ErrNoNamespace means neither KUBEMOOT_NAMESPACE nor the service-account file
// named a namespace.
var ErrNoNamespace = errors.New("namespace unknown: set " + NamespaceEnv +
	" or mount the service-account namespace file")

// Scope is one crew in one namespace.
type Scope struct {
	Namespace string
	Crew      string
}

// New validates both names as single NATS tokens and returns the scope.
func New(namespace, crew string) (Scope, error) {
	if err := validToken("namespace", namespace); err != nil {
		return Scope{}, err
	}
	if err := validToken("crew", crew); err != nil {
		return Scope{}, err
	}
	return Scope{Namespace: namespace, Crew: crew}, nil
}

// RequestSubject is kubemoot.request.<ns>.<crew>.q: the stream captures the wildcard form, because a stream with
// a literal subject also stores what a consumer delivers to it.
func (s Scope) RequestSubject() string {
	return fmt.Sprintf("%s.%s.%s.q", subjectRequest, s.Namespace, s.Crew)
}

// DiscussSubject is kubemoot.discuss.<ns>.<crew>.<channel>.<thread>.
func (s Scope) DiscussSubject(channel, thread string) string {
	return fmt.Sprintf("%s.%s.%s.%s.%s", subjectDiscuss, s.Namespace, s.Crew, channel, thread)
}

// CoordinatorSubject is kubemoot.coordinator.<ns>.<crew>.<thread>, the log of one thread's
// coordinator decisions.
func (s Scope) CoordinatorSubject(thread string) string {
	return fmt.Sprintf("%s.%s.%s.%s", subjectCoordinator, s.Namespace, s.Crew, thread)
}

// DiscussFilter is kubemoot.discuss.<ns>.<crew>.>, every discussion message of the crew.
func (s Scope) DiscussFilter() string {
	return fmt.Sprintf("%s.%s.%s.>", subjectDiscuss, s.Namespace, s.Crew)
}

// The streams, buckets and object stores of the crew inside its namespace's NATS account. Every one is
// the crew's own (operator/pkg/bus/assets.go says why), and the operator creates it.

// DiscussStream is the crew's discussion stream.
func (s Scope) DiscussStream() string { return bus.DiscussStream(s.Crew) }

// CoordinatorStream is the crew's coordinator decision log.
func (s Scope) CoordinatorStream() string { return bus.CoordinatorStream(s.Crew) }

// RequestStream is the work queue that holds the crew's questions until its coordinator takes them.
func (s Scope) RequestStream() string { return bus.RequestStream(s.Crew) }

// ConversationsBucket is the KV bucket of the crew's conversations.
func (s Scope) ConversationsBucket() string { return bus.CrewAsset(bus.ConversationsBase, s.Crew) }

// ScheduledBucket is the KV bucket of the crew's scheduled wake-ups.
func (s Scope) ScheduledBucket() string { return bus.CrewAsset(bus.ScheduledBase, s.Crew) }

// StateBucket is the KV bucket of the crew's agent heartbeats.
func (s Scope) StateBucket() string { return bus.CrewAsset(bus.AgentStateBase, s.Crew) }

// MemoryBucket is the KV bucket of the crew's memory.
func (s Scope) MemoryBucket() string { return bus.CrewAsset(bus.CrewMemoryBase, s.Crew) }

// OwnersBucket is the KV bucket of the namespace's conversation owner records: one for the namespace, since a
// conversation belongs to the Moot and not to a crew.
func (s Scope) OwnersBucket() string { return bus.ConversationOwnersBucket }

// WorkspaceBucket is the Object Store of the crew's discussion workspace.
func (s Scope) WorkspaceBucket() string { return bus.CrewAsset(bus.WorkspaceBase, s.Crew) }

// FitnessBucket is the Object Store of the crew's fitness artifacts.
func (s Scope) FitnessBucket() string { return bus.CrewAsset(bus.FitnessArtifactsBase, s.Crew) }

// ResolveNamespace returns KUBEMOOT_NAMESPACE, falling back to the
// service-account namespace file. It fails when neither names a namespace.
func ResolveNamespace(getenv func(string) string, readFile func(string) ([]byte, error)) (string, error) {
	ns := strings.TrimSpace(getenv(NamespaceEnv))
	if ns == "" {
		data, err := readFile(ServiceAccountNamespaceFile)
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrNoNamespace, err)
		}
		ns = strings.TrimSpace(string(data))
	}
	if ns == "" {
		return "", ErrNoNamespace
	}
	if err := validToken("namespace", ns); err != nil {
		return "", err
	}
	return ns, nil
}

// NamespaceFromEnvironment resolves the namespace from the process environment
// and the real service-account file.
func NamespaceFromEnvironment() (string, error) {
	return ResolveNamespace(os.Getenv, os.ReadFile)
}

// validToken rejects a value that is empty or would not be exactly one NATS token.
func validToken(what, v string) error {
	if v == "" {
		return fmt.Errorf("%s is required", what)
	}
	if strings.ContainsAny(v, ".*> \t\r\n") {
		return fmt.Errorf("%s %q is not a single NATS subject token", what, v)
	}
	return nil
}
