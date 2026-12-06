/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package envtestauth

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func startedAuthn(t *testing.T) *authn {
	t.Helper()
	a := &authn{}
	if err := a.Start(); err == nil {
		t.Fatal("Start before Configure must fail")
	}
	args := envtest.EmptyArguments()
	if err := a.Configure(t.TempDir(), args); err != nil {
		t.Fatal(err)
	}
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	return a
}

func parse(t *testing.T, pemBytes []byte) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		t.Fatal("no PEM block")
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestClientCertIsValidWhileTheClockReadsEarlier(t *testing.T) {
	a := startedAuthn(t)
	cfg, err := a.AddUser(envtest.User{Name: "admin", Groups: []string{"system:masters"}}, &rest.Config{Host: "h"})
	if err != nil {
		t.Fatal(err)
	}
	ca, err := os.ReadFile(a.caPath)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parse(t, ca))
	client := parse(t, cfg.CertData)
	// the API server's clock reads a few seconds before the moment the certificate was made
	for _, skew := range []time.Duration{0, -2 * time.Second, -10 * time.Minute} {
		_, err := client.Verify(x509.VerifyOptions{Roots: pool, CurrentTime: time.Now().Add(skew), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
		if err != nil {
			t.Errorf("clock %v off: %v", skew, err)
		}
	}
	if client.Subject.CommonName != "admin" || len(client.Subject.Organization) != 1 || client.Subject.Organization[0] != "system:masters" {
		t.Errorf("subject %v does not carry the user and group", client.Subject)
	}
	if cfg.Host != "h" {
		t.Error("the base config was not kept")
	}
}

func TestCertBeyondTheBackdateIsStillRefused(t *testing.T) {
	a := startedAuthn(t)
	cfg, err := a.AddUser(envtest.User{Name: "u"}, &rest.Config{})
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := os.ReadFile(a.caPath)
	pool := x509.NewCertPool()
	pool.AddCert(parse(t, ca))
	_, err = parse(t, cfg.CertData).Verify(x509.VerifyOptions{Roots: pool, CurrentTime: time.Now().Add(-2 * Backdate), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	if err == nil {
		t.Error("a clock two hours early must still refuse the certificate")
	}
}

func TestAddUserBeforeStartFails(t *testing.T) {
	if _, err := (&authn{}).AddUser(envtest.User{Name: "u"}, &rest.Config{}); err == nil {
		t.Fatal("AddUser before Start must fail")
	}
}
