/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package natsaccounts

import (
	"errors"
	"fmt"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nkeys"
)

// SystemAccountName is the name of the server's system account. It administers the server
// (accounts, limits, monitoring) and holds no data.
const SystemAccountName = "SYS"

// Trust is the private half of the install's trust: the seeds of the operator key and of the
// system account. Whoever holds it can sign every account of the install.
type Trust struct {
	OperatorSeed      []byte
	SystemAccountSeed []byte
}

// NewTrust generates a new operator key and system account key.
func NewTrust() (Trust, error) {
	op, err := nkeys.CreateOperator()
	if err != nil {
		return Trust{}, err
	}
	sys, err := nkeys.CreateAccount()
	if err != nil {
		return Trust{}, err
	}
	var t Trust
	if t.OperatorSeed, err = op.Seed(); err != nil {
		return Trust{}, err
	}
	if t.SystemAccountSeed, err = sys.Seed(); err != nil {
		return Trust{}, err
	}
	return t, nil
}

// Authority holds the operator key that signs accounts. It lives in the Kubemoot operator and
// nowhere else; the server trusts only its public half.
type Authority struct {
	operatorKP  nkeys.KeyPair
	operatorJWT string
	system      *Account
}

// Bundle is the public half of the trust. It is what the NATS server is configured with.
type Bundle struct {
	// OperatorJWT is the operator certificate the server trusts.
	OperatorJWT string
	// SystemAccountID is the public key of the system account.
	SystemAccountID string
	// SystemAccountJWT is the system account's certificate, preloaded into the resolver so the
	// server can start before the operator has pushed anything.
	SystemAccountJWT string
}

// NewAuthority loads the trust.
func NewAuthority(t Trust) (*Authority, error) {
	if len(t.OperatorSeed) == 0 || len(t.SystemAccountSeed) == 0 {
		return nil, errors.New("the trust holds no operator seed or no system account seed")
	}
	okp, err := nkeys.FromSeed(t.OperatorSeed)
	if err != nil {
		return nil, fmt.Errorf("operator seed: %w", err)
	}
	a := &Authority{operatorKP: okp}
	if a.system, err = a.account(t.SystemAccountSeed, AccountSpec{Name: SystemAccountName}); err != nil {
		return nil, err
	}
	opub, err := okp.PublicKey()
	if err != nil {
		return nil, err
	}
	oc := jwt.NewOperatorClaims(opub)
	oc.Name = "kubemoot"
	oc.SystemAccount = a.system.Public
	if a.operatorJWT, err = oc.Encode(okp); err != nil {
		return nil, err
	}
	return a, nil
}

// Bundle is the public half of the trust.
func (a *Authority) Bundle() Bundle {
	return Bundle{OperatorJWT: a.operatorJWT, SystemAccountID: a.system.Public, SystemAccountJWT: a.system.JWT}
}

// System is the system account. Only the operator holds its key.
func (a *Authority) System() *Account { return a.system }

// OperatorJWT is the operator certificate the server trusts.
func (a *Authority) OperatorJWT() string { return a.operatorJWT }

// Config is the nats-server configuration fragment that puts the server in operator mode with
// the full resolver: it trusts the operator, names the system account, preloads that account, and
// keeps every account certificate in dir so a restart needs nothing from Kubemoot. allow_delete
// lets the operator drop an account whose namespace is gone. max_control_line is raised because a
// component's user certificate travels in the CONNECT line, and a profile that names a crew's
// assets one by one is longer than the default 4KB.
func (b Bundle) Config(dir string) string {
	return fmt.Sprintf(`max_control_line: 64KB
operator: %s
system_account: %s
resolver: {
  type: full
  dir: %q
  allow_delete: true
  interval: "2m"
  limit: 0
}
resolver_preload: {
  %s: %s
}
`, b.OperatorJWT, b.SystemAccountID, dir, b.SystemAccountID, b.SystemAccountJWT)
}

// ChartValues is the part of the NATS Helm chart's values that puts the server in operator mode with
// the full resolver, as YAML. Everything in it is public: the operator certificate, the system
// account's id and certificate. A GitOps install commits it; the seeds go in a Secret.
func (b Bundle) ChartValues() string {
	return fmt.Sprintf(`config:
  resolver:
    enabled: true
    merge:
      type: full
      allow_delete: true
      interval: 2m
  merge:
    max_control_line: 65536
    operator: %q
    system_account: %q
    resolver_preload:
      %s: %q
`, b.OperatorJWT, b.SystemAccountID, b.SystemAccountID, b.SystemAccountJWT)
}
