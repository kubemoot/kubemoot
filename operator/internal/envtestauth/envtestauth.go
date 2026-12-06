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

// Package envtestauth gives an envtest API server client certificates that are valid from an
// hour before they are made.
//
// envtest's own client certificates are valid from the instant they are made, so a request
// the API server receives while its clock reads even a second earlier fails with "Unauthorized"
// (x509: certificate has expired or is not yet valid). A wall clock that steps back, as a WSL2 or
// virtual machine clock does when it resyncs, makes that happen in the middle of a test run.
// Backdating the validity start removes the dependence on the clock agreeing to the second.
//
// This package exists twice: kubemoot operator/internal/envtestauth and kmctl internal/envtestauth.
// The two copies stay identical apart from the license header, so change both together.
package envtestauth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"

	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

const (
	// Backdate is how far before its creation a certificate is already valid.
	Backdate = time.Hour
	// lifetime is how long a certificate stays valid after its creation.
	lifetime = 24 * time.Hour
)

// Use makes env authenticate its clients with certificates from a backdated CA. Call it before env.Start.
func Use(env *envtest.Environment) {
	env.ControlPlane.GetAPIServer().Authn = &authn{}
}

// authn is an envtest.Authn: client-certificate authentication from a private CA.
type authn struct {
	caCert *x509.Certificate
	caKey  *ecdsa.PrivateKey
	caPath string
	serial int64
}

func (a *authn) Configure(workDir string, args *envtest.Arguments) error {
	a.caPath = filepath.Join(workDir, "client-cert-auth-ca.crt")
	args.Set("client-ca-file", a.caPath)
	return nil
}

func (a *authn) Start() error {
	if a.caPath == "" {
		return fmt.Errorf("start called before configure")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("generating the CA key: %w", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "envtest-environment", Organization: []string{"envtest"}},
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	validFromNow(template)
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return fmt.Errorf("creating the CA certificate: %w", err)
	}
	if a.caCert, err = x509.ParseCertificate(der); err != nil {
		return err
	}
	a.caKey = key
	a.serial = 1
	return os.WriteFile(a.caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o640)
}

func (a *authn) AddUser(user envtest.User, baseCfg *rest.Config) (*rest.Config, error) {
	if a.caCert == nil {
		return nil, fmt.Errorf("AddUser called before start")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generating the key for %s: %w", user.Name, err)
	}
	a.serial++
	template := &x509.Certificate{
		SerialNumber: big.NewInt(a.serial),
		Subject:      pkix.Name{CommonName: user.Name, Organization: user.Groups},
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	validFromNow(template)
	der, err := x509.CreateCertificate(rand.Reader, template, a.caCert, key.Public(), a.caKey)
	if err != nil {
		return nil, fmt.Errorf("creating the certificate for %s: %w", user.Name, err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	cfg := rest.CopyConfig(baseCfg)
	cfg.CertData = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	cfg.KeyData = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return cfg, nil
}

func (a *authn) Stop() error { return nil }

// validFromNow sets the validity window: an hour before now, for a day after it.
func validFromNow(c *x509.Certificate) {
	now := time.Now()
	c.NotBefore = now.Add(-Backdate).UTC()
	c.NotAfter = now.Add(lifetime).UTC()
}
