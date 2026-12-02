// Package scope builds the artifact-reference subject the materializer follows.
// Producers publish references on kubemoot.artifacts.<ns>.<crew>.<thread>, so a
// sandbox follows only its own namespace and never materializes another
// namespace's artifacts, even for a crew of the same name.
//
// IMPORTANT: namespace resolution and token validation are shared with
// kubemoot/operator/pkg/crewscope, kubemoot/discussion-gateway/internal/crewscope
// and kubemoot/scheduling-mcp/internal/scope (per-module builds cannot share
// source). If you change one, change the others.
package scope

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	// NamespaceEnv is the environment variable the operator sets from the downward API.
	NamespaceEnv = "KUBEMOOT_NAMESPACE"
	// SubjectEnv overrides the reference subject the materializer subscribes to.
	SubjectEnv = "WORKSPACE_SUBJECT"
	// CrewEnv names the crew the component serves; the reply prefix the operator sets
	// (_INBOX.<crew>._<component>) names it too and is the fallback.
	CrewEnv = "KUBEMOOT_CREW"
	// InboxPrefixEnv is the reply prefix of the component's NATS user.
	InboxPrefixEnv = "NATS_INBOX_PREFIX"
	// ServiceAccountNamespaceFile is the fallback source of the pod's namespace.
	ServiceAccountNamespaceFile = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"

	subjectArtifacts = "kubemoot.artifacts"
)

// ErrNoNamespace means neither KUBEMOOT_NAMESPACE nor the service-account file
// named a namespace.
var ErrNoNamespace = errors.New("namespace unknown: set " + NamespaceEnv +
	" or mount the service-account namespace file")

// ReferenceFilter is kubemoot.artifacts.<ns>.<crew>.>, every artifact reference of
// one crew: the crew's user may subscribe to no other crew's notices.
func ReferenceFilter(namespace, crew string) string {
	return fmt.Sprintf("%s.%s.%s.>", subjectArtifacts, namespace, crew)
}

// ErrNoCrew is returned when the crew the component serves cannot be told.
var ErrNoCrew = errors.New("crew unknown: set " + CrewEnv + " or " + InboxPrefixEnv)

// ResolveCrew is the crew the component serves: KUBEMOOT_CREW, else the crew in the reply prefix
// _INBOX.<crew>.<agent or _component>.<...> the operator sets with the credential. The crew must
// be a single NATS token.
func ResolveCrew(getenv func(string) string) (string, error) {
	crew := strings.TrimSpace(getenv(CrewEnv))
	if crew == "" {
		if parts := strings.Split(strings.TrimSpace(getenv(InboxPrefixEnv)), "."); len(parts) >= 3 && parts[0] == "_INBOX" {
			crew = parts[1]
		}
	}
	if crew == "" {
		return "", ErrNoCrew
	}
	if strings.ContainsAny(crew, ".*> \t\r\n_") {
		return "", fmt.Errorf("crew %q is not a DNS label", crew)
	}
	return crew, nil
}

// ResolveNamespace returns KUBEMOOT_NAMESPACE, falling back to the
// service-account namespace file. It fails when neither names a namespace or
// the value is not a single NATS subject token.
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
	if strings.ContainsAny(ns, ".*> \t\r\n") {
		return "", fmt.Errorf("namespace %q is not a single NATS subject token", ns)
	}
	return ns, nil
}

// MaterializerSubject is WORKSPACE_SUBJECT when set, otherwise the reference
// filter of the pod's namespace.
func MaterializerSubject(getenv func(string) string, readFile func(string) ([]byte, error)) (string, error) {
	if s := strings.TrimSpace(getenv(SubjectEnv)); s != "" {
		return s, nil
	}
	ns, err := ResolveNamespace(getenv, readFile)
	if err != nil {
		return "", err
	}
	crew, err := ResolveCrew(getenv)
	if err != nil {
		return "", err
	}
	return ReferenceFilter(ns, crew), nil
}

// MaterializerSubjectFromEnvironment resolves the subject from getenv and the real
// service-account file.
func MaterializerSubjectFromEnvironment(getenv func(string) string) (string, error) {
	return MaterializerSubject(getenv, os.ReadFile)
}
