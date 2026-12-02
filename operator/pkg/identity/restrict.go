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

	"github.com/go-logr/logr"
)

// A Moot's door admits a person by the Moot's rule. A crew of the Moot may narrow that to a
// subset (spec.discussion.restrictTo), and only narrow: the door asks the Moot's rule first and
// this rule second, and a person is admitted only when both say yes. A rule that names someone
// the Moot's rule does not admit admits no one more, and a crew that declares no rule is
// unchanged.

// Restriction is a crew's narrowing rule, with the JSON names of Crew.spec.discussion.restrictTo.
// Exactly one of the two kinds is set.
type Restriction struct {
	IssuerGroups     []string `json:"issuerGroups,omitempty"`
	ConnectedAccount string   `json:"connectedAccount,omitempty"`
}

// Empty reports whether the crew declares no restriction.
func (r *Restriction) Empty() bool {
	return r == nil || (len(r.IssuerGroups) == 0 && r.ConnectedAccount == "")
}

// Restrictor applies a crew's Restriction to a person the Moot's rule admitted.
type Restrictor struct {
	// Connections answers the connectedAccount kind; nil refuses it, because without it no
	// connection can be told from none.
	Connections ConnectionChecker
	// Hasher names the person the way the door names every caller.
	Hasher Hasher
	Log    logr.Logger
}

// inAnyGroup reports whether the person's groups include one of the wanted.
func inAnyGroup(have, want []string) bool {
	return slices.ContainsFunc(have, func(g string) bool { return slices.Contains(want, g) })
}

// Permits reports whether the person passes the crew's restriction. It never admits a caller
// that is not a person the door verified (a nil identity is the anonymous caller), and an error
// from a check that could not be answered refuses.
//
// A Kubernetes caller is not narrowed here: their access is RBAC on the Crew itself, which an
// administrator grants for one crew alone.
func (rt Restrictor) Permits(ctx context.Context, id *Identity, r *Restriction) (bool, error) {
	if r.Empty() {
		return true, nil
	}
	if id == nil {
		return false, nil
	}
	if id.Issuer == IssuerKubernetes {
		return true, nil
	}
	if len(r.IssuerGroups) > 0 && !inAnyGroup(id.Groups, r.IssuerGroups) {
		return false, nil
	}
	if r.ConnectedAccount == "" {
		return true, nil
	}
	return AskerAuthorizer{
		Rule: AskersConfig{ConnectedAccount: r.ConnectedAccount}, Connections: rt.Connections, Hasher: rt.Hasher, Log: rt.Log,
	}.connected(ctx, id)
}
