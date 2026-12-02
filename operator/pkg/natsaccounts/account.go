/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package natsaccounts

import (
	"fmt"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nkeys"
)

// Export is a subject space an account offers to others.
type Export struct {
	Name    string
	Subject string
	// Service makes it a request and reply service; the default is a stream.
	Service bool
	// ApprovalRequired means an importer needs an activation token signed by the exporting account.
	ApprovalRequired bool
}

// Import is a subject space an account takes from another account.
type Import struct {
	Name string
	// From is the public key of the exporting account.
	From    string
	Subject string
	// Local is where the imported subjects appear in this account. Empty keeps the subject.
	Local   string
	Service bool
	// Token is the activation token for an export that requires approval.
	Token string
}

// AccountSpec is what an account certificate says.
type AccountSpec struct {
	Name string
	// DiskBytes is the JetStream storage the account may use. Zero leaves JetStream off for it.
	DiskBytes int64
	Exports   []Export
	Imports   []Import
	// Revoked maps a user's public key to when the revocation takes effect.
	Revoked map[string]time.Time
}

// Account is one signed account: its key (which signs its users) and its certificate.
type Account struct {
	Name   string
	Public string
	JWT    string
	kp     nkeys.KeyPair
	seed   []byte
}

// NewAccountSeed generates the key of a new account.
func NewAccountSeed() ([]byte, error) {
	kp, err := nkeys.CreateAccount()
	if err != nil {
		return nil, err
	}
	return kp.Seed()
}

// Account signs the certificate of the account holding the key in seed.
func (a *Authority) Account(seed []byte, spec AccountSpec) (*Account, error) {
	return a.account(seed, spec)
}

func (a *Authority) account(seed []byte, spec AccountSpec) (*Account, error) {
	kp, err := nkeys.FromSeed(seed)
	if err != nil {
		return nil, fmt.Errorf("account %s seed: %w", spec.Name, err)
	}
	pub, err := kp.PublicKey()
	if err != nil {
		return nil, err
	}
	ac := jwt.NewAccountClaims(pub)
	ac.Name = spec.Name
	ac.Limits.JetStreamLimits = jetStreamLimits(spec.DiskBytes)
	addExports(ac, spec.Exports)
	addImports(ac, spec.Imports)
	for user, at := range spec.Revoked {
		ac.RevokeAt(user, at)
	}
	token, err := ac.Encode(a.operatorKP)
	if err != nil {
		return nil, fmt.Errorf("signing account %s: %w", spec.Name, err)
	}
	return &Account{Name: spec.Name, Public: pub, JWT: token, kp: kp, seed: seed}, nil
}

// jetStreamLimits turns the storage cap into the limits an account carries. Memory storage is
// off, every stream must declare a size so one crew cannot take a namespace's whole cap, and
// the counts of streams and consumers are not limited: the cap is the limit.
func jetStreamLimits(diskBytes int64) jwt.JetStreamLimits {
	if diskBytes <= 0 {
		return jwt.JetStreamLimits{}
	}
	return jwt.JetStreamLimits{DiskStorage: diskBytes, Streams: -1, Consumer: -1, MaxBytesRequired: true}
}

func addExports(ac *jwt.AccountClaims, exports []Export) {
	for _, e := range exports {
		kind := jwt.Stream
		if e.Service {
			kind = jwt.Service
		}
		ac.Exports.Add(&jwt.Export{Name: e.Name, Subject: jwt.Subject(e.Subject), Type: kind,
			TokenReq: e.ApprovalRequired})
	}
}

func addImports(ac *jwt.AccountClaims, imports []Import) {
	for _, i := range imports {
		kind := jwt.Stream
		if i.Service {
			kind = jwt.Service
		}
		imp := &jwt.Import{Name: i.Name, Subject: jwt.Subject(i.Subject), Account: i.From, Type: kind, Token: i.Token}
		if i.Local != "" {
			imp.LocalSubject = jwt.RenamingSubject(i.Local)
		}
		ac.Imports.Add(imp)
	}
}

// Seed is the account's private key. The operator keeps it in a Secret of its own.
func (acc *Account) Seed() []byte { return acc.seed }

// Activation signs the token that lets one other account import an export that requires approval.
func (acc *Account) Activation(to, subject string, service bool) (string, error) {
	ac := jwt.NewActivationClaims(to)
	ac.Name = subject
	ac.ImportSubject = jwt.Subject(subject)
	ac.ImportType = jwt.Stream
	if service {
		ac.ImportType = jwt.Service
	}
	return ac.Encode(acc.kp)
}
