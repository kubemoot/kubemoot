/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package busacct

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
)

const (
	// CredsKey is the key of a credential Secret holding the .creds file.
	CredsKey = "nats.creds"
	// SecretPrefix starts the name of every component credential Secret. The next token names the class of
	// component (below), so no two classes can name the same Secret, and every token after it is one DNS label.
	SecretPrefix = "nats."
	// UserTTL is how long a component's certificate lives. The operator re-mints at two thirds of
	// that life into the same Secret; the kubelet refreshes the mounted file and a client reads it
	// at its next connect.
	UserTTL = 30 * 24 * time.Hour

	annotationExpires = "kubemoot.ai/nats-expires"
	// annotationProfile holds a hash of what the user may do. A Secret whose hash differs from the profile the
	// operator would mint today is re-minted at once, so a changed template reaches existing credentials without
	// waiting for them to age.
	annotationProfile = "kubemoot.ai/nats-profile"
	labelComponent    = "kubemoot.ai/nats-component"
	labelManagedBy    = "app.kubernetes.io/managed-by"
)

// allSubjects is the operator's own user inside one account: the operator creates every asset, so
// it needs the whole account. It is never given to a component.
func allSubjects() mesh.Permissions {
	return mesh.Permissions{Publish: []string{">"}, Subscribe: []string{">"}}
}

// The classes of component a credential Secret is for.
const (
	ClassAgent   = "a" // one component of one agent: nats.a.<crew>.<agent>.<component>
	ClassCrew    = "c" // one crew-level component: nats.c.<crew>.<component>
	ClassMCP     = "m" // an MCP server: nats.m.<server>
	ClassIndexer = "i" // an indexing Job: nats.i.<ragsource>
	ClassCluster = "k" // a cluster-wide component: nats.k.<component>
	ClassMoot    = "d" // a Moot's door: nats.d.door
	ClassStore   = "s" // a Moot's store, in the operator's namespace: nats.s.<namespace>
)

// SecretName is the name of a component's credential Secret: "nats." and the class, then the labels that name the
// component, separated by dots. A DNS label holds no dot, so the name says unambiguously which component it is
// for: "a-b" with agent "c" and "a" with agent "b-c" are different Secrets.
func SecretName(class string, labels ...string) string {
	return SecretPrefix + class + "." + strings.Join(labels, ".")
}

// ComponentUser describes the Secret to keep fresh: where it lives, whose it is, and what it may do.
type ComponentUser struct {
	// Account is the account the user belongs to: a namespace, or KUBEMOOT.
	Account string
	// Namespace and Name locate the Secret; Name is SecretName(class, labels...).
	Namespace, Name string
	// Spec names the user in the server's logs and carries its permissions. TTL is set by the manager.
	Spec natsaccounts.UserSpec
	// Owner, when set, is the object the Secret is deleted with.
	Owner client.Object
}

// EnsureCreds creates the component's credential Secret, or re-mints it when two thirds of its life
// have passed. It returns whether it wrote.
func (m *Manager) EnsureCreds(ctx context.Context, u ComponentUser) (bool, error) {
	key := types.NamespacedName{Namespace: u.Namespace, Name: u.Name}
	var cur corev1.Secret
	err := m.Client.Get(ctx, key, &cur)
	if err == nil && !m.dueForRotation(&cur, u) {
		return false, nil
	}
	if err != nil && !apierrors.IsNotFound(err) {
		return false, err
	}
	m.mu.Lock()
	acc, aerr := m.account(ctx, u.Account)
	m.mu.Unlock()
	if aerr != nil {
		return false, aerr
	}
	spec := u.Spec
	spec.TTL = UserTTL
	creds, err2 := acc.MintUser(spec)
	if err2 != nil {
		return false, err2
	}
	// A user whose permissions changed is revoked at once: its old credential holds grants the profile no longer
	// names (a crew that was removed from a door's list) and would otherwise stay valid until it expires. The
	// revocation comes before the new Secret is written: it is idempotent, and a failure leaves the old Secret and
	// its profile, so the next call finds the same superseded user and tries again.
	if superseded := m.supersededUser(&cur, u); superseded != "" {
		if err = m.Revoke(ctx, u.Account, superseded); err != nil {
			return false, err
		}
	}
	return true, m.writeSecret(ctx, &cur, key, u, creds)
}

// supersededUser is the public key of the user in the existing Secret when the new profile replaces it with different
// permissions, and "" for a first mint or a rotation of the same profile.
func (m *Manager) supersededUser(cur *corev1.Secret, u ComponentUser) string {
	if cur.Name == "" || cur.Annotations[annotationProfile] == "" || cur.Annotations[annotationProfile] == profileHash(u) {
		return ""
	}
	token, err := jwt.ParseDecoratedJWT(cur.Data[CredsKey])
	if err != nil {
		return ""
	}
	claims, err := jwt.DecodeUserClaims(token)
	if err != nil {
		return ""
	}
	return claims.Subject
}

func (m *Manager) dueForRotation(s *corev1.Secret, u ComponentUser) bool {
	exp, err := strconv.ParseInt(s.Annotations[annotationExpires], 10, 64)
	if err != nil || len(s.Data[CredsKey]) == 0 || s.Annotations[annotationProfile] != profileHash(u) {
		return true
	}
	left := time.Unix(exp, 0).Sub(m.now())
	return left < UserTTL/3
}

func (m *Manager) writeSecret(ctx context.Context, cur *corev1.Secret, key types.NamespacedName,
	u ComponentUser, c natsaccounts.Creds) error {
	expires := strconv.FormatInt(c.Expires.Unix(), 10)
	profile := profileHash(u)
	if cur.Name != "" {
		cur.Data = map[string][]byte{CredsKey: c.File}
		if cur.Annotations == nil {
			cur.Annotations = map[string]string{}
		}
		cur.Annotations[annotationExpires], cur.Annotations[annotationProfile] = expires, profile
		return m.Client.Update(ctx, cur)
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace,
		Labels:      map[string]string{labelManagedBy: operatorUser, labelComponent: labelValue(u.Spec.Name)},
		Annotations: map[string]string{annotationExpires: expires, annotationProfile: profile}},
		Type: corev1.SecretTypeOpaque, Data: map[string][]byte{CredsKey: c.File}}
	if u.Owner != nil {
		// The owner reference is built from the scheme: an object read from the cache carries no kind.
		if err := controllerutil.SetControllerReference(u.Owner, secret, m.Client.Scheme()); err != nil {
			return err
		}
	}
	return m.Client.Create(ctx, secret)
}

// Revoke makes the account refuse a user from now on, and pushes the account. Use it for a
// credential that must stop working before it expires.
func (m *Manager) Revoke(ctx context.Context, namespace, userPublicKey string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, secret, err := m.seed(ctx, namespace)
	if err != nil {
		return err
	}
	rev := map[string]int64{}
	if raw := secret.Annotations[annotationRevoked]; raw != "" {
		_ = json.Unmarshal([]byte(raw), &rev)
	}
	rev[userPublicKey] = m.now().Unix()
	// A revocation older than the longest credential's life has nothing left to refuse: the
	// credential has expired by itself. Dropping it keeps the account certificate small.
	for k, at := range rev {
		if m.now().Sub(time.Unix(at, 0)) > UserTTL {
			delete(rev, k)
		}
	}
	raw, _ := json.Marshal(rev)
	if secret.Annotations == nil {
		secret.Annotations = map[string]string{}
	}
	secret.Annotations[annotationRevoked] = string(raw)
	if err = m.Client.Update(ctx, secret); err != nil {
		return err
	}
	acc, err := m.account(ctx, namespace)
	if err != nil {
		return err
	}
	return m.pushLocked(ctx, acc)
}

// revocations reads an account Secret's revocations.
func revocations(s *corev1.Secret) map[string]time.Time {
	raw := s.Annotations[annotationRevoked]
	if raw == "" {
		return nil
	}
	var rev map[string]int64
	if json.Unmarshal([]byte(raw), &rev) != nil {
		return nil
	}
	out := make(map[string]time.Time, len(rev))
	for k, v := range rev {
		out[k] = time.Unix(v, 0)
	}
	return out
}

// BreakGlassMaxTTL is the longest a break-glass credential may live.
const BreakGlassMaxTTL = time.Hour

// BreakGlassNamePrefix starts the name of every break-glass user, which is how the server's logs
// and connection events tell them apart.
const BreakGlassNamePrefix = "breakglass/"

// MintBreakGlass signs a short-lived user for one namespace's account, with the break-glass profile.
// The account must exist. The credential is returned to the caller, which stores it where the person
// who asked can read it and nowhere else.
func (m *Manager) MintBreakGlass(ctx context.Context, namespace, name string, ttl time.Duration,
	write bool) (natsaccounts.Creds, error) {
	if ttl <= 0 || ttl > BreakGlassMaxTTL {
		return natsaccounts.Creds{}, fmt.Errorf("a break-glass credential lives at most %s", BreakGlassMaxTTL)
	}
	nss, err := m.Namespaces(ctx)
	if err != nil {
		return natsaccounts.Creds{}, err
	}
	if !slices.Contains(nss, namespace) {
		return natsaccounts.Creds{}, fmt.Errorf("namespace %s has no NATS account", namespace)
	}
	m.mu.Lock()
	acc, err := m.account(ctx, namespace)
	m.mu.Unlock()
	if err != nil {
		return natsaccounts.Creds{}, err
	}
	return acc.MintUser(natsaccounts.UserSpec{Name: BreakGlassNamePrefix + name, Tags: []string{"breakglass"},
		Permissions: mesh.BreakGlassPermissions(write), TTL: ttl})
}

// WatchConnections logs each connection a break-glass user makes, from the server's connection
// events on the system account: who connected, to which account, from where. It returns when ctx ends.
// The record of who looked at a namespace is the BusAccess, the operator's log line at issue, and these.
func (m *Manager) WatchConnections(ctx context.Context, log func(msg string, kv ...any)) error {
	nc, err := m.System(ctx)
	if err != nil {
		return err
	}
	sub, err := nc.Subscribe("$SYS.ACCOUNT.*.CONNECT", func(msg *nats.Msg) {
		var ev struct {
			Client struct {
				Name    string `json:"name"`
				User    string `json:"user"`
				NameTag string `json:"name_tag"`
				Acc     string `json:"acc"`
				Host    string `json:"host"`
			} `json:"client"`
		}
		if json.Unmarshal(msg.Data, &ev) != nil || !breakGlassUser(ev.Client.User, ev.Client.Name, ev.Client.NameTag) {
			return
		}
		log("A break-glass credential connected", "user", ev.Client.User, "name", ev.Client.NameTag,
			"account", ev.Client.Acc, "host", ev.Client.Host)
	})
	if err != nil {
		return err
	}
	<-ctx.Done()
	return sub.Drain()
}

// System is the operator's system connection.
func (m *Manager) System(ctx context.Context) (*nats.Conn, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.systemLocked(ctx)
}

func breakGlassUser(names ...string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(n, BreakGlassNamePrefix) })
}

// labelValue turns a user's name ("team/alpha/scout/agent") into a legal label value: the slashes become
// dots, and the value is at most 63 characters.
func labelValue(name string) string {
	v := strings.ReplaceAll(name, "/", ".")
	if len(v) > maxLabelValue {
		v = v[len(v)-maxLabelValue:]
	}
	return strings.Trim(v, "._-")
}

// maxLabelValue is the longest value a Kubernetes label holds.
const maxLabelValue = 63

// profileHash identifies what a component's user is and may do: its account, its name and both allow lists.
func profileHash(u ComponentUser) string {
	h := sha256.New()
	for _, part := range append(append([]string{u.Account, u.Spec.Name}, u.Spec.Permissions.Publish...),
		append([]string{"|"}, u.Spec.Permissions.Subscribe...)...) {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
