/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package identity

import (
	"context"
	"slices"
	"strings"

	authorizationv1 "k8s.io/api/authorization/v1"
)

// SubscriberAuthorizer decides what a subscriber may do. A subscriber has no Kubernetes
// identity, so RBAC cannot speak for them; the crew's own configuration does. They may use
// the crew (the access UseAccess describes) when a service token verifier named as their
// issuer is configured for it and either accepts every person its service accepted or lists
// their subject. They may do nothing else: reading other callers' conversations and
// controlling them stay Kubernetes rights.
//
// The authorizer is bound to the crews whose verifiers it holds (one crew, or every crew of
// the namespace for a Moot's door): a subscriber accepted may use those crews and no other,
// however the request names the crew.
type SubscriberAuthorizer struct {
	byName map[string]ServiceTokenConfig
	crew   CrewRef
}

// CrewRef names a crew.
type CrewRef struct {
	Namespace string
	Name      string
}

// AnyCrew is the name that stands for every crew of the namespace: the door of a Moot serves
// all of them, and a person it admits is admitted for any crew its rule leaves open.
const AnyCrew = "*"

// Covers reports whether the reference names the crew: the same namespace and either the same
// name or AnyCrew. The zero CrewRef covers nothing.
func (c CrewRef) Covers(namespace, name string) bool {
	if c.Name == "" || c.Namespace == "" || name == "" || c.Namespace != namespace {
		return false
	}
	return c.Name == AnyCrew || c.Name == name
}

// ParseCrewRef reads "<namespace>/<name>", the value of EnvCrew; the name may be AnyCrew.
// Anything else is the zero CrewRef, which no access matches.
func ParseCrewRef(v string) CrewRef {
	ns, name, ok := strings.Cut(strings.TrimSpace(v), "/")
	if !ok || ns == "" || name == "" || strings.Contains(name, "/") {
		return CrewRef{}
	}
	return CrewRef{Namespace: ns, Name: name}
}

// String is the "<namespace>/<name>" form ParseCrewRef reads.
func (c CrewRef) String() string { return c.Namespace + "/" + c.Name }

// NewSubscriberAuthorizer returns the authorizer of the configured verifiers of one crew. A
// zero crew admits no one.
func NewSubscriberAuthorizer(configs []ServiceTokenConfig, crew CrewRef) SubscriberAuthorizer {
	m := make(map[string]ServiceTokenConfig, len(configs))
	for _, c := range configs {
		m[c.Name] = c
	}
	return SubscriberAuthorizer{byName: m, crew: crew}
}

// Allowed implements Authorizer for a subscriber identity. An issuer with no configured
// verifier, or any access other than using the crew, is refused.
func (a SubscriberAuthorizer) Allowed(
	_ context.Context, id *Identity, attrs authorizationv1.ResourceAttributes,
) (bool, error) {
	if !isUseAccess(attrs) || !a.crew.Covers(attrs.Namespace, attrs.Name) {
		return false, nil
	}
	cfg, ok := a.byName[id.Issuer]
	if !ok {
		return false, nil
	}
	if cfg.Authorize == AuthorizeSubjects {
		return slices.Contains(cfg.Subjects, id.Subject), nil
	}
	return true, nil
}

// isUseAccess reports whether attrs is the access of using a crew: get on the Crew itself.
func isUseAccess(attrs authorizationv1.ResourceAttributes) bool {
	return attrs.Name != "" && attrs == UseAccess(attrs.Namespace, attrs.Name)
}

// RoutedAuthorizer sends a Kubernetes identity to the Kubernetes authorizer (RBAC), a person a
// trusted hop asserted to the askers authorizer, and a subscriber to the subscriber authorizer.
// Any may be nil, which refuses that kind.
type RoutedAuthorizer struct {
	Kubernetes  Authorizer
	Askers      Authorizer
	Subscribers Authorizer
	OIDC        Authorizer
}

// Allowed implements Authorizer.
func (r RoutedAuthorizer) Allowed(
	ctx context.Context, id *Identity, attrs authorizationv1.ResourceAttributes,
) (bool, error) {
	target := r.Subscribers
	switch {
	case id.Issuer == IssuerKubernetes:
		target = r.Kubernetes
	case id.Issuer == IssuerOIDC:
		target = r.OIDC
	case strings.HasPrefix(id.Issuer, HopIssuerPrefix):
		target = r.Askers
	}
	if target == nil {
		return false, nil
	}
	return target.Allowed(ctx, id, attrs)
}
