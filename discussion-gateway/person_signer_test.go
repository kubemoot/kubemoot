package main

import (
	"errors"
	"os"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

const keyPath = "/key"

func TestThePersonSignerIsBuiltOnlyWhenTheOperatorMountsAKey(t *testing.T) {
	priv, _, err := identity.PersonKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	read := func(p string) ([]byte, error) {
		if p == keyPath {
			return []byte(priv), nil
		}
		return nil, os.ErrNotExist
	}
	if s, err := personSigner(env(nil), read, "ns"); s != nil || err != nil {
		t.Fatalf("no file named is no signer: %v %v", s, err)
	}
	if s, err := personSigner(env(map[string]string{identity.EnvPersonKeyFile: keyPath}), read, "ns"); s == nil || err != nil {
		t.Fatalf("a key file is a signer: %v %v", s, err)
	}
	if _, err := personSigner(env(map[string]string{identity.EnvPersonKeyFile: "/gone"}), read, "ns"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing file stops the door: %v", err)
	}
	if _, err := personSigner(env(map[string]string{identity.EnvPersonKeyFile: keyPath}), func(string) ([]byte, error) {
		return []byte("junk"), nil
	}, "ns"); err == nil {
		t.Fatal("a key that is not one stops the door")
	}
}
