/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package natsaccounts is the SPIKE S1 code: it mints the operator, account and user JWTs of NATS
// decentralized authentication (operator mode) over NATS's own libraries (nats-io/jwt, nkeys),
// and maps a mesh.Identity to the user permissions of one component. Spike code, not for merge.
package natsaccounts

import (
	"fmt"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nkeys"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

// Authority holds the operator key that signs accounts. The operator key never leaves the
// Kubemoot operator; the server trusts only its public half.
type Authority struct {
	operatorKP  nkeys.KeyPair
	operatorJWT string
	System      *Account
}

// Account is one minted account: its key (which signs its users) and its JWT.
type Account struct {
	Name   string
	Public string
	JWT    string
	kp     nkeys.KeyPair
	claims *jwt.AccountClaims
}

// NewAuthority mints the operator and the system account.
func NewAuthority() (*Authority, error) {
	okp, err := nkeys.CreateOperator()
	if err != nil {
		return nil, err
	}
	opub, _ := okp.PublicKey()
	oc := jwt.NewOperatorClaims(opub)
	oc.Name = "kubemoot"
	a := &Authority{operatorKP: okp}
	sys, err := a.MintAccount("SYS", AccountOptions{})
	if err != nil {
		return nil, err
	}
	a.System = sys
	oc.SystemAccount = sys.Public
	if a.operatorJWT, err = oc.Encode(okp); err != nil {
		return nil, err
	}
	return a, nil
}

// OperatorJWT is the operator certificate the server trusts.
func (a *Authority) OperatorJWT() string { return a.operatorJWT }

// AccountOptions are what an account certificate carries beyond its name.
type AccountOptions struct {
	// JetStream turns JetStream on with no limit on streams, consumers or storage.
	JetStream bool
	Exports   []*jwt.Export
}

// MintAccount signs an account certificate.
func (a *Authority) MintAccount(name string, opts AccountOptions) (*Account, error) {
	kp, err := nkeys.CreateAccount()
	if err != nil {
		return nil, err
	}
	pub, _ := kp.PublicKey()
	ac := jwt.NewAccountClaims(pub)
	ac.Name = name
	if opts.JetStream {
		ac.Limits.JetStreamLimits = jwt.JetStreamLimits{MemoryStorage: -1, DiskStorage: -1, Streams: -1, Consumer: -1}
	}
	for _, e := range opts.Exports {
		ac.Exports.Add(e)
	}
	acc := &Account{Name: name, Public: pub, kp: kp, claims: ac}
	return acc, acc.sign(a.operatorKP)
}

func (acc *Account) sign(operator nkeys.KeyPair) (err error) {
	acc.JWT, err = acc.claims.Encode(operator)
	return err
}

// ImportStream adds a stream import to the account and re-signs it.
func (a *Authority) ImportStream(acc *Account, from *Account, subject, local, activation string) error {
	acc.claims.Imports.Add(&jwt.Import{Name: local, Subject: jwt.Subject(subject), Account: from.Public,
		LocalSubject: jwt.RenamingSubject(local), Type: jwt.Stream, Token: activation})
	return acc.sign(a.operatorKP)
}

// Activation is the token an exporting account signs so that one other account may import an
// export that requires approval.
func (acc *Account) Activation(to *Account, subject string) (string, error) {
	ac := jwt.NewActivationClaims(to.Public)
	ac.Name = subject
	ac.ImportSubject = jwt.Subject(subject)
	ac.ImportType = jwt.Stream
	return ac.Encode(acc.kp)
}

// UserSpec is one component's user in an account.
type UserSpec struct {
	Name        string
	Permissions mesh.Permissions
	// Expires is the certificate's lifetime; zero means it does not expire.
	Expires time.Duration
}

// MintUser signs a user certificate and returns it as a creds file's text.
func (acc *Account) MintUser(spec UserSpec) ([]byte, error) {
	ukp, err := nkeys.CreateUser()
	if err != nil {
		return nil, err
	}
	pub, _ := ukp.PublicKey()
	uc := jwt.NewUserClaims(pub)
	uc.Name = spec.Name
	uc.IssuerAccount = ""
	uc.Pub.Allow.Add(spec.Permissions.Publish...)
	uc.Sub.Allow.Add(spec.Permissions.Subscribe...)
	// A user may not turn a response permission on for itself: none is granted.
	if spec.Expires > 0 {
		uc.Expires = time.Now().Add(spec.Expires).Unix()
	}
	token, err := uc.Encode(acc.kp)
	if err != nil {
		return nil, fmt.Errorf("signing user %s: %w", spec.Name, err)
	}
	seed, err := ukp.Seed()
	if err != nil {
		return nil, err
	}
	return jwt.FormatUserConfig(token, seed)
}
