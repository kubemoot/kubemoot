/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package busacct_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/kubemoot/kubemoot/operator/internal/busacct"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts/natstest"
)

const (
	opNS   = "kubemoot-system"
	nsTeam = "team"
)

type rig struct {
	srv *natstest.Server
	mgr *busacct.Manager
	kc  client.Client
	now time.Time
}

func newRig(t *testing.T) *rig {
	t.Helper()
	if testing.Short() {
		t.Skip("medium tier: starts a nats-server")
	}
	srv := natstest.Start(t)
	trust := srv.Trust()
	kc := fake.NewClientBuilder().WithObjects(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: busacct.TrustSecret, Namespace: opNS},
		Data:       map[string][]byte{busacct.TrustOperatorKey: trust.OperatorSeed, busacct.TrustSystemKey: trust.SystemAccountSeed}}).Build()
	r := &rig{srv: srv, kc: kc, now: time.Now()}
	r.mgr = &busacct.Manager{Client: kc, OperatorNamespace: opNS, DefaultCap: 1 << 30, Limits: natsaccounts.DefaultAssetLimits(),
		Dial: func(opts ...nats.Option) (*nats.Conn, error) { return nats.Connect(srv.URL, opts...) },
		Now:  func() time.Time { return r.now }}
	t.Cleanup(r.mgr.Close)
	return r
}

func TestWithoutTheTrustSecretNothingIsSigned(t *testing.T) {
	m := &busacct.Manager{Client: fake.NewClientBuilder().Build(), OperatorNamespace: opNS}
	if _, err := m.EnsureAccount(context.Background(), nsTeam, 0); err != busacct.ErrNoTrust {
		t.Fatalf("want ErrNoTrust, got %v", err)
	}
}

func TestAnAccountIsPushedOnceAndTheOperatorConnectsToIt(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.mgr.EnsureAccount(ctx, nsTeam, natsaccounts.NamespaceReserved()+natsaccounts.DefaultAssetLimits().CrewReserved()); err != nil {
		t.Fatal(err)
	}
	nc, err := nats.Connect(r.srv.URL, r.mgr.ConnectOptions(nsTeam)...)
	if err != nil {
		t.Fatalf("the operator connects to the account it pushed: %v", err)
	}
	defer nc.Close()
	if err = natsaccounts.EnsureNamespaceAssets(ctx, nc); err != nil {
		t.Fatal(err)
	}
	if err = natsaccounts.EnsureCrewAssets(ctx, nc, nsTeam, "alpha", natsaccounts.DefaultAssetLimits()); err != nil {
		t.Fatalf("a cap of exactly one crew holds one crew: %v", err)
	}
	if ns, _ := r.mgr.Namespaces(ctx); len(ns) != 1 || ns[0] != nsTeam {
		t.Errorf("namespaces %v", ns)
	}
	kc, err := nats.Connect(r.srv.URL, r.mgr.ConnectOptions(natsaccounts.KubemootAccountName)...)
	if err != nil {
		t.Fatalf("the operator connects to the KUBEMOOT account: %v", err)
	}
	kc.Close()
}

func TestComponentCredentialsAreMintedAndRotatedAtTwoThirdsOfTheirLife(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.mgr.EnsureAccount(ctx, nsTeam, 0); err != nil {
		t.Fatal(err)
	}
	id := mesh.Identity{Namespace: nsTeam, Crew: "alpha", Agent: "scout"}
	u := busacct.ComponentUser{Account: nsTeam, Namespace: nsTeam, Name: busacct.SecretName(busacct.ClassAgent, "alpha", "scout", "agent"),
		Spec: natsaccounts.UserSpec{Name: "alpha/scout/agent", Permissions: id.CrewPermissions(mesh.ComponentAgent)}}
	if wrote, err := r.mgr.EnsureCreds(ctx, u); err != nil || !wrote {
		t.Fatalf("first mint: %v %v", wrote, err)
	}
	var s corev1.Secret
	_ = r.kc.Get(ctx, types.NamespacedName{Namespace: nsTeam, Name: u.Name}, &s)
	uc, err := jwt.DecodeUserClaims(userJWT(t, s.Data[busacct.CredsKey]))
	if err != nil {
		t.Fatal(err)
	}
	if left := time.Until(time.Unix(uc.Expires, 0)); left > busacct.UserTTL || left < busacct.UserTTL-time.Hour {
		t.Fatalf("lifetime %v", left)
	}
	if wrote, _ := r.mgr.EnsureCreds(ctx, u); wrote {
		t.Fatal("a fresh credential must not be re-minted")
	}
	r.now = r.now.Add(busacct.UserTTL * 2 / 3).Add(time.Hour)
	if wrote, err := r.mgr.EnsureCreds(ctx, u); err != nil || !wrote {
		t.Fatalf("rotation after two thirds of its life: %v %v", wrote, err)
	}
}

func TestTheOperatorRefusesAnEmptyAllowList(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	_, _ = r.mgr.EnsureAccount(ctx, nsTeam, 0)
	_, err := r.mgr.EnsureCreds(ctx, busacct.ComponentUser{Account: nsTeam, Namespace: nsTeam, Name: "nats-x",
		Spec: natsaccounts.UserSpec{Name: "x", Permissions: mesh.Permissions{Publish: []string{"a"}}}})
	if err == nil {
		t.Fatal("a profile with an empty subscribe list must not be minted")
	}
}

func TestADeletedNamespaceLosesItsAccountAndSecret(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.mgr.EnsureAccount(ctx, nsTeam, 0); err != nil {
		t.Fatal(err)
	}
	if err := r.mgr.DeleteNamespace(ctx, nsTeam); err != nil {
		t.Fatal(err)
	}
	if ns, _ := r.mgr.Namespaces(ctx); len(ns) != 0 {
		t.Errorf("namespaces after delete: %v", ns)
	}
	time.Sleep(500 * time.Millisecond)
	if _, err := nats.Connect(r.srv.URL, r.mgr.ConnectOptions(nsTeam)...); err == nil {
		t.Error("the deleted account still accepts a connection")
	}
}

func TestDeletingAnAccountThatWasNeverPushedIsNotAnError(t *testing.T) {
	r := newRig(t)
	if err := r.mgr.DeleteNamespace(context.Background(), nsTeam); err != nil {
		t.Fatal(err)
	}
}

// When the server cannot be reached the account and its Secret stay, so the delete is tried again; the
// retry releases the cap and deletes.
func TestAFailedDeleteLeavesTheAccountForTheRetry(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.mgr.EnsureAccount(ctx, nsTeam, 0); err != nil {
		t.Fatal(err)
	}
	dial := r.mgr.Dial
	r.mgr.Dial = func(...nats.Option) (*nats.Conn, error) { return nil, errors.New("server down") }
	r.mgr.Close() // drops the cached system connection, so the delete must dial again
	if err := r.mgr.DeleteNamespace(ctx, nsTeam); err == nil {
		t.Fatal("a delete that cannot reach the server must fail")
	}
	if ns, _ := r.mgr.Namespaces(ctx); len(ns) != 1 {
		t.Fatalf("the account must stay for the retry: %v", ns)
	}
	r.mgr.Dial = dial
	if err := r.mgr.DeleteNamespace(ctx, nsTeam); err != nil {
		t.Fatalf("the retry: %v", err)
	}
	if ns, _ := r.mgr.Namespaces(ctx); len(ns) != 0 {
		t.Errorf("namespaces after the retry: %v", ns)
	}
}

func userJWT(t *testing.T, creds []byte) string {
	t.Helper()
	tok, err := jwt.ParseDecoratedJWT(creds)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// A Secret name is lower case, and the cluster account's name is not: a real API server refuses
// "kubemoot-nats-acct-KUBEMOOT", which a fake client does not.
func TestAnAccountsSecretNameIsALegalSecretName(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.mgr.EnsureAccount(ctx, nsTeam, 0); err != nil {
		t.Fatal(err)
	}
	var list corev1.SecretList
	if err := r.kc.List(ctx, &list, client.InNamespace(opNS)); err != nil {
		t.Fatal(err)
	}
	for _, s := range list.Items {
		if s.Name != strings.ToLower(s.Name) {
			t.Errorf("the Secret %q is not a legal name", s.Name)
		}
	}
	if len(list.Items) < 3 {
		t.Errorf("the trust, the namespace's account and the cluster account: %d Secrets", len(list.Items))
	}
}

// Every Secret the manager makes passes the API server's validation of names, labels and annotations. A
// fake client checks none of it, and a real one refuses a label such as "cluster/placement".
func TestEverySecretTheManagerMakesHasLegalMetadata(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.mgr.EnsureAccount(ctx, nsTeam, 0); err != nil {
		t.Fatal(err)
	}
	id := mesh.Identity{Namespace: nsTeam, Crew: "alpha", Agent: "scout"}
	for _, u := range []busacct.ComponentUser{
		{Account: nsTeam, Namespace: nsTeam, Name: busacct.SecretName(busacct.ClassAgent, "alpha", "scout", "agent"),
			Spec: natsaccounts.UserSpec{Name: "team/alpha/scout/agent", Permissions: id.CrewPermissions(mesh.ComponentAgent)}},
		{Account: natsaccounts.KubemootAccountName, Namespace: opNS, Name: busacct.SecretName(busacct.ClassCluster, "placement"),
			Spec: natsaccounts.UserSpec{Name: "cluster/placement", Permissions: mesh.ClusterPermissions(mesh.ClusterPlacement)}},
	} {
		if _, err := r.mgr.EnsureCreds(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	for _, ns := range []string{nsTeam, opNS} {
		var list corev1.SecretList
		if err := r.kc.List(ctx, &list, client.InNamespace(ns)); err != nil {
			t.Fatal(err)
		}
		for i := range list.Items {
			wantLegalMetadata(t, &list.Items[i])
		}
	}
}

func wantLegalMetadata(t *testing.T, s *corev1.Secret) {
	t.Helper()
	for _, msg := range validation.IsDNS1123Subdomain(s.Name) {
		t.Errorf("Secret name %q: %s", s.Name, msg)
	}
	for k, v := range s.Labels {
		for _, msg := range validation.IsQualifiedName(k) {
			t.Errorf("Secret %s label key %q: %s", s.Name, k, msg)
		}
		for _, msg := range validation.IsValidLabelValue(v) {
			t.Errorf("Secret %s label %s=%q: %s", s.Name, k, v, msg)
		}
	}
	for k := range s.Annotations {
		for _, msg := range validation.IsQualifiedName(k) {
			t.Errorf("Secret %s annotation key %q: %s", s.Name, k, msg)
		}
	}
}

// Nothing that mints a credential makes an account: an account that was dropped, or never made, cannot be given a
// fresh key by a finalizer that still needs to connect.
func TestMintingNeverMakesAnAccount(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.mgr.EnsureCreds(ctx, busacct.ComponentUser{Account: "ghost", Namespace: "ghost", Name: "nats.c.x.gateway",
		Spec: natsaccounts.UserSpec{Name: "ghost/x/gateway", Permissions: mesh.Permissions{Publish: []string{"a"}, Subscribe: []string{"b"}}}}); !errors.Is(err, busacct.ErrNoAccount) {
		t.Errorf("a credential for an account that does not exist: %v", err)
	}
	if _, err := r.mgr.MintBreakGlass(ctx, "ghost", "bg", time.Minute, false); err == nil {
		t.Error("a break-glass credential for an account that does not exist")
	}
	if names, _ := r.mgr.Namespaces(ctx); len(names) != 0 {
		t.Errorf("minting made accounts: %v", names)
	}
}

// A namespace called kubemoot (the operator's own) and the KUBEMOOT account have Secrets, and so keys, of their own.
func TestTheClusterAccountAndANamespaceCalledKubemootDoNotShareAKey(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.mgr.EnsureAccount(ctx, "kubemoot", 0); err != nil {
		t.Fatal(err)
	}
	var cluster, ns corev1.Secret
	if err := r.kc.Get(ctx, types.NamespacedName{Namespace: opNS, Name: "kubemoot-nats-cluster"}, &cluster); err != nil {
		t.Fatal(err)
	}
	if err := r.kc.Get(ctx, types.NamespacedName{Namespace: opNS, Name: "kubemoot-nats-acct-kubemoot"}, &ns); err != nil {
		t.Fatal(err)
	}
	if string(cluster.Data["seed"]) == string(ns.Data["seed"]) {
		t.Error("the namespace and the cluster account share a key")
	}
}

// A changed permission template reaches a credential that is not yet due: the profile hash differs, so it is minted again.
func TestAChangedProfileIsMintedAgainAtOnce(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.mgr.EnsureAccount(ctx, nsTeam, 0); err != nil {
		t.Fatal(err)
	}
	u := busacct.ComponentUser{Account: nsTeam, Namespace: nsTeam, Name: "nats.c.alpha.gateway",
		Spec: natsaccounts.UserSpec{Name: "team/alpha/gateway", Permissions: mesh.Permissions{Publish: []string{"a"}, Subscribe: []string{"b"}}}}
	if wrote, err := r.mgr.EnsureCreds(ctx, u); err != nil || !wrote {
		t.Fatalf("first: %v %v", wrote, err)
	}
	if wrote, _ := r.mgr.EnsureCreds(ctx, u); wrote {
		t.Fatal("an unchanged profile is not minted again")
	}
	var before corev1.Secret
	_ = r.kc.Get(ctx, types.NamespacedName{Namespace: nsTeam, Name: u.Name}, &before)
	oldUser, err := jwt.DecodeUserClaims(userJWT(t, before.Data[busacct.CredsKey]))
	if err != nil {
		t.Fatal(err)
	}
	u.Spec.Permissions.Publish = []string{"a", "c"}
	if wrote, err := r.mgr.EnsureCreds(ctx, u); err != nil || !wrote {
		t.Errorf("a changed profile must be minted again: %v %v", wrote, err)
	}
	// The superseded user is revoked in the account, so its old credential stops working.
	if !r.revoked(t, oldUser.Subject) {
		t.Errorf("the superseded user %s is not revoked", oldUser.Subject)
	}
}

func TestSecretNamesNameTheComponentUnambiguously(t *testing.T) {
	a := busacct.SecretName(busacct.ClassAgent, "a-b", "c", "agent")
	b := busacct.SecretName(busacct.ClassAgent, "a", "b-c", "agent")
	if a == b || a != "nats.a.a-b.c.agent" {
		t.Errorf("%q %q", a, b)
	}
	if busacct.SecretName(busacct.ClassCrew, "mcp", "gateway") == busacct.SecretName(busacct.ClassMCP, "gateway") {
		t.Error("a crew called mcp and an MCP server called gateway share a Secret")
	}
}

// revoked reports whether any account Secret of the operator's namespace lists the user key as revoked.
func (r *rig) revoked(t *testing.T, userKey string) bool {
	t.Helper()
	var list corev1.SecretList
	if err := r.kc.List(context.Background(), &list, client.InNamespace(opNS)); err != nil {
		t.Fatal(err)
	}
	for i := range list.Items {
		if strings.Contains(list.Items[i].Annotations["kubemoot.ai/nats-revoked"], userKey) {
			return true
		}
	}
	return false
}
