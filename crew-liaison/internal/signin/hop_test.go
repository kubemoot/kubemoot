package signin

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const hopKeysPath = "/hop/keys"

func hopKeyPEM(t *testing.T) (private string, key *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), key
}

func publicPEM(t *testing.T, key *ecdsa.PrivateKey) string {
	t.Helper()
	der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func verifierFor(t *testing.T, keys ...*ecdsa.PrivateKey) *identity.HopVerifier {
	t.Helper()
	pubs := make([]string, 0, len(keys))
	for _, k := range keys {
		pubs = append(pubs, publicPEM(t, k))
	}
	v, err := identity.NewHopVerifier([]identity.TrustedHopConfig{{Name: "liaison", Audience: "aud", PublicKeys: pubs}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestHopSignerFromEnvIsIndependentOfTheDoor(t *testing.T) {
	first, firstKey := hopKeyPEM(t)
	second, secondKey := hopKeyPEM(t)
	files := map[string]string{hopKeysPath: first + second}
	read := func(p string) ([]byte, error) {
		if v, ok := files[p]; ok {
			return []byte(v), nil
		}
		return nil, errors.New("missing")
	}
	signer, err := HopSignerFromEnv(func(k string) string {
		if k == EnvHopKeysFile {
			return hopKeysPath
		}
		return ""
	}, read)
	if err != nil || signer == nil {
		t.Fatalf("%v %v", signer, err)
	}
	token, err := signer.Assert("aud", "oreilly:u1", nil)
	if err != nil {
		t.Fatal(err)
	}
	check := func(v *identity.HopVerifier) error {
		req := httptest.NewRequest("POST", "/", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		_, err := v.Verify(req)
		return err
	}
	// The first key signs: a crew that lists only it accepts, one that lists only the second refuses.
	if err := check(verifierFor(t, firstKey)); err != nil {
		t.Errorf("first key refused: %v", err)
	}
	if err := check(verifierFor(t, firstKey, secondKey)); err != nil {
		t.Errorf("a rotation list refused: %v", err)
	}
	if err := check(verifierFor(t, secondKey)); err == nil {
		t.Error("the second key accepted an assertion the first key signed")
	}
}

func TestHopSignerFromEnvRefusals(t *testing.T) {
	none := func(string) string { return "" }
	if s, err := HopSignerFromEnv(none, nil); s != nil || err != nil {
		t.Errorf("no file named: %v %v", s, err)
	}
	named := func(string) string { return hopKeysPath }
	if _, err := HopSignerFromEnv(named, func(string) ([]byte, error) { return nil, errors.New("gone") }); err == nil ||
		!strings.Contains(err.Error(), EnvHopKeysFile) {
		t.Errorf("unreadable file: %v", err)
	}
	if _, err := HopSignerFromEnv(named, func(string) ([]byte, error) { return []byte("not a key"), nil }); err == nil {
		t.Error("a file with no key was accepted")
	}
}
