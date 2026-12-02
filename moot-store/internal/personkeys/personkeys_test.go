package personkeys

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const (
	ns         = "team-a"
	testPerson = "p1"
)

func keyPair(t *testing.T) (*identity.PersonSigner, string) {
	t.Helper()
	priv, pub, err := identity.PersonKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	s, err := identity.NewPersonSigner(priv, ns, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s, pub
}

func write(t *testing.T, path, content string, at time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func accepts(t *testing.T, v *identity.PersonVerifier, s *identity.PersonSigner) bool {
	t.Helper()
	tok, err := s.Assert(testPerson, "c1", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if v == nil {
		return false
	}
	_, err = v.Verify(tok)
	return err == nil
}

func TestTheVerifierFollowsTheKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "public.pem")
	src := New(path, ns, nil)
	first, firstPub := keyPair(t)
	if src.Current() != nil {
		t.Fatal("no file, no verifier: a runtime has no person scope")
	}
	base := time.Now()
	write(t, path, firstPub, base)
	if !accepts(t, src.Current(), first) {
		t.Fatal("a key that appears after the start is picked up")
	}
	second, secondPub := keyPair(t)
	write(t, path, secondPub, base.Add(time.Minute))
	v := src.Current()
	if !accepts(t, v, second) || accepts(t, v, first) {
		t.Fatal("a repaired key replaces the old one")
	}
	write(t, path, firstPub+secondPub, base.Add(2*time.Minute))
	v = src.Current()
	if !accepts(t, v, first) || !accepts(t, v, second) {
		t.Fatal("a rotation lists both keys")
	}
	write(t, path, "not a key", base.Add(3*time.Minute))
	if src.Current() != nil {
		t.Fatal("a file with no usable key keeps no stale key")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if src.Current() != nil {
		t.Fatal("a removed file keeps no stale key")
	}
}

func TestAnUnchangedFileIsNotReadAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "public.pem")
	_, pub := keyPair(t)
	at := time.Now()
	write(t, path, pub, at)
	src := New(path, ns, nil)
	first := src.Current()
	if first == nil || src.Current() != first {
		t.Fatal("the same file gives the same verifier")
	}
}
