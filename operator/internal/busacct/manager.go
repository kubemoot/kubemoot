/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package busacct is the operator's side of the bus accounts: it holds the trust, signs one account
// per namespace and the KUBEMOOT account, pushes them to the server's resolver, and mints the
// credentials components use. The server never calls Kubemoot; everything here runs on the
// operator's own schedule.
package busacct

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
)

// Names of the Secrets the operator keeps in its own namespace.
const (
	// TrustSecret holds the operator and system account seeds. It is created by bus-init (before
	// the NATS server starts, which needs the public half) and read by the operator.
	TrustSecret = "kubemoot-nats-trust"
	// TrustOperatorKey and TrustSystemKey are its keys.
	TrustOperatorKey = "operator.nk"
	TrustSystemKey   = "system.nk"

	accountSecretPrefix = "kubemoot-nats-acct-"
	clusterSecretName   = "kubemoot-nats-cluster"
	accountSeedKey      = "seed"
	// LabelAccount marks an account's Secret and names the account.
	LabelAccount = "kubemoot.ai/nats-account"
	// annotationRevoked holds the account's revocations: user public key to unix time.
	annotationRevoked = "kubemoot.ai/nats-revoked"
	// annotationCap holds the account's storage cap in bytes, as the Moot last set it.
	annotationCap = "kubemoot.ai/nats-storage-cap"

	// annotationNoStorage marks an account that has not had JetStream yet, from its making until its
	// own streams and buckets are all there. No component gets a credential before that, so a marked account holds no
	// data. An account made before the mark existed has none, and counts as one that had.
	annotationNoStorage = "kubemoot.ai/nats-no-storage-yet"

	// operatorUser is the name of the operator's own user in an account, in the server's logs.
	operatorUser = "kubemoot-operator"

	// operatorInbox is the reply prefix of the operator's connections.
	operatorInbox = "_INBOX.operator"
	// connectionTTL is the life of the operator's own connection credentials; each (re)connect
	// mints a new one.
	connectionTTL = time.Hour
)

// ErrNoTrust is returned while the trust Secret does not exist: the server cannot have been
// configured, so nothing else can be done.
var ErrNoTrust = errors.New("the NATS trust Secret " + TrustSecret +
	" does not exist: run bus-init and give the server its public half")

// Manager signs and pushes accounts and mints users.
type Manager struct {
	// Client reads and writes Secrets in OperatorNamespace.
	Client            client.Client
	OperatorNamespace string
	// DefaultCap is the storage cap of a namespace that sets none.
	DefaultCap int64
	// KubemootCap is the storage cap of the KUBEMOOT account: the cluster-wide assets. Zero means 1GiB.
	KubemootCap int64
	// Limits are the sizes of a crew's assets.
	Limits natsaccounts.AssetLimits
	// Cluster are the sizes of the KUBEMOOT account's assets.
	Cluster natsaccounts.ClusterLimits
	// Dial opens a connection to the server with the given options; it carries the install's TLS
	// settings. Nil means nats.Connect on URL.
	Dial func(opts ...nats.Option) (*nats.Conn, error)
	// Now is the clock.
	Now func() time.Time

	mu     sync.Mutex
	auth   *natsaccounts.Authority
	pushed map[string]string // account name to the fingerprint last pushed
	sys    *nats.Conn
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) dial(opts ...nats.Option) (*nats.Conn, error) {
	if m.Dial == nil {
		return nil, errors.New("the bus manager has no way to reach NATS")
	}
	return m.Dial(append([]nats.Option{nats.Timeout(5 * time.Second)}, opts...)...)
}

// Authority loads the trust once.
func (m *Manager) Authority(ctx context.Context) (*natsaccounts.Authority, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.authorityLocked(ctx)
}

func (m *Manager) authorityLocked(ctx context.Context) (*natsaccounts.Authority, error) {
	if m.auth != nil {
		return m.auth, nil
	}
	var s corev1.Secret
	err := m.Client.Get(ctx, types.NamespacedName{Namespace: m.OperatorNamespace, Name: TrustSecret}, &s)
	if apierrors.IsNotFound(err) {
		return nil, ErrNoTrust
	}
	if err != nil {
		return nil, err
	}
	a, err := natsaccounts.NewAuthority(natsaccounts.Trust{OperatorSeed: s.Data[TrustOperatorKey],
		SystemAccountSeed: s.Data[TrustSystemKey]})
	if err != nil {
		return nil, fmt.Errorf("the NATS trust Secret is unusable: %w", err)
	}
	m.auth = a
	return a, nil
}

// ErrNoAccount is returned for an account whose key the operator does not hold: it was never ensured, or it was
// dropped. Only EnsureAccount makes an account; nothing that mints a credential does, so a namespace being
// deleted cannot be given a fresh key by a finalizer that still needs to connect.
var ErrNoAccount = errors.New("no NATS account for it")

// seed returns the seed of an account's key.
func (m *Manager) seed(ctx context.Context, name string) ([]byte, *corev1.Secret, error) {
	key := types.NamespacedName{Namespace: m.OperatorNamespace, Name: accountSecretName(name)}
	var s corev1.Secret
	err := m.Client.Get(ctx, key, &s)
	if apierrors.IsNotFound(err) {
		return nil, nil, fmt.Errorf("%s: %w", name, ErrNoAccount)
	}
	if err != nil {
		return nil, nil, err
	}
	return s.Data[accountSeedKey], &s, nil
}

// ensureSeed makes an account's key and its Secret the first time.
func (m *Manager) ensureSeed(ctx context.Context, name string) error {
	key := types.NamespacedName{Namespace: m.OperatorNamespace, Name: accountSecretName(name)}
	err := m.Client.Get(ctx, key, &corev1.Secret{})
	if err == nil || !apierrors.IsNotFound(err) {
		return err
	}
	seed, err := natsaccounts.NewAccountSeed()
	if err != nil {
		return err
	}
	s := corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace,
		Labels: map[string]string{LabelAccount: name, "app.kubernetes.io/managed-by": operatorUser}},
		Data: map[string][]byte{accountSeedKey: seed}}
	if name != natsaccounts.KubemootAccountName {
		s.Annotations = map[string]string{annotationNoStorage: "true"}
	}
	return m.Client.Create(ctx, &s)
}

// accountSecretName is the name of an account's Secret. A namespace's is kubemoot-nats-acct-<namespace>; the
// cluster account's has a name of its own, because a namespace called "kubemoot" (the operator's own) would otherwise
// share a Secret, and so a key, with the KUBEMOOT account.
func accountSecretName(account string) string {
	if account == natsaccounts.KubemootAccountName {
		return clusterSecretName
	}
	return accountSecretPrefix + account
}

// Namespaces lists the namespaces that have an account.
func (m *Manager) Namespaces(ctx context.Context) ([]string, error) {
	var list corev1.SecretList
	err := m.Client.List(ctx, &list, client.InNamespace(m.OperatorNamespace), client.HasLabels{LabelAccount})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range list.Items {
		if n := s.Labels[LabelAccount]; n != natsaccounts.KubemootAccountName {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out, nil
}

// account signs one account's current certificate.
func (m *Manager) account(ctx context.Context, name string) (*natsaccounts.Account, error) {
	auth, err := m.authorityLocked(ctx)
	if err != nil {
		return nil, err
	}
	kmSeed, _, err := m.seed(ctx, natsaccounts.KubemootAccountName)
	if err != nil {
		return nil, err
	}
	kmPub, err := natsaccounts.PublicKey(kmSeed)
	if err != nil {
		return nil, err
	}
	seed, secret, err := m.seed(ctx, name)
	if err != nil {
		return nil, err
	}
	if name == natsaccounts.KubemootAccountName {
		feeds, ferr := m.feeds(ctx, kmPub)
		if ferr != nil {
			return nil, ferr
		}
		return auth.Account(seed, natsaccounts.KubemootAccountSpec(m.kubemootCap(), feeds))
	}
	return auth.Account(seed, natsaccounts.NamespaceAccountSpec(name, m.capOf(secret), kmPub, revocations(secret)))
}

func (m *Manager) kubemootCap() int64 {
	if m.KubemootCap > 0 {
		return m.KubemootCap
	}
	return 1 << 30
}

// capOf is the storage cap last recorded on an account's Secret, or the default.
func (m *Manager) capOf(s *corev1.Secret) int64 {
	if v, err := strconv.ParseInt(s.Annotations[annotationCap], 10, 64); err == nil && v > 0 {
		return v
	}
	return m.DefaultCap
}

// recordCap remembers the cap so every later signing of the account carries it.
func (m *Manager) recordCap(ctx context.Context, namespace string, capBytes int64) error {
	_, secret, err := m.seed(ctx, namespace)
	if err != nil {
		return err
	}
	want := strconv.FormatInt(capBytes, 10)
	if secret.Annotations[annotationCap] == want {
		return nil
	}
	if secret.Annotations == nil {
		secret.Annotations = map[string]string{}
	}
	secret.Annotations[annotationCap] = want
	return m.Client.Update(ctx, secret)
}

// feeds is what the KUBEMOOT account imports: each namespace's live feed, with the token that
// namespace's account signed.
func (m *Manager) feeds(ctx context.Context, kmPub string) ([]natsaccounts.Import, error) {
	auth, err := m.authorityLocked(ctx)
	if err != nil {
		return nil, err
	}
	nss, err := m.Namespaces(ctx)
	if err != nil {
		return nil, err
	}
	var out []natsaccounts.Import
	for _, ns := range nss {
		seed, secret, serr := m.seed(ctx, ns)
		if serr != nil {
			return nil, serr
		}
		acc, aerr := auth.Account(seed, natsaccounts.NamespaceAccountSpec(ns, 0, kmPub, revocations(secret)))
		if aerr != nil {
			return nil, aerr
		}
		imp, ierr := natsaccounts.FeedImports(acc, ns, kmPub)
		if ierr != nil {
			return nil, ierr
		}
		out = append(out, imp...)
	}
	return out, nil
}

// EnsureAccount signs the namespace's account and the KUBEMOOT account and pushes each that has
// changed since the last push (every account once after a restart). capBytes zero means the default.
func (m *Manager) EnsureAccount(ctx context.Context, namespace string, capBytes int64) (*natsaccounts.Account, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if capBytes <= 0 {
		capBytes = m.DefaultCap
	}
	for _, name := range []string{namespace, natsaccounts.KubemootAccountName} {
		if err := m.ensureSeed(ctx, name); err != nil {
			return nil, err
		}
	}
	if err := m.recordCap(ctx, namespace, capBytes); err != nil {
		return nil, err
	}
	acc, err := m.account(ctx, namespace)
	if err != nil {
		return nil, err
	}
	// The KUBEMOOT account imports every namespace's feed, so it is signed after this namespace's
	// account exists.
	km, err := m.account(ctx, natsaccounts.KubemootAccountName)
	if err != nil {
		return nil, err
	}
	for _, a := range []*natsaccounts.Account{acc, km} {
		if err = m.pushLocked(ctx, a); err != nil {
			return nil, fmt.Errorf("account %s: %w", a.Name, err)
		}
	}
	return acc, nil
}

// fingerprint identifies the content of a certificate without its issue time.
func fingerprint(a *natsaccounts.Account) string { return natsaccounts.Fingerprint(a.JWT) }

func (m *Manager) pushLocked(ctx context.Context, a *natsaccounts.Account) error {
	if m.pushed == nil {
		m.pushed = map[string]string{}
	}
	fp := fingerprint(a)
	if m.pushed[a.Name] == fp {
		return nil
	}
	nc, err := m.systemLocked(ctx)
	if err != nil {
		return err
	}
	if err = natsaccounts.Push(nc, a.JWT, 10*time.Second); err != nil {
		return err
	}
	m.pushed[a.Name] = fp
	return nil
}

// systemLocked is the operator's system connection, opened when first needed and kept. Its
// credential is minted from the system account's key, which only the operator holds; it can push
// and drop certificates and watch connection events, and reads no data.
func (m *Manager) systemLocked(ctx context.Context) (*nats.Conn, error) {
	if m.sys != nil && !m.sys.IsClosed() {
		return m.sys, nil
	}
	auth, err := m.authorityLocked(ctx)
	if err != nil {
		return nil, err
	}
	nc, err := m.dial(m.userCallbacks(func() (natsaccounts.Creds, error) {
		return auth.System().MintUser(natsaccounts.UserSpec{Name: "kubemoot-operator-system", Tags: []string{"system"},
			Permissions: natsaccounts.SystemPermissions(), TTL: connectionTTL})
	}), nats.CustomInboxPrefix(natsaccounts.SystemInboxPrefix), nats.MaxReconnects(-1))
	if err != nil {
		return nil, fmt.Errorf("connecting to the NATS system account: %w", err)
	}
	m.sys = nc
	return nc, nil
}

// userCallbacks presents a freshly minted certificate at every connect and reconnect, so the operator's own
// connections never hold a credential that has expired. The JWT callback chooses the credential (minting a new one
// when the current has passed two thirds of its life) and the signature callback signs with that same credential:
// the two run one after the other in one handshake, and a re-mint between them would pair a signature with the
// wrong certificate.
func (m *Manager) userCallbacks(mint func() (natsaccounts.Creds, error)) nats.Option {
	var mu sync.Mutex
	var cur natsaccounts.Creds
	return func(o *nats.Options) error {
		o.UserJWT = func() (string, error) {
			mu.Lock()
			defer mu.Unlock()
			if cur.JWT == "" || m.now().After(cur.Expires.Add(-connectionTTL/3)) {
				c, err := mint()
				if err != nil {
					return "", err
				}
				cur = c
			}
			return cur.JWT, nil
		}
		o.SignatureCB = func(nonce []byte) ([]byte, error) {
			mu.Lock()
			defer mu.Unlock()
			return cur.Sign(nonce)
		}
		return nil
	}
}

// ConnectOptions are the options of the operator's connection to an account ("KUBEMOOT" or a
// namespace): a certificate minted at each connect, signed by the account's own key, and the
// operator's inbox prefix. The account must have been ensured.
func (m *Manager) ConnectOptions(account string) []nats.Option {
	mint := func() (natsaccounts.Creds, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		m.mu.Lock()
		defer m.mu.Unlock()
		acc, err := m.account(ctx, account)
		if err != nil {
			return natsaccounts.Creds{}, err
		}
		all := allSubjects()
		return acc.MintUser(natsaccounts.UserSpec{Name: operatorUser, Tags: []string{"operator"},
			Permissions: all, TTL: connectionTTL})
	}
	return []nats.Option{m.userCallbacks(mint), nats.CustomInboxPrefix(operatorInbox)}
}

// Close closes the system connection.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sys != nil {
		m.sys.Close()
	}
}

// StorageSeen records that the account has JetStream, so it may hold streams from now on.
func (m *Manager) StorageSeen(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, secret, err := m.seed(ctx, name)
	if err != nil {
		return err
	}
	if _, marked := secret.Annotations[annotationNoStorage]; !marked {
		return nil
	}
	delete(secret.Annotations, annotationNoStorage)
	return m.Client.Update(ctx, secret)
}

// NeverHadStorage reports whether the account never had JetStream, so that nothing can be in it. A server whose
// JetStream is down answers as if the account had none; this tells the two apart.
func (m *Manager) NeverHadStorage(ctx context.Context, name string) (bool, error) {
	_, secret, err := m.seed(ctx, name)
	if err != nil {
		return false, err
	}
	_, marked := secret.Annotations[annotationNoStorage]
	return marked, nil
}

// PushAgain forgets that the account was pushed, so the next EnsureAccount pushes it. The server decides whether an
// account gets JetStream only when it receives the account's certificate: an account it refused, because the caps of the
// others left no room, stays without it after room appears until it is pushed again.
func (m *Manager) PushAgain(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.pushed, name)
}

// DeleteNamespace drops a namespace's account from the server, with the data in it, and removes its
// Secret. An account that was never pushed is not an error.
func (m *Manager) DeleteNamespace(ctx context.Context, namespace string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	auth, err := m.authorityLocked(ctx)
	if err != nil {
		return err
	}
	seed, secret, err := m.seed(ctx, namespace)
	if errors.Is(err, ErrNoAccount) {
		return nil
	}
	if err != nil {
		return err
	}
	pub, err := natsaccounts.PublicKey(seed)
	if err != nil {
		return err
	}
	nc, err := m.systemLocked(ctx)
	if err != nil {
		return err
	}
	// The server keeps a deleted account loaded with its storage cap until it restarts: release the cap
	// first, so the next account is not refused as not fitting the file store.
	if err = auth.ReleaseStorage(nc, 10*time.Second, seed, namespace); err != nil {
		return err
	}
	// The server now holds the account without storage, revocations or exports: if the delete below
	// fails, the next reconcile must push the full certificate again, not skip it as already pushed.
	delete(m.pushed, namespace)
	if err = auth.Delete(nc, 10*time.Second, pub); err != nil {
		return err
	}
	delete(m.pushed, namespace)
	if err = m.Client.Delete(ctx, secret); client.IgnoreNotFound(err) != nil {
		return err
	}
	// The KUBEMOOT account no longer imports the namespace's feed.
	km, err := m.account(ctx, natsaccounts.KubemootAccountName)
	if err != nil {
		return err
	}
	return m.pushLocked(ctx, km)
}
