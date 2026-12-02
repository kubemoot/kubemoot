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
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	authorizationv1 "k8s.io/api/authorization/v1"
)

// The door verifies a person's OpenID Connect ID token against one issuer the install names:
// any OIDC provider (Dex is the reference one). Kubemoot ships no provider. The token is
// checked by the maintained go-oidc library (issuer, audience, expiry) over a key set that
// reads the issuer's JWKS, and the person is the configured claims of a token that passed.
// Kubernetes never sees the person: the API server does not trust this issuer, and the
// verified person is a principal of this door only.
const (
	// EnvOIDC is the JSON object of OIDCConfig the operator writes for a gateway.
	EnvOIDC = "ACCESS_OIDC"
	// IssuerOIDC is the issuer of the principals this verifier names.
	IssuerOIDC = "oidc"
	// DefaultUsernameClaim is the claim that names the person when none is configured.
	DefaultUsernameClaim = "sub"

	oidcWait         = 10 * time.Second
	oidcMaxBody      = 1 << 20
	oidcNotBeforeLag = 30 * time.Second
	// oidcMinRefetch is the least time between two reads of the issuer's keys, so a caller who
	// sends tokens with made-up key ids cannot make the door call the issuer in a loop.
	oidcMinRefetch = 30 * time.Second
	// oidcKeyMaxAge is how long a read of the keys is used: a key the issuer withdrew stops
	// verifying after this at the latest.
	oidcKeyMaxAge = time.Hour
	maxGroups     = 64
	maxCABundle   = 64 * 1024
)

// ErrOIDCConfig marks an invalid ACCESS_OIDC value.
var ErrOIDCConfig = errors.New("invalid OIDC configuration")

// errIssuerUnavailable means the issuer could not be asked, which is not a verdict on the token.
var errIssuerUnavailable = errors.New("the identity provider could not be reached")

// idTokenAlgs are the signature algorithms a token may use: the asymmetric ones issuers sign
// with. "none" and the shared-secret algorithms are never accepted, whatever the token says.
var idTokenAlgs = []string{
	oidc.RS256, oidc.RS384, oidc.RS512, oidc.ES256, oidc.ES384, oidc.ES512, oidc.PS256, oidc.EdDSA,
}

// OIDCConfig is the issuer a door verifies. The JSON names are the ones of
// Crew.spec.discussion.access.oidc, so the operator renders the object as it is.
type OIDCConfig struct {
	// IssuerURL is the issuer's https URL, exactly as it appears in the tokens' iss claim.
	IssuerURL string `json:"issuerURL"`
	// Audience is the client id a token must be issued for (its aud).
	Audience string `json:"audience"`
	// UsernameClaim names the person; empty means "sub". Choose a claim that never changes.
	UsernameClaim string `json:"usernameClaim,omitempty"`
	// GroupsClaim lists the person's groups; empty means no groups.
	GroupsClaim string `json:"groupsClaim,omitempty"`
	// CABundle is PEM certificates that sign the issuer's TLS certificate, for a private issuer.
	CABundle string `json:"caBundle,omitempty"`
}

// ParseOIDC reads the ACCESS_OIDC value. An empty value is no OIDC verifier.
func ParseOIDC(raw string) (*OIDCConfig, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var c OIDCConfig
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil || dec.More() {
		return nil, fmt.Errorf("%w: %s must be one JSON object", ErrOIDCConfig, EnvOIDC)
	}
	if err := c.normalize(); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *OIDCConfig) normalize() error {
	u, err := url.Parse(c.IssuerURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%w: issuerURL must be an https URL with no credentials, query or fragment", ErrOIDCConfig)
	}
	if c.Audience == "" {
		return fmt.Errorf("%w: audience is required: a token is accepted only when it was issued for it", ErrOIDCConfig)
	}
	if c.UsernameClaim == "" {
		c.UsernameClaim = DefaultUsernameClaim
	}
	if len(c.CABundle) > maxCABundle {
		return fmt.Errorf("%w: caBundle is larger than %d bytes", ErrOIDCConfig, maxCABundle)
	}
	return nil
}

// OIDCVerifier is the Verifier of a person's ID token. It asks the issuer for its metadata
// and keys on first use and again as they change, so an issuer that is down when the door
// starts does not keep the door down: until it answers, a token is neither accepted nor
// refused as invalid, and the door answers 503.
type OIDCVerifier struct {
	cfg    OIDCConfig
	client *http.Client
	now    func() time.Time

	mu       sync.Mutex
	verifier *oidc.IDTokenVerifier
	tried    time.Time
}

// NewOIDCVerifier returns the verifier of cfg. client, nil for the default, asks the issuer;
// with the default, cfg.CABundle is trusted in addition to the system roots. now, nil for the
// clock, is the time tokens are checked at.
func NewOIDCVerifier(cfg OIDCConfig, client *http.Client, now func() time.Time) (*OIDCVerifier, error) {
	if err := cfg.normalize(); err != nil {
		return nil, err
	}
	if client == nil {
		var err error
		if client, err = oidcHTTPClient(cfg.CABundle); err != nil {
			return nil, err
		}
	}
	if now == nil {
		now = time.Now
	}
	return &OIDCVerifier{cfg: cfg, client: client, now: now}, nil
}

// oidcHTTPClient trusts the system roots and the bundle, follows no redirect and gives up after
// a bounded time.
func oidcHTTPClient(bundle string) (*http.Client, error) {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if bundle != "" && !pool.AppendCertsFromPEM([]byte(bundle)) {
		return nil, fmt.Errorf("%w: caBundle holds no PEM certificate", ErrOIDCConfig)
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return &http.Client{
		Transport:     tr,
		Timeout:       oidcWait,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

// Verify checks the bearer token. A request with none is ErrNoCredential. A token that is
// not this issuer's, or fails any check, is ErrInvalid and never anonymous. A check that could
// not be made (the issuer cannot be reached) is another error and the door answers 503.
func (v *OIDCVerifier) Verify(r *http.Request) (*Identity, error) {
	token := BearerToken(r)
	if token == "" {
		return nil, ErrNoCredential
	}
	// A token another issuer signed (a Kubernetes token, a service's token) is refused here
	// without asking the issuer, and is never sent anywhere.
	claims, ok := parseTokenClaims(token)
	if !ok {
		return nil, ErrInvalid
	}
	if iss, _ := claims.payload["iss"].(string); iss != v.cfg.IssuerURL {
		return nil, ErrInvalid
	}
	verifier, err := v.ready(r.Context())
	if err != nil {
		return nil, err
	}
	var down keysDown
	idToken, err := verifier.Verify(context.WithValue(r.Context(), keysDownKey{}, &down), token)
	if err != nil {
		if down.set {
			return nil, errIssuerUnavailable
		}
		return nil, refusedError{}
	}
	id, err := v.identityOf(idToken)
	if err != nil {
		return nil, refusedError{}
	}
	return id, nil
}

// refusedError is ErrInvalid that ends the chain: the token names this issuer and failed its
// checks, so no other verifier sees it. Without that, a person's ID token would go on to the
// Kubernetes TokenReview and to any service token verifier.
type refusedError struct{}

func (refusedError) Error() string { return ErrInvalid.Error() }

func (refusedError) Is(target error) bool { return target == ErrInvalid || target == errRefused }

// errRefused is what Authenticate looks for to stop at a refusal.
var errRefused = errors.New("refused by the verifier that recognises the token")

// identityOf checks what the library leaves to the door (the not-before time, the claims) and
// names the person.
func (v *OIDCVerifier) identityOf(t *oidc.IDToken) (*Identity, error) {
	var payload map[string]any
	if err := t.Claims(&payload); err != nil {
		return nil, ErrInvalid
	}
	if nbf, ok := payload["nbf"].(float64); ok && v.now().Add(oidcNotBeforeLag).Before(time.Unix(int64(nbf), 0)) {
		return nil, ErrInvalid
	}
	subject, ok := claimString(payload, v.cfg.UsernameClaim)
	if !ok || strings.HasPrefix(subject, systemPrefix) || hasControl(subject) {
		return nil, ErrInvalid
	}
	// UID holds the issuer's URL, which names the person's id with the claim: another issuer's
	// matching claim is another person.
	groups := claimGroups(payload, v.cfg.GroupsClaim)
	return &Identity{Issuer: IssuerOIDC, Subject: subject, UID: v.cfg.IssuerURL, Groups: groups}, nil
}

// ready is the library's verifier, built from the issuer's metadata the first time it can be.
func (v *OIDCVerifier) ready(ctx context.Context) (*oidc.IDTokenVerifier, error) {
	v.mu.Lock()
	if v.verifier != nil {
		defer v.mu.Unlock()
		return v.verifier, nil
	}
	// Discovery is tried at most once in oidcMinRefetch, so a caller who knows the issuer's name
	// cannot make the door call the issuer in a loop, and the call is made outside the lock.
	now := v.now()
	if !v.tried.IsZero() && now.Sub(v.tried) < oidcMinRefetch {
		v.mu.Unlock()
		return nil, errIssuerUnavailable
	}
	v.tried = now
	v.mu.Unlock()

	verifier, err := v.discover(ctx)
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	v.verifier = verifier
	v.mu.Unlock()
	return verifier, nil
}

// discover reads the issuer's metadata and builds the library's verifier over the issuer's keys.
func (v *OIDCVerifier) discover(ctx context.Context) (*oidc.IDTokenVerifier, error) {
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, v.client), v.cfg.IssuerURL)
	if err != nil {
		return nil, errIssuerUnavailable
	}
	var meta struct {
		JWKSURI string `json:"jwks_uri"`
	}
	// The key set is read over https only, whatever the metadata says.
	if err := provider.Claims(&meta); err != nil || !strings.HasPrefix(meta.JWKSURI, "https://") {
		return nil, errIssuerUnavailable
	}
	keys := &oidcKeys{url: meta.JWKSURI, client: v.client, now: v.now}
	return oidc.NewVerifier(v.cfg.IssuerURL, keys, &oidc.Config{
		ClientID: v.cfg.Audience, SupportedSigningAlgs: idTokenAlgs, Now: v.now,
	}), nil
}

// hasControl reports whether s holds a control character, which never belongs in a name that
// reaches an audit or log line.
func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// claimString is the non-empty string at a claim, read as the whole name first (a name such as
// a URL holds dots) and then as a dotted path.
func claimString(payload map[string]any, name string) (string, bool) {
	if s, ok := payload[name].(string); ok {
		return s, s != "" && len(s) <= maxSubjectLength
	}
	return tokenClaims{payload: payload}.String(name)
}

// claimGroups reads a claim that is one string or a list of strings, dropping blanks, values
// over the length bound and values beyond maxGroups.
func claimGroups(payload map[string]any, name string) []string {
	if name == "" {
		return nil
	}
	var raw []any
	switch c := payload[name].(type) {
	case string:
		raw = []any{c}
	case []any:
		raw = c
	}
	var out []string
	for _, item := range raw {
		if s, ok := item.(string); ok && s != "" && len(s) <= maxSubjectLength && len(out) < maxGroups {
			out = append(out, s)
		}
	}
	return out
}

// keysDownKey carries a flag from a verification to its key set, so a failure to read the keys
// (the issuer is down) is told apart from a token that does not verify. The library flattens
// the key set's error into text.
type keysDownKey struct{}

type keysDown struct{ set bool }

// oidcKeys is the issuer's JSON Web Key Set. It reads the keys on first use, and again when a
// token names a key id it does not hold (the issuer rotated) at most once in oidcMinRefetch, and
// when the last read is older than oidcKeyMaxAge.
type oidcKeys struct {
	url    string
	client *http.Client
	now    func() time.Time

	mu      sync.Mutex
	keys    []jose.JSONWebKey
	fetched time.Time
	tried   time.Time
}

// VerifySignature implements oidc.KeySet.
func (k *oidcKeys) VerifySignature(ctx context.Context, raw string) ([]byte, error) {
	jws, err := jose.ParseSigned(raw, toJose(idTokenAlgs))
	if err != nil || len(jws.Signatures) != 1 {
		return nil, errors.New("malformed token")
	}
	sig := jws.Signatures[0]
	if sig.Header.KeyID == "" {
		return nil, errors.New("the token names no key")
	}
	key, err := k.find(ctx, sig.Header.KeyID, jose.SignatureAlgorithm(sig.Header.Algorithm))
	if err != nil {
		return nil, err
	}
	return jws.Verify(key)
}

// find returns the key with the id that may sign with alg.
func (k *oidcKeys) find(ctx context.Context, kid string, alg jose.SignatureAlgorithm) (*jose.JSONWebKey, error) {
	k.mu.Lock()
	now := k.now()
	stale := !k.fetched.IsZero() && now.Sub(k.fetched) >= oidcKeyMaxAge
	if key := k.lookup(kid, alg); key != nil && !stale {
		k.mu.Unlock()
		return key, nil
	}
	if !k.tried.IsZero() && now.Sub(k.tried) < oidcMinRefetch {
		err := k.refused(ctx)
		k.mu.Unlock()
		return nil, err
	}
	k.tried = now
	k.mu.Unlock()

	// The read is made outside the lock, so verifications of known keys do not wait for it.
	keys, err := k.fetch(ctx)

	k.mu.Lock()
	defer k.mu.Unlock()
	if err != nil {
		k.keys, k.fetched = nil, time.Time{}
		markDown(ctx)
		return nil, err
	}
	k.keys, k.fetched = keys, now
	if key := k.lookup(kid, alg); key != nil {
		return key, nil
	}
	return nil, errors.New("unknown key")
}

// refused is the answer when a read of the keys is not allowed yet: the issuer being down if the
// last read failed, an unknown key otherwise.
func (k *oidcKeys) refused(ctx context.Context) error {
	if k.fetched.IsZero() {
		markDown(ctx)
		return errIssuerUnavailable
	}
	return errors.New("unknown key")
}

// lookup is the held key with the id whose declared use and algorithm allow signing with alg.
func (k *oidcKeys) lookup(kid string, alg jose.SignatureAlgorithm) *jose.JSONWebKey {
	for i := range k.keys {
		key := &k.keys[i]
		if key.KeyID == kid && key.Valid() && (key.Use == "" || key.Use == "sig") &&
			(key.Algorithm == "" || key.Algorithm == string(alg)) {
			held := *key
			return &held
		}
	}
	return nil
}

func (k *oidcKeys) fetch(ctx context.Context) ([]jose.JSONWebKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.url, nil)
	if err != nil {
		return nil, errIssuerUnavailable
	}
	req.Header.Set("Accept", "application/json")
	resp, err := k.client.Do(req)
	if err != nil {
		return nil, errIssuerUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, errIssuerUnavailable
	}
	var set jose.JSONWebKeySet
	if err := json.NewDecoder(io.LimitReader(resp.Body, oidcMaxBody)).Decode(&set); err != nil {
		return nil, errIssuerUnavailable
	}
	return set.Keys, nil
}

func markDown(ctx context.Context) {
	if d, ok := ctx.Value(keysDownKey{}).(*keysDown); ok {
		d.set = true
	}
}

func toJose(algs []string) []jose.SignatureAlgorithm {
	out := make([]jose.SignatureAlgorithm, len(algs))
	for i, a := range algs {
		out[i] = jose.SignatureAlgorithm(a)
	}
	return out
}

// OIDCAuthorizer decides what a person the OIDC verifier named may do: use the crew the door
// guards (every crew of the namespace for a Moot's door), and nothing else. Reading or
// controlling other people's conversations stays a
// Kubernetes right, as it does for every person who has no Kubernetes identity. Any person the
// issuer vouched for, with a token for the configured audience, may use the crew.
type OIDCAuthorizer struct{ Crew CrewRef }

// Allowed implements Authorizer.
func (a OIDCAuthorizer) Allowed(
	_ context.Context, id *Identity, attrs authorizationv1.ResourceAttributes,
) (bool, error) {
	return id.Issuer == IssuerOIDC && isUseAccess(attrs) && a.Crew.Covers(attrs.Namespace, attrs.Name), nil
}
