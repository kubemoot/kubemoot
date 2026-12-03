/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// A Moot declares the outside accounts a person may connect (spec.door.connectedAccounts); the
// install registers its own client with each service. The ConnectedAccounts condition says
// whether a declaration can work: its name is registered, no other Moot uses the name for a
// different service, and the namespace has the one tool gateway that carries the token.
// It is informational and never gates the Moot's Ready.
const (
	conditionTypeConnectedAccounts = "ConnectedAccounts"
	reasonConnectedAccountsReady   = "Ready"
	reasonUnregisteredAccount      = "UnregisteredAccount"
	reasonAccountConflict          = "Conflict"
	reasonUnknownAccount           = "UnknownAccount"

	// ConnectedAccountsRegisteredEnv lists, comma separated, the account names this install
	// has registered a client for.
	ConnectedAccountsRegisteredEnv = "KUBEMOOT_CONNECTED_ACCOUNTS"
)

// RegisteredAccounts is the set of account names an install has registered.
type RegisteredAccounts map[string]struct{}

// RegisteredAccountsFromEnv reads the names from ConnectedAccountsRegisteredEnv. Blank
// entries are ignored; an unset variable registers none.
func RegisteredAccountsFromEnv(getenv func(string) string) RegisteredAccounts {
	out := RegisteredAccounts{}
	for _, name := range strings.Split(getenv(ConnectedAccountsRegisteredEnv), ",") {
		if name = strings.TrimSpace(name); name != "" {
			out[name] = struct{}{}
		}
	}
	return out
}

// accountsOf indexes a Moot's declarations by name.
func accountsOf(moot *kubemootv1alpha1.Moot) map[string]kubemootv1alpha1.ConnectedAccount {
	declared := mootAccounts(moot)
	out := make(map[string]kubemootv1alpha1.ConnectedAccount, len(declared))
	for _, a := range declared {
		out[a.Name] = a
	}
	return out
}

// sameService reports whether two declarations of one name describe the same service: the
// same endpoints and the same hosts the token may be sent to, so one name never carries two
// send allowlists.
func sameService(a, b kubemootv1alpha1.ConnectedAccount) bool {
	return a.AuthorizeURL == b.AuthorizeURL && a.TokenURL == b.TokenURL &&
		a.RevocationURL == b.RevocationURL && sameHosts(a.TokenHosts, b.TokenHosts)
}

// sameHosts compares two host lists as sets.
func sameHosts(a, b []string) bool {
	as, bs := append([]string(nil), a...), append([]string(nil), b...)
	sort.Strings(as)
	sort.Strings(bs)
	return slices.Equal(as, bs)
}

// connectedAccountsReadyMessage is the message of a Moot whose accounts are ready.
const connectedAccountsReadyMessage = "Every declared account is registered by this install and no other Moot uses its name for a different service."

// reconcileConnectedAccounts records the ConnectedAccounts condition of a Moot. A Moot that
// declares no account, and whose servers name none, carries no condition. A failure to read is
// returned and leaves the last condition in place.
func reconcileConnectedAccounts(ctx context.Context, c client.Reader, moot *kubemootv1alpha1.Moot, registered RegisteredAccounts) error {
	unknown, err := unknownAccountServers(ctx, c, moot)
	if err != nil {
		return err
	}
	if len(mootAccounts(moot)) == 0 && len(unknown) == 0 {
		meta.RemoveStatusCondition(&moot.Status.Conditions, conditionTypeConnectedAccounts)
		return nil
	}
	status, reason, message, err := connectedAccountsState(ctx, c, moot, registered, unknown)
	if err != nil {
		return err
	}
	setMootCondition(moot, conditionTypeConnectedAccounts, status, reason, message)
	return nil
}

// connectedAccountsState judges one check at a time, most basic first: a name that means two
// services, a name the install has not registered, a server's account the Moot does not declare,
// then the wiring that carries the token.
func connectedAccountsState(ctx context.Context, c client.Reader, moot *kubemootv1alpha1.Moot,
	registered RegisteredAccounts, unknown []string) (metav1.ConditionStatus, string, string, error) {
	conflict, err := accountConflict(ctx, c, moot)
	if err != nil {
		return "", "", "", err
	}
	if conflict != "" {
		return metav1.ConditionFalse, reasonAccountConflict, conflict, nil
	}
	if missing := unregisteredAccounts(moot, registered); len(missing) > 0 {
		return metav1.ConditionFalse, reasonUnregisteredAccount, fmt.Sprintf(
			"This install has no registration for %s; the account cannot be connected until the install registers it.",
			quoteNames(missing)), nil
	}
	if len(unknown) > 0 {
		return metav1.ConditionFalse, reasonUnknownAccount, fmt.Sprintf(
			"The Moot does not declare the account a server takes: %s. Declare it in spec.door.connectedAccounts.",
			strings.Join(unknown, ", ")), nil
	}
	return connectedAccountsWiring(ctx, c, moot)
}

// unknownAccountServers lists, sorted, the servers of the namespace whose callerCredential
// account the Moot does not declare, as "server (account)".
func unknownAccountServers(ctx context.Context, c client.Reader, moot *kubemootv1alpha1.Moot) ([]string, error) {
	servers := &kubemootv1alpha1.MCPServerList{}
	if err := c.List(ctx, servers, client.InNamespace(moot.Status.Namespace)); err != nil {
		return nil, err
	}
	declared := accountsOf(moot)
	var unknown []string
	for i := range servers.Items {
		account := serverAccount(&servers.Items[i])
		if _, ok := declared[account]; account != "" && !ok {
			unknown = append(unknown, fmt.Sprintf("%s (%q)", servers.Items[i].Name, account))
		}
	}
	sort.Strings(unknown)
	return unknown, nil
}

// unregisteredAccounts are the Moot's declared names the install has not registered, sorted.
func unregisteredAccounts(moot *kubemootv1alpha1.Moot, registered RegisteredAccounts) []string {
	var missing []string
	for _, a := range mootAccounts(moot) {
		if _, ok := registered[a.Name]; !ok {
			missing = append(missing, a.Name)
		}
	}
	sort.Strings(missing)
	return missing
}

// accountConflict describes the first of the Moot's names (in name order) that another Moot
// declares for a different service, or "" when none does. One name never means two services,
// because the install keeps one registration and one token per person per name.
func accountConflict(ctx context.Context, c client.Reader, moot *kubemootv1alpha1.Moot) (string, error) {
	moots := &kubemootv1alpha1.MootList{}
	if err := c.List(ctx, moots); err != nil {
		return "", err
	}
	mine := accountsOf(moot)
	names := make([]string, 0, len(mine))
	for name := range mine {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if other := conflictingMoot(moots.Items, moot, mine[name]); other != "" {
			return fmt.Sprintf(
				"Account %q is declared by the Moot of namespace %s for a different service (another endpoint or another set of tokenHosts); "+
					"one name must mean one service, so give one of them another name.", name, other), nil
		}
	}
	return "", nil
}

// conflictingMoot is the namespace of the first Moot, by namespace, other than self that declares
// the account's name for a different service; "" when none does.
func conflictingMoot(moots []kubemootv1alpha1.Moot, self *kubemootv1alpha1.Moot, account kubemootv1alpha1.ConnectedAccount) string {
	var found []string
	for i := range moots {
		other := &moots[i]
		if other.Name == self.Name || !other.DeletionTimestamp.IsZero() {
			continue
		}
		if theirs, ok := accountsOf(other)[account.Name]; ok && !sameService(account, theirs) {
			found = append(found, other.Status.Namespace)
		}
	}
	sort.Strings(found)
	if len(found) == 0 {
		return ""
	}
	return found[0]
}

// connectedAccountsWiring checks that a tool server of the namespace that takes one of the
// Moot's accounts has the single tool gateway to carry its token. With no such server there is
// nothing to wire and the declaration is ready.
func connectedAccountsWiring(ctx context.Context, c client.Reader, moot *kubemootv1alpha1.Moot) (metav1.ConditionStatus, string, string, error) {
	servers := &kubemootv1alpha1.MCPServerList{}
	if err := c.List(ctx, servers, client.InNamespace(moot.Status.Namespace)); err != nil {
		return "", "", "", err
	}
	mine := accountsOf(moot)
	uses := false
	for i := range servers.Items {
		if account := serverAccount(&servers.Items[i]); account != "" {
			_, declared := mine[account]
			uses = uses || declared
		}
	}
	if uses {
		gateway, err := toolGatewayAccount(ctx, c, moot.Status.Namespace)
		if err != nil {
			return "", "", "", err
		}
		if gateway == "" {
			return metav1.ConditionFalse, reasonNoSingleToolGateway,
				"The namespace needs exactly one MCPGateway for the servers that take the Moot's accounts; it has none or several.", nil
		}
	}
	return metav1.ConditionTrue, reasonConnectedAccountsReady, connectedAccountsReadyMessage, nil
}

// serverAccount is the connected account a server takes the person's token from, or "".
func serverAccount(s *kubemootv1alpha1.MCPServer) string {
	if !takesPersonsToken(s) {
		return ""
	}
	return s.Spec.Registry.CallerCredential.Account
}

// quoteNames renders names as a quoted, comma separated list.
func quoteNames(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = fmt.Sprintf("%q", n)
	}
	return strings.Join(quoted, ", ")
}

// enqueueMootsSharingAccounts reconciles every other Moot, in any namespace, that declares an
// account name the changed Moot declares, because a conflict between them appears and clears
// with either one. An update maps both the old and the new object, so a renamed account
// reaches the Moots of the old name too.
func enqueueMootsSharingAccounts(cli client.Reader) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		return mootsSharingAccounts(ctx, cli, obj)
	})
}

// mootsSharingAccounts is the mapping behind enqueueMootsSharingAccounts.
func mootsSharingAccounts(ctx context.Context, cli client.Reader, obj client.Object) []reconcile.Request {
	changed, ok := obj.(*kubemootv1alpha1.Moot)
	if !ok || len(mootAccounts(changed)) == 0 {
		return nil
	}
	moots := &kubemootv1alpha1.MootList{}
	if err := cli.List(ctx, moots); err != nil {
		return nil
	}
	names := accountsOf(changed)
	var reqs []reconcile.Request
	for i := range moots.Items {
		other := &moots.Items[i]
		if other.Name == changed.Name {
			continue
		}
		for name := range accountsOf(other) {
			if _, shared := names[name]; shared {
				reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(other)})
				break
			}
		}
	}
	return reqs
}
