/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

const (
	testIssuer = "https://kubernetes.default.svc.cluster.local"
	testImage  = "registry.k8s.io/kubectl@sha256:0bb95b2a450875fc8ceaea2f9987a99fe27c228846e2e00b93b65ebb0d59034e"
)

func writeToken(t *testing.T, payload string) string {
	t.Helper()
	enc := base64.RawURLEncoding.EncodeToString
	path := filepath.Join(t.TempDir(), "token")
	body := enc([]byte(`{"alg":"RS256"}`)) + "." + enc([]byte(payload)) + ".sig"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestToolAuthzIsOffWithoutAnImage(t *testing.T) {
	got, err := newToolAuthz(toolAuthzFlags{issuer: testIssuer})
	if err != nil || got != nil {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestToolAuthzTakesAGivenIssuer(t *testing.T) {
	got, err := newToolAuthz(toolAuthzFlags{jwksProxyImage: testImage, issuer: testIssuer})
	if err != nil || !got.Enabled() || got.Issuer != testIssuer {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestToolAuthzReadsTheIssuerFromTheOperatorsToken(t *testing.T) {
	path := writeToken(t, `{"iss":"`+testIssuer+`"}`)
	got, err := newToolAuthz(toolAuthzFlags{jwksProxyImage: testImage, tokenFile: path})
	if err != nil || got.Issuer != testIssuer {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestToolAuthzDoesNotStartWithoutAnIssuer(t *testing.T) {
	for name, f := range map[string]toolAuthzFlags{
		"no file":   {jwksProxyImage: testImage, tokenFile: filepath.Join(t.TempDir(), "none")},
		"no issuer": {jwksProxyImage: testImage, tokenFile: writeToken(t, `{"sub":"x"}`)},
	} {
		if got, err := newToolAuthz(f); err == nil || got != nil {
			t.Errorf("%s: started with %+v", name, got)
		}
	}
}
