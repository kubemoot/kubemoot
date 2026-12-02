/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package identity

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-logr/logr"
	"k8s.io/client-go/kubernetes"

	"github.com/kubemoot/kubemoot/operator/pkg/callerline"
)

// The environment a door reads its access settings from. The operator writes it for a
// crew's gateway from spec.discussion.access and the chart writes it for the liaison, so
// producer and consumer share these names. A door with none of it authenticates no one.
const (
	EnvEnforce        = "ACCESS_ENFORCE"
	EnvTokenReview    = "ACCESS_TOKEN_REVIEW"
	EnvAllowAnonymous = "ACCESS_ALLOW_ANONYMOUS"
	EnvTokenAudiences = "ACCESS_TOKEN_AUDIENCES"
	// EnvExposeLabel makes a door stamp a Kubernetes caller's user name on the principal of
	// the questions it queues, as the label the crew's agents may be told. Off, a person has
	// no label on the bus. The operator sets it from spec.discussion.identity.exposeToAgents.
	EnvExposeLabel = "ACCESS_EXPOSE_LABEL"
	// EnvExposeCaller is the agent-side switch, from the same Crew field: the agent puts the
	// caller in its turn context. It is the agents' own variable, not a door's.
	EnvExposeCaller = callerline.EnvExposeCaller
	// EnvTrue is the value that turns a boolean setting on.
	EnvTrue = "true"
)

// Settings is what a door needs to know callers: who verifies them, and who decides what a
// verified caller may do. Authorizer is nil when no token is checked.
type Settings struct {
	Authenticator *Authenticator
	Authorizer    Authorizer
	// Restrictor applies a crew's narrowing rule to a person the Authorizer admitted.
	Restrictor Restrictor
}

// FromEnv reads the access settings. newClient is called only when tokens are to be checked,
// so a door that enforces nothing needs no Kubernetes credentials. An error means the door
// must not start: serving open while verification was asked for would be the wrong failure.
// ACCESS_TRUSTED_HOPS (a JSON list, see TrustedHopConfig) adds the verifier of doors that assert who is
// asking; it is first in the chain. It needs ACCESS_ASKERS (see AskersConfig), the rule that admits
// those people: only the kubernetesRBAC kind needs the Kubernetes client, and every other kind needs ACCESS_HASH_KEY.
// ACCESS_SERVICE_TOKENS (a JSON list, see ServiceTokenConfig) adds a verifier per service and
// ACCESS_CREW names the one crew its subscribers are admitted for,
// after the Kubernetes one so a Kubernetes token never goes to a service; it needs
// ACCESS_HASH_KEY, because a subscriber is never named without the install key.
func FromEnv(getenv func(string) string, newClient func() (kubernetes.Interface, error)) (Settings, error) {
	if getenv(EnvEnforce) != EnvTrue {
		return Settings{Authenticator: AnonymousAuthenticator()}, nil
	}
	allowAnonymous := getenv(EnvAllowAnonymous) == EnvTrue
	askers, hops, err := hopsFromEnv(getenv)
	if err != nil {
		return Settings{}, err
	}
	verifiers, oidcVerifier, err := leadingVerifiers(getenv, hops)
	if err != nil {
		return Settings{}, err
	}
	routed := RoutedAuthorizer{}
	rbac := hops != nil && askers.KubernetesRBAC != nil
	kv, reviewer, err := kubernetesFromEnv(getenv, newClient, rbac)
	if err != nil {
		return Settings{}, err
	}
	verifiers = append(verifiers, kv...)
	routed.Kubernetes = reviewer
	hasher, serviceVerifiers, subscribers, err := serviceTokensFromEnv(getenv)
	if err != nil {
		return Settings{}, err
	}
	verifiers = append(verifiers, serviceVerifiers...)
	routed.Subscribers = subscribers
	hasher = oidcRouting(getenv, oidcVerifier, &routed, hasher)
	if hops != nil && !rbac {
		if hasher, routed.Askers, err = askersFromEnv(getenv, *askers, hasher); err != nil {
			return Settings{}, err
		}
	}
	return settingsOf(getenv, hasher, allowAnonymous, verifiers, routed)
}

// settingsOf assembles the authenticator, the authorizer and the restrictor of what FromEnv built.
func settingsOf(
	getenv func(string) string, hasher Hasher, allowAnonymous bool, verifiers []Verifier, routed RoutedAuthorizer,
) (Settings, error) {
	restrictor, err := restrictorFromEnv(getenv, hasher)
	if err != nil {
		return Settings{}, err
	}
	auth := NewAuthenticator(hasher, allowAnonymous, verifiers...)
	return Settings{Authenticator: auth, Authorizer: authorizerOf(routed), Restrictor: restrictor}, nil
}

// restrictorFromEnv is what applies a crew's narrowing rule: the hasher that names people, and the
// account broker when the environment names one (a connectedAccount restriction refuses without it).
func restrictorFromEnv(getenv func(string) string, hasher Hasher) (Restrictor, error) {
	conns, err := connectionsFromEnv(getenv)
	if err != nil {
		return Restrictor{}, err
	}
	return Restrictor{Connections: conns, Hasher: hasher, Log: logr.Discard()}, nil
}

// trustedHopsFromEnv builds the verifier of the trusted hops, nil when none is configured. Hops
// with no askers rule are refused: a door's people are never admitted by default.
func trustedHopsFromEnv(getenv func(string) string, askers *AskersConfig) (*HopVerifier, error) {
	configs, err := ParseTrustedHops(getenv(EnvTrustedHops))
	if err != nil || len(configs) == 0 {
		return nil, err
	}
	if askers == nil {
		return nil, fmt.Errorf("%w: %s lists hops and %s is not set", ErrAskersConfig, EnvTrustedHops, EnvAskers)
	}
	for i := range configs {
		configs[i].KubernetesUser = askers.KubernetesRBAC != nil
	}
	return NewHopVerifier(configs, nil)
}

// hopsFromEnv reads the askers rule and the trusted hops it admits people for.
func hopsFromEnv(getenv func(string) string) (*AskersConfig, *HopVerifier, error) {
	askers, err := ParseAskers(getenv(EnvAskers))
	if err != nil {
		return nil, nil, err
	}
	hops, err := trustedHopsFromEnv(getenv, askers)
	return askers, hops, err
}

// kubernetesFromEnv builds the Kubernetes reviewer when tokens are to be checked or a hop's
// people are Kubernetes users (needsRBAC). The verifiers are the token review one, if on.
func kubernetesFromEnv(
	getenv func(string) string, newClient func() (kubernetes.Interface, error), needsRBAC bool,
) ([]Verifier, Authorizer, error) {
	tokenReview := getenv(EnvTokenReview) == EnvTrue
	if !tokenReview && !needsRBAC {
		return nil, nil, nil
	}
	client, err := newClient()
	if err != nil {
		return nil, nil, fmt.Errorf("token review needs a Kubernetes client: %w", err)
	}
	reviewer := Reviewer{Client: client, Audiences: splitList(getenv(EnvTokenAudiences))}
	if tokenReview {
		return []Verifier{TokenReviewVerifier{Reviewer: reviewer}}, reviewer, nil
	}
	return nil, reviewer, nil
}

// oidcFromEnv builds the verifier of ACCESS_OIDC, nil when there is none. A person it names is
// never named without the install's hash key, and is admitted for the one crew ACCESS_CREW names.
func oidcFromEnv(getenv func(string) string) (*OIDCVerifier, error) {
	cfg, err := ParseOIDC(getenv(EnvOIDC))
	if err != nil || cfg == nil {
		return nil, err
	}
	if getenv(EnvHashKey) == "" {
		return nil, fmt.Errorf("%s is set and %s is not: %w", EnvOIDC, EnvHashKey, ErrNoHashKey)
	}
	if ParseCrewRef(getenv(EnvCrew)).Name == "" {
		return nil, fmt.Errorf("%w: %s is set and %s is not", ErrOIDCConfig, EnvOIDC, EnvCrew)
	}
	return NewOIDCVerifier(*cfg, nil, nil)
}

// leadingVerifiers are the verifiers that come before the Kubernetes check. The trusted hops are
// first, so an assertion is never sent to the API server as if it were a token. The OIDC verifier
// follows: a person's ID token is not a Kubernetes token, and a Kubernetes token is refused by it
// from its issuer, without a call.
func leadingVerifiers(getenv func(string) string, hops *HopVerifier) ([]Verifier, *OIDCVerifier, error) {
	var verifiers []Verifier
	if hops != nil {
		verifiers = append(verifiers, hops)
	}
	v, err := oidcFromEnv(getenv)
	if err != nil || v == nil {
		return verifiers, nil, err
	}
	return append(verifiers, v), v, nil
}

// oidcRouting sends the people the OIDC verifier names to their authorizer and returns the keyed
// hasher that names them. Without a verifier it returns hasher unchanged.
func oidcRouting(getenv func(string) string, v *OIDCVerifier, routed *RoutedAuthorizer, hasher Hasher) Hasher {
	if v == nil {
		return hasher
	}
	routed.OIDC = OIDCAuthorizer{Crew: ParseCrewRef(getenv(EnvCrew))}
	if hasher.Keyed() {
		return hasher
	}
	return Hasher{Key: []byte(getenv(EnvHashKey))}
}

// askersFromEnv is the keyed hasher and the authorizer of a rule that does not map to Kubernetes.
// Such a person is never named without the install's key.
func askersFromEnv(getenv func(string) string, rule AskersConfig, hasher Hasher) (Hasher, Authorizer, error) {
	if !hasher.Keyed() {
		if hasher = (Hasher{Key: []byte(getenv(EnvHashKey))}); !hasher.Keyed() {
			return Hasher{}, nil, fmt.Errorf("askers other than kubernetesRBAC need %s: %w", EnvHashKey, ErrNoHashKey)
		}
	}
	authz, err := askerAuthorizerFromEnv(getenv, rule, hasher)
	return hasher, authz, err
}

// askerAuthorizerFromEnv builds the authorizer of a rule that does not map to Kubernetes.
func askerAuthorizerFromEnv(getenv func(string) string, rule AskersConfig, hasher Hasher) (Authorizer, error) {
	a := AskerAuthorizer{Rule: rule, Hasher: hasher, Log: logr.Discard()}
	if rule.ConnectedAccount != "" {
		conns, err := connectionsFromEnv(getenv)
		if err != nil {
			return nil, err
		}
		a.Connections = conns
	}
	if rule.External != nil {
		hosts, _ := ParsePolicyHosts(getenv(EnvAskersPolicyHosts))
		pdp, err := NewGuardedAuthZENClient(*rule.External, getenv(EnvAskersToken), PolicyGuard{Hosts: hosts})
		switch {
		case errors.Is(err, ErrPolicyHostNotTrusted):
			// No evaluator: every person is refused for this rule, the fail-closed answer. The
			// operator reports the same condition on the Crew.
		case err != nil:
			return nil, err
		default:
			a.PDP = pdp
		}
	}
	return a, nil
}

// authorizerOf is the authorizer of what FromEnv configured: nil when nothing is checked,
// the Kubernetes authorizer alone when there are no subscribers or askers, as before they existed.
func authorizerOf(r RoutedAuthorizer) Authorizer {
	switch {
	case r.Subscribers == nil && r.Askers == nil && r.OIDC == nil && r.Kubernetes == nil:
		return nil
	case r.Subscribers == nil && r.Askers == nil && r.OIDC == nil:
		return r.Kubernetes
	}
	return r
}

// serviceTokensFromEnv builds the service token verifiers, the hasher for subscriber ids
// and the subscriber authorizer. With no service tokens configured it returns the plain
// hasher and nothing else.
func serviceTokensFromEnv(getenv func(string) string) (Hasher, []Verifier, Authorizer, error) {
	configs, err := ParseServiceTokens(getenv(EnvServiceTokens))
	if err != nil || len(configs) == 0 {
		return Hasher{}, nil, nil, err
	}
	key := []byte(getenv(EnvHashKey))
	if len(key) == 0 {
		return Hasher{}, nil, nil, fmt.Errorf("%s is set and %s is not: %w", EnvServiceTokens, EnvHashKey, ErrNoHashKey)
	}
	chain, err := NewServiceTokenChain(configs, key, nil, ParseCrewRef(getenv(EnvCrew)))
	if err != nil {
		return Hasher{}, nil, nil, err
	}
	return chain.Hasher, chain.Verifiers, chain.Authorizer, nil
}

// ServiceTokenChain is what a door needs to know a crew's subscribers: a verifier per
// service, the keyed hasher that names them, and the authorizer of what they may do.
type ServiceTokenChain struct {
	Hasher     Hasher
	Verifiers  []Verifier
	Authorizer Authorizer
}

// NewServiceTokenChain builds the chain of a crew's service token verifiers. The gateway
// builds it from its environment and the operator's report service from the Crew, so the
// two verify, name and authorize a subscriber by the same code. configs are validated as
// the CRD does. client, nil for the default, is what asks the services. crew is the one crew
// the verifiers belong to: the authorizer admits a subscriber for it alone. Without the install's
// key it is ErrNoHashKey, because a subscriber is
// never named, and so never owns or reads anything, without it.
func NewServiceTokenChain(
	configs []ServiceTokenConfig, key []byte, client *http.Client, crew CrewRef,
) (ServiceTokenChain, error) {
	if len(key) == 0 {
		return ServiceTokenChain{}, ErrNoHashKey
	}
	list := append([]ServiceTokenConfig(nil), configs...)
	if err := NormalizeServiceTokens(list); err != nil {
		return ServiceTokenChain{}, err
	}
	verifiers := make([]Verifier, 0, len(list))
	for _, c := range list {
		v, err := NewServiceTokenVerifier(c, key, client)
		if err != nil {
			return ServiceTokenChain{}, err
		}
		verifiers = append(verifiers, v)
	}
	return ServiceTokenChain{
		Hasher: Hasher{Key: key}, Verifiers: verifiers, Authorizer: NewSubscriberAuthorizer(list, crew),
	}, nil
}

// splitList splits a comma separated list, dropping blanks.
func splitList(v string) []string {
	var out []string
	for _, item := range strings.Split(v, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// Refusal is how a door answers an authentication or authorization error: the status, the
// message to send, and the WWW-Authenticate challenge ("" when there is none). The cause of a
// check that could not be made is never in the message.
func Refusal(err error, realm string) (code int, message, challenge string) {
	code, needsChallenge := Status(err)
	message = err.Error()
	if code == 503 {
		message = "could not check the caller's access"
	}
	if needsChallenge {
		challenge = `Bearer realm="` + realm + `"`
	}
	return code, message, challenge
}
