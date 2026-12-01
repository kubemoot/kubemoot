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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	authorizationv1 "k8s.io/api/authorization/v1"
)

const (
	oidcAud     = "kubemoot-door"
	oidcKid     = "key-1"
	falseText   = "false"
	oidcPerson  = "alice-subject"
	oidcHashKey = "install-key"
)

const otherClient = "another-client"

var oidcNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// fakeIssuer is an OIDC provider over TLS: discovery and a key set, with the keys the test sets.
type fakeIssuer struct {
	srv      *httptest.Server
	url      string
	signer   jose.Signer
	key      *rsa.PrivateKey
	kid      string
	jwksHits atomic.Int32
	jwks     atomic.Pointer[jose.JSONWebKeySet]
	down     atomic.Bool
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	f := &fakeIssuer{}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.down.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer": f.url, "jwks_uri": f.url + "/keys", "authorization_endpoint": f.url + "/auth",
				"token_endpoint": f.url + "/token", "id_token_signing_alg_values_supported": []string{"RS256"},
			})
		case "/keys":
			f.jwksHits.Add(1)
			_ = json.NewEncoder(w).Encode(f.jwks.Load())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	f.url = f.srv.URL
	f.rotate(t, oidcKid)
	return f
}

// rotate makes a new signing key with id kid and publishes it alone.
func (f *fakeIssuer) rotate(t *testing.T, kid string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f.key, f.kid = key, kid
	f.signer = signerOf(t, key, kid, jose.RS256)
	f.jwks.Store(&jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: kid, Algorithm: "RS256", Use: "sig"}}})
}

func signerOf(t *testing.T, key any, kid string, alg jose.SignatureAlgorithm) jose.Signer {
	t.Helper()
	s, err := jose.NewSigner(jose.SigningKey{Algorithm: alg, Key: key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", kid))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *fakeIssuer) caPEM() string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.srv.Certificate().Raw}))
}

func (f *fakeIssuer) claims(over map[string]any) map[string]any {
	c := map[string]any{
		"iss": f.url, audClaim: oidcAud, subClaim: oidcPerson, expClaim: oidcNow.Add(time.Hour).Unix(),
		"iat": oidcNow.Unix(), "groups": []string{"ops", "dev"},
	}
	for k, v := range over {
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
	}
	return c
}

func sign(t *testing.T, s jose.Signer, claims map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	jws, err := s.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := jws.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (f *fakeIssuer) token(t *testing.T, over map[string]any) string {
	return sign(t, f.signer, f.claims(over))
}

func (f *fakeIssuer) verifier(t *testing.T, mod func(*OIDCConfig)) (*OIDCVerifier, *time.Time) {
	t.Helper()
	cfg := OIDCConfig{IssuerURL: f.url, Audience: oidcAud, GroupsClaim: "groups", CABundle: f.caPEM()}
	if mod != nil {
		mod(&cfg)
	}
	clock := oidcNow
	v, err := NewOIDCVerifier(cfg, nil, func() time.Time { return clock })
	if err != nil {
		t.Fatal(err)
	}
	return v, &clock
}

func oidcRequest(token string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

func TestOIDCVerifierAcceptsAGoodToken(t *testing.T) {
	f := newFakeIssuer(t)
	v, _ := f.verifier(t, nil)
	id, err := v.Verify(oidcRequest(f.token(t, nil)))
	if err != nil {
		t.Fatalf("a token the issuer signed for this door must verify: %v", err)
	}
	if id.Issuer != IssuerOIDC || id.Subject != oidcPerson || strings.Join(id.Groups, ",") != "ops,dev" {
		t.Fatalf("identity = %+v, want issuer oidc, subject %s and groups ops,dev", id, oidcPerson)
	}
}

func TestOIDCVerifierReadsTheConfiguredUsernameClaim(t *testing.T) {
	f := newFakeIssuer(t)
	v, _ := f.verifier(t, func(c *OIDCConfig) { c.UsernameClaim = "email" })
	id, err := v.Verify(oidcRequest(f.token(t, map[string]any{"email": "alice@example.org"})))
	if err != nil || id.Subject != "alice@example.org" {
		t.Fatalf("subject = %v, err = %v; want the email claim", id, err)
	}
	if _, err = v.Verify(oidcRequest(f.token(t, nil))); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a token without the username claim: err = %v, want ErrInvalid", err)
	}
}

func TestOIDCVerifierReadsAClaimNamedByAURL(t *testing.T) {
	f := newFakeIssuer(t)
	v, _ := f.verifier(t, func(c *OIDCConfig) { c.UsernameClaim = "https://example.org/user" })
	id, err := v.Verify(oidcRequest(f.token(t, map[string]any{"https://example.org/user": "carol"})))
	if err != nil || id.Subject != "carol" {
		t.Fatalf("subject = %v, err = %v; want carol", id, err)
	}
}

func TestOIDCVerifierRefusesWhatIsNotValid(t *testing.T) {
	f := newFakeIssuer(t)
	v, _ := f.verifier(t, nil)
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	es, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	cases := map[string]string{
		"bad signature (another key, the same key id)": sign(t, signerOf(t, other, oidcKid, jose.RS256), f.claims(nil)),
		"unknown key id":                      sign(t, signerOf(t, other, "nope", jose.RS256), f.claims(nil)),
		"no key id":                           sign(t, signerOf(t, f.key, "", jose.RS256), f.claims(nil)),
		"another issuer in the claim":         f.token(t, map[string]any{"iss": "https://other.example"}),
		"wrong audience":                      f.token(t, map[string]any{audClaim: otherClient}),
		"is expired":                          f.token(t, map[string]any{expClaim: oidcNow.Add(-time.Second).Unix()}),
		"not yet valid":                       f.token(t, map[string]any{"nbf": oidcNow.Add(2 * time.Minute).Unix()}),
		"no subject":                          f.token(t, map[string]any{"sub": nil}),
		"a Kubernetes subject":                f.token(t, map[string]any{"sub": "system:admin"}),
		"an algorithm the key does not allow": sign(t, signerOf(t, es, oidcKid, jose.ES256), f.claims(nil)),
		"not a token":                         garbageText,
		"alg none":                            unsigned(t, f.claims(nil)),
		"a shared secret signed with the public key": hmacSigned(t, f),
	}
	for name, token := range cases {
		_, err := v.Verify(oidcRequest(token))
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

// unsigned is a token with alg none, which no door accepts.
func unsigned(t *testing.T, claims map[string]any) string {
	t.Helper()
	payload, _ := json.Marshal(claims)
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none","kid":"`+oidcKid+`","typ":"JWT"}`)) + "." + enc(payload) + "."
}

// hmacSigned is the key confusion attack: HS256 with the issuer's public key as the secret.
func hmacSigned(t *testing.T, f *fakeIssuer) string {
	t.Helper()
	secret, _ := json.Marshal(f.jwks.Load().Keys[0].Key)
	return sign(t, signerOf(t, secret, oidcKid, jose.HS256), f.claims(nil))
}

func TestOIDCVerifierWithoutATokenHasNoCredential(t *testing.T) {
	f := newFakeIssuer(t)
	v, _ := f.verifier(t, nil)
	if _, err := v.Verify(oidcRequest("")); !errors.Is(err, ErrNoCredential) {
		t.Fatalf("err = %v, want ErrNoCredential", err)
	}
}

func TestOIDCVerifierAllowsASmallClockSkewOnNotBefore(t *testing.T) {
	f := newFakeIssuer(t)
	v, _ := f.verifier(t, nil)
	if _, err := v.Verify(oidcRequest(f.token(t, map[string]any{"nbf": oidcNow.Add(10 * time.Second).Unix()}))); err != nil {
		t.Fatalf("a token valid in 10 seconds is within the skew: %v", err)
	}
}

func TestOIDCVerifierRefetchesOnceForAnUnknownKeyID(t *testing.T) {
	f := newFakeIssuer(t)
	v, clock := f.verifier(t, nil)
	if _, err := v.Verify(oidcRequest(f.token(t, nil))); err != nil {
		t.Fatal(err)
	}
	if got := f.jwksHits.Load(); got != 1 {
		t.Fatalf("key set reads = %d, want 1", got)
	}
	f.rotate(t, "key-2")
	*clock = clock.Add(oidcMinRefetch + time.Second)
	if _, err := v.Verify(oidcRequest(f.token(t, nil))); err != nil {
		t.Fatalf("a token from a rotated key must verify after one refetch: %v", err)
	}
	if got := f.jwksHits.Load(); got != 2 {
		t.Fatalf("key set reads = %d, want 2 (one refetch)", got)
	}
}

func TestOIDCVerifierDoesNotCallTheIssuerForEveryMadeUpKeyID(t *testing.T) {
	f := newFakeIssuer(t)
	v, clock := f.verifier(t, nil)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	if _, err := v.Verify(oidcRequest(f.token(t, nil))); err != nil {
		t.Fatal(err)
	}
	*clock = clock.Add(oidcMinRefetch + time.Second)
	for i := range 20 {
		forged := sign(t, signerOf(t, other, "made-up-"+string(rune('a'+i)), jose.RS256), f.claims(nil))
		if _, err := v.Verify(oidcRequest(forged)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("a forged token: err = %v, want ErrInvalid", err)
		}
	}
	if got := f.jwksHits.Load(); got != 2 {
		t.Fatalf("key set reads = %d, want 2: the first and one refetch for twenty forged key ids", got)
	}
}

func TestOIDCVerifierDropsAWithdrawnKeyAfterTheKeysAgeOut(t *testing.T) {
	f := newFakeIssuer(t)
	v, clock := f.verifier(t, nil)
	old := f.token(t, nil)
	if _, err := v.Verify(oidcRequest(old)); err != nil {
		t.Fatal(err)
	}
	f.rotate(t, "key-2")
	*clock = clock.Add(oidcKeyMaxAge + time.Second)
	fresh := f.token(t, map[string]any{expClaim: clock.Add(time.Hour).Unix()})
	staleOld := sign(t, signerOf(t, f.key, oidcKid, jose.RS256), f.claims(map[string]any{expClaim: clock.Add(time.Hour).Unix()}))
	if _, err := v.Verify(oidcRequest(fresh)); err != nil {
		t.Fatalf("a token of the current key: %v", err)
	}
	if _, err := v.Verify(oidcRequest(staleOld)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a token of the withdrawn key id after the keys aged out: err = %v, want ErrInvalid", err)
	}
}

func TestOIDCVerifierSaysUnavailableNotInvalidWhenTheIssuerIsDown(t *testing.T) {
	f := newFakeIssuer(t)
	v, clock := f.verifier(t, nil)
	f.down.Store(true)
	_, err := v.Verify(oidcRequest(f.token(t, nil)))
	if err == nil || errors.Is(err, ErrInvalid) || errors.Is(err, ErrNoCredential) {
		t.Fatalf("err = %v, want an error that is neither invalid nor no credential (the door answers 503)", err)
	}
	if code, _ := Status(err); code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", code)
	}
	f.down.Store(false)
	*clock = clock.Add(oidcMinRefetch + time.Second)
	if _, err := v.Verify(oidcRequest(f.token(t, nil))); err != nil {
		t.Fatalf("the verifier must recover when the issuer comes back: %v", err)
	}
}

func TestOIDCVerifierDoesNotAskTheDownIssuerForEveryRequest(t *testing.T) {
	f := newFakeIssuer(t)
	v, _ := f.verifier(t, nil)
	f.down.Store(true)
	var asked atomic.Int32
	v.client.Transport = countingTransport{inner: v.client.Transport, n: &asked}
	for range 25 {
		if _, err := v.Verify(oidcRequest(f.token(t, nil))); err == nil || errors.Is(err, ErrInvalid) {
			t.Fatalf("err = %v, want unavailable", err)
		}
	}
	if got := asked.Load(); got != 1 {
		t.Fatalf("calls to the issuer = %d, want 1 for 25 requests inside the minimum interval", got)
	}
}

type countingTransport struct {
	inner http.RoundTripper
	n     *atomic.Int32
}

func (c countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.n.Add(1)
	return c.inner.RoundTrip(r)
}

func TestOIDCRefusalEndsTheChainSoNoOtherVerifierSeesTheToken(t *testing.T) {
	f := newFakeIssuer(t)
	v, _ := f.verifier(t, nil)
	next := &recordingVerifier{}
	a := NewAuthenticator(Hasher{Key: []byte("k")}, true, v, next)
	if _, err := a.Authenticate(oidcRequest(f.token(t, map[string]any{audClaim: otherClient}))); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	if next.called {
		t.Fatal("a token of this issuer that failed its checks reached the next verifier")
	}
	if _, err := a.Authenticate(oidcRequest("not-ours")); !errors.Is(err, ErrInvalid) || !next.called {
		t.Fatalf("a token of no known issuer must still try the other verifiers: err = %v, called = %v", err, next.called)
	}
}

type recordingVerifier struct{ called bool }

func (r *recordingVerifier) Verify(*http.Request) (*Identity, error) {
	r.called = true
	return nil, ErrInvalid
}

func TestOIDCVerifierRefusesAControlCharacterInTheName(t *testing.T) {
	f := newFakeIssuer(t)
	v, _ := f.verifier(t, nil)
	if _, err := v.Verify(oidcRequest(f.token(t, map[string]any{subClaim: "a\nb"}))); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestOIDCPersonIDDependsOnTheIssuer(t *testing.T) {
	a := PrincipalOf(Hasher{Key: []byte("k")}, &Identity{Issuer: IssuerOIDC, Subject: "u1", UID: "https://one.example"})
	b := PrincipalOf(Hasher{Key: []byte("k")}, &Identity{Issuer: IssuerOIDC, Subject: "u1", UID: "https://two.example"})
	if a.ID == "" || a.ID == b.ID {
		t.Fatalf("ids %q and %q: the same claim at two issuers must be two people", a.ID, b.ID)
	}
}

func TestOIDCVerifierSaysUnavailableWhenKeysCannotBeRead(t *testing.T) {
	f := newFakeIssuer(t)
	v, clock := f.verifier(t, nil)
	if _, err := v.Verify(oidcRequest(f.token(t, nil))); err != nil {
		t.Fatal(err)
	}
	f.rotate(t, "key-2")
	f.down.Store(true)
	*clock = clock.Add(oidcMinRefetch + time.Second)
	_, err := v.Verify(oidcRequest(f.token(t, nil)))
	if err == nil || errors.Is(err, ErrInvalid) {
		t.Fatalf("a rotated key while the issuer is down: err = %v, want unavailable", err)
	}
	f.down.Store(false)
	*clock = clock.Add(oidcMinRefetch + time.Second)
	if _, err := v.Verify(oidcRequest(f.token(t, nil))); err != nil {
		t.Fatalf("the verifier must recover when the issuer comes back: %v", err)
	}
}

func TestOIDCVerifierTrustsThePrivateIssuerOnlyThroughTheCABundle(t *testing.T) {
	f := newFakeIssuer(t)
	v, _ := f.verifier(t, func(c *OIDCConfig) { c.CABundle = "" })
	_, err := v.Verify(oidcRequest(f.token(t, nil)))
	if err == nil || errors.Is(err, ErrInvalid) {
		t.Fatalf("an issuer whose certificate no trusted root signed: err = %v, want unavailable", err)
	}
	if _, err := NewOIDCVerifier(OIDCConfig{IssuerURL: f.url, Audience: oidcAud, CABundle: "not pem"}, nil, nil); !errors.Is(err, ErrOIDCConfig) {
		t.Fatalf("a bundle with no certificate: err = %v, want ErrOIDCConfig", err)
	}
}

func TestOIDCVerifierNeverPutsATokenInAnError(t *testing.T) {
	f := newFakeIssuer(t)
	v, _ := f.verifier(t, nil)
	token := f.token(t, map[string]any{audClaim: otherClient})
	_, err := v.Verify(oidcRequest(token))
	if err == nil || strings.Contains(err.Error(), token) || strings.Contains(err.Error(), strings.Split(token, ".")[1]) {
		t.Fatalf("err = %v, must be set and hold no part of the token", err)
	}
}

func TestParseOIDC(t *testing.T) {
	good := `{"issuerURL":"https://dex.example/dex","audience":"door"}`
	c, err := ParseOIDC(good)
	if err != nil || c.UsernameClaim != DefaultUsernameClaim {
		t.Fatalf("cfg = %+v, err = %v; want the default username claim", c, err)
	}
	if c, err := ParseOIDC(" "); c != nil || err != nil {
		t.Fatalf("blank = %v, %v; want no verifier", c, err)
	}
	bad := []string{
		`{"issuerURL":"http://dex.example","audience":"door"}`,
		`{"issuerURL":"https://u:p@dex.example","audience":"door"}`,
		`{"issuerURL":"https://dex.example?x=1","audience":"door"}`,
		`{"issuerURL":"https://dex.example"}`,
		`{"issuerURL":"https://dex.example","audience":"door","extra":1}`,
		`[]`,
	}
	for _, raw := range bad {
		if _, err := ParseOIDC(raw); !errors.Is(err, ErrOIDCConfig) {
			t.Errorf("%s: err = %v, want ErrOIDCConfig", raw, err)
		}
	}
}

func TestFromEnvWithOIDCNeedsTheHashKeyAndTheCrew(t *testing.T) {
	f := newFakeIssuer(t)
	cfg, _ := json.Marshal(OIDCConfig{IssuerURL: f.url, Audience: oidcAud, CABundle: f.caPEM()})
	env := map[string]string{EnvEnforce: EnvTrue, EnvOIDC: string(cfg)}
	get := func(k string) string { return env[k] }
	if _, err := FromEnv(get, nil); !errors.Is(err, ErrNoHashKey) {
		t.Fatalf("no hash key: err = %v, want ErrNoHashKey", err)
	}
	env[EnvHashKey] = oidcHashKey
	if _, err := FromEnv(get, nil); !errors.Is(err, ErrOIDCConfig) {
		t.Fatalf("no crew: err = %v, want ErrOIDCConfig", err)
	}
	env[EnvCrew] = "team/pilot"
	s, err := FromEnv(get, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Authenticator.Enforcing() {
		t.Fatal("a door with an OIDC verifier must enforce")
	}
}

func TestOIDCDoorNamesThePersonAndRefusesEveryoneElse(t *testing.T) {
	f := newFakeIssuer(t)
	cfg, _ := json.Marshal(OIDCConfig{IssuerURL: f.url, Audience: oidcAud, CABundle: f.caPEM()})
	env := map[string]string{
		EnvEnforce: EnvTrue, EnvOIDC: string(cfg), EnvHashKey: oidcHashKey, EnvCrew: "team/pilot", EnvAllowAnonymous: falseText,
	}
	s, err := FromEnv(func(k string) string { return env[k] }, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The issuer's clock is the real one here, so tokens carry real times.
	real := time.Now()
	token := sign(t, f.signer, f.claims(map[string]any{expClaim: real.Add(time.Hour).Unix(), "iat": real.Unix()}))
	caller, err := s.Authenticator.Authenticate(oidcRequest(token))
	if err != nil {
		t.Fatalf("a good token: %v", err)
	}
	want := Hasher{Key: []byte(oidcHashKey)}.ID(IssuerOIDC, f.url+"\x00"+oidcPerson)
	if caller.Principal.Kind != KindSubscriber || caller.Principal.Issuer != IssuerOIDC || caller.Principal.ID != want {
		t.Fatalf("principal = %+v, want a keyed oidc subscriber id", caller.Principal)
	}
	if _, err := s.Authenticator.Authenticate(oidcRequest("")); !errors.Is(err, ErrRequired) {
		t.Fatalf("no token: err = %v, want ErrRequired", err)
	}
	if _, err := s.Authenticator.Authenticate(oidcRequest(garbageText)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a bad token: err = %v, want ErrInvalid", err)
	}
	ok, _ := s.Authorizer.Allowed(context.Background(), caller.Identity, UseAccess("team", crewName))
	other, _ := s.Authorizer.Allowed(context.Background(), caller.Identity, UseAccess("team", "other"))
	if !ok || other {
		t.Fatalf("allowed for the crew = %v, for another crew = %v; want true, false", ok, other)
	}
}

func TestAnonymousAllowedStillRefusesABadOIDCToken(t *testing.T) {
	f := newFakeIssuer(t)
	v, _ := f.verifier(t, nil)
	a := NewAuthenticator(Hasher{Key: []byte("k")}, true, v)
	if _, err := a.Authenticate(oidcRequest(garbageText)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid: a bad credential is never anonymous", err)
	}
}

func TestOIDCAuthorizerAdmitsOnlyTheCrewAndOnlyUse(t *testing.T) {
	a := OIDCAuthorizer{Crew: CrewRef{Namespace: "team", Name: crewName}}
	id := &Identity{Issuer: IssuerOIDC, Subject: pdpSubject}
	cases := map[string]struct {
		id    *Identity
		attrs authorizationv1.ResourceAttributes
		want  bool
	}{
		"use the crew":       {id, UseAccess("team", crewName), true},
		"another crew":       {id, UseAccess("team", "other"), false},
		"another namespace":  {id, UseAccess("elsewhere", crewName), false},
		"read conversations": {id, authorizationv1.ResourceAttributes{Namespace: "team", Verb: "list", Group: "kubemoot.ai", Resource: resourceCrews, Subresource: "conversations", Name: crewName}, false},
		"another kind":       {&Identity{Issuer: testIssuer, Subject: pdpSubject}, UseAccess("team", crewName), false},
	}
	for name, c := range cases {
		got, err := a.Allowed(context.Background(), c.id, c.attrs)
		if err != nil || got != c.want {
			t.Errorf("%s: allowed = %v (%v), want %v", name, got, err, c.want)
		}
	}
	if got, _ := (OIDCAuthorizer{}).Allowed(context.Background(), id, UseAccess("", "")); got {
		t.Error("a door with no crew admits no one")
	}
}
