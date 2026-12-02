/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package identity

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"time"

	"github.com/go-jose/go-jose/v4"
	josejwt "github.com/go-jose/go-jose/v4/jwt"
)

// A person assertion is the Moot's door vouching, to the Moot's store, for the person a turn is
// for. The agent's runtime only forwards it: a runtime that is compromised can replay an
// assertion it was handed, for the person and the conversation it names until the turn's deadline, but it
// cannot name another person or conversation, because only the door holds the signing key. The
// store accepts person memory from a runtime only with a valid one.
//
// The door signs {principal id, conversation id, namespace, expiry} with ES256 and a
// per-Moot key the operator generates (PersonKeyPair) and publishes: the private half to the door,
// the public half to the store. The expiry is the turn's own deadline, because a turn may run for
// many minutes and its runtime writes person memory throughout; the assertion stays bound to one
// person and one conversation, and no assertion may outlive PersonAssertionMaxLifetime.
const (
	// PersonAssertionType is the `typ` header of a person assertion, so it is never read as a hop
	// assertion or a bearer token.
	PersonAssertionType = "kubemoot-person+jwt"
	// PersonAssertionMaxLifetime is the longest a person assertion may live, from issue to expiry:
	// the ceiling of a turn (the discussion gateway's grant ceiling is the same value, and a test
	// there keeps them equal). The signer sets the expiry to the turn's deadline within it, and the
	// verifier refuses anything longer.
	PersonAssertionMaxLifetime = 30 * time.Minute
	// PersonAssertionAudience is the audience of every person assertion: the Moot's store.
	PersonAssertionAudience = "kubemoot-moot-store"
	// PersonAssertionHeader is the HTTP header a runtime forwards the assertion in.
	PersonAssertionHeader = "X-Kubemoot-Person-Assertion"

	// EnvPersonKeyFile names, in the door's environment, the file holding the Moot's private key.
	EnvPersonKeyFile = "PERSON_ASSERTION_KEY_FILE"

	maxPersonKeys = 4
	personSkew    = 5 * time.Second
)

// ErrPersonAssertion is returned for an assertion that is missing, malformed, expired, signed by
// another key or made for another Moot. The reason never says which.
var ErrPersonAssertion = errors.New("the person assertion is not valid")

// PersonClaims is what a valid assertion says.
type PersonClaims struct {
	// Principal is the person's pseudonymous id, as the door gave it to the turn.
	Principal string
	// ConversationID is the conversation the turn belongs to.
	ConversationID string
	// Namespace is the Moot's namespace.
	Namespace string
}

type personClaims struct {
	josejwt.Claims
	ConversationID string `json:"cid"`
	Namespace      string `json:"ns"`
}

// PersonKeyPair generates a Moot's person assertion key: the private half as PKCS8 PEM for the
// door and the public half as PKIX PEM for the store.
func PersonKeyPair() (privatePEM, publicPEM string, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	priv, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", err
	}
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: priv})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub})), nil
}

// PublicKeyOf returns the PKIX PEM of the public half of a PersonKeyPair private key, so the
// operator can repair a published key from the private one it holds.
func PublicKeyOf(privatePEM string) (string, error) {
	key, err := parsePersonPrivateKey(privatePEM)
	if err != nil {
		return "", err
	}
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub})), nil
}

func parsePersonPrivateKey(privatePEM string) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(privatePEM))
	if block == nil {
		return nil, errors.New("not PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := k.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("not an ECDSA P-256 private key")
	}
	return key, nil
}

// PersonSigner signs person assertions for one Moot. It lives in the Moot's door.
type PersonSigner struct {
	signer    jose.Signer
	namespace string
	now       func() time.Time
}

// NewPersonSigner builds the signer of the Moot in namespace from its private key (PKCS8 PEM);
// now is the clock, nil for the system's.
func NewPersonSigner(privatePEM, namespace string, now func() time.Time) (*PersonSigner, error) {
	key, err := parsePersonPrivateKey(privatePEM)
	if err != nil {
		return nil, fmt.Errorf("person assertion key: %w", err)
	}
	if namespace == "" {
		return nil, errors.New("a person assertion is made for a namespace")
	}
	kid, err := KeyThumbprint(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	opts := (&jose.SignerOptions{}).WithType(PersonAssertionType).WithHeader(jose.HeaderKey("kid"), kid)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key}, opts)
	if err != nil {
		return nil, err
	}
	if now == nil {
		now = time.Now
	}
	return &PersonSigner{signer: signer, namespace: namespace, now: now}, nil
}

// Assert signs the assertion that principal is the person the turn of conversationID is for. It has
// a fresh random id and ends at expires, the turn's deadline, which must be in the future and is
// capped at PersonAssertionMaxLifetime from now.
func (s *PersonSigner) Assert(principal, conversationID string, expires time.Time) (string, error) {
	if principal == "" || conversationID == "" {
		return "", errors.New("a person assertion names a person and a conversation")
	}
	if !expires.After(s.now()) {
		return "", errors.New("a person assertion must end in the future")
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return "", err
	}
	now := s.now()
	if latest := now.Add(PersonAssertionMaxLifetime); expires.After(latest) {
		expires = latest
	}
	return josejwt.Signed(s.signer).Claims(personClaims{
		Claims: josejwt.Claims{
			Issuer: "kubemoot-door/" + s.namespace, Subject: principal, ID: hex.EncodeToString(id),
			Audience: josejwt.Audience{PersonAssertionAudience},
			IssuedAt: josejwt.NewNumericDate(now), Expiry: josejwt.NewNumericDate(expires),
		},
		ConversationID: conversationID, Namespace: s.namespace,
	}).Serialize()
}

// PersonVerifier verifies the assertions of one Moot. It lives in the Moot's store.
type PersonVerifier struct {
	namespace string
	keys      map[string]*ecdsa.PublicKey
	now       func() time.Time
}

// NewPersonVerifier builds the verifier of the Moot in namespace from its public keys (PKIX PEM,
// one to four, so a key can rotate); now is the clock, nil for the system's.
func NewPersonVerifier(publicPEMs []string, namespace string, now func() time.Time) (*PersonVerifier, error) {
	if namespace == "" || len(publicPEMs) == 0 || len(publicPEMs) > maxPersonKeys {
		return nil, fmt.Errorf("a person verifier needs a namespace and one to %d public keys", maxPersonKeys)
	}
	if now == nil {
		now = time.Now
	}
	v := &PersonVerifier{namespace: namespace, keys: map[string]*ecdsa.PublicKey{}, now: now}
	for _, text := range publicPEMs {
		pub, err := ParseHopPublicKey(text)
		if err != nil {
			return nil, fmt.Errorf("person assertion key: %w", err)
		}
		kid, err := KeyThumbprint(pub)
		if err != nil {
			return nil, err
		}
		v.keys[kid] = pub
	}
	return v, nil
}

// SplitPEMs splits a file of PEM blocks into one string per block; text that is not PEM is dropped.
func SplitPEMs(data string) []string {
	var out []string
	rest := []byte(data)
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			return out
		}
		out = append(out, string(pem.EncodeToMemory(b)))
	}
}

// Verify checks the assertion's signature, type, audience, namespace, time and lifetime, and returns
// what it says. Anything else is ErrPersonAssertion.
func (v *PersonVerifier) Verify(token string) (PersonClaims, error) {
	parsed, err := josejwt.ParseSigned(token, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil || len(parsed.Headers) != 1 || parsed.Headers[0].ExtraHeaders[jose.HeaderType] != PersonAssertionType {
		return PersonClaims{}, ErrPersonAssertion
	}
	key, ok := v.keys[parsed.Headers[0].KeyID]
	if !ok {
		return PersonClaims{}, ErrPersonAssertion
	}
	var c personClaims
	if err := parsed.Claims(key, &c); err != nil {
		return PersonClaims{}, ErrPersonAssertion
	}
	now := v.now()
	err = c.ValidateWithLeeway(josejwt.Expected{AnyAudience: []string{PersonAssertionAudience}, Time: now}, personSkew)
	switch {
	case err != nil, c.IssuedAt == nil, c.Expiry == nil, c.ID == "", c.Subject == "", c.ConversationID == "":
		return PersonClaims{}, ErrPersonAssertion
	case c.Namespace != v.namespace, !now.Before(c.Expiry.Time()):
		return PersonClaims{}, ErrPersonAssertion
	case c.Expiry.Time().Sub(c.IssuedAt.Time()) > PersonAssertionMaxLifetime, c.IssuedAt.Time().After(now.Add(personSkew)):
		return PersonClaims{}, ErrPersonAssertion
	}
	return PersonClaims{Principal: c.Subject, ConversationID: c.ConversationID, Namespace: c.Namespace}, nil
}
