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
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nkeys"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

// UserSpec is one component's user in an account.
type UserSpec struct {
	// Name is shown in the server's logs and connection events; it is the audit trail of the
	// connection, so it names the component and the crew.
	Name        string
	Tags        []string
	Permissions mesh.Permissions
	// TTL is how long the certificate lives. A credential that never expires is not minted.
	TTL time.Duration
}

// Creds is a minted user: the certificate and the private key, and the creds file both go in.
type Creds struct {
	Public  string
	JWT     string
	Seed    []byte
	Expires time.Time
	// File is the text of a .creds file, what every Kubemoot client reads.
	File []byte
}

// ErrNoExpiry is returned for a user spec with no lifetime.
var ErrNoExpiry = errors.New("a user credential must expire")

// ErrEmptyAllowList is returned for a permission set with an empty allow list. In a NATS user an
// empty list means "allow everything", so a profile that names only one list would otherwise open
// the other.
var ErrEmptyAllowList = errors.New("a user must name both its publish and its subscribe allow lists")

// MintUser signs a user certificate.
func (acc *Account) MintUser(spec UserSpec) (Creds, error) {
	if spec.TTL <= 0 {
		return Creds{}, fmt.Errorf("%s: %w", spec.Name, ErrNoExpiry)
	}
	if len(spec.Permissions.Publish) == 0 || len(spec.Permissions.Subscribe) == 0 {
		return Creds{}, fmt.Errorf("%s: %w", spec.Name, ErrEmptyAllowList)
	}
	ukp, err := nkeys.CreateUser()
	if err != nil {
		return Creds{}, err
	}
	pub, err := ukp.PublicKey()
	if err != nil {
		return Creds{}, err
	}
	uc := jwt.NewUserClaims(pub)
	uc.Name = spec.Name
	uc.Tags.Add(spec.Tags...)
	uc.Pub.Allow.Add(spec.Permissions.Publish...)
	uc.Sub.Allow.Add(spec.Permissions.Subscribe...)
	// A component speaks the plain protocol only: no websocket, MQTT or leaf-node connection.
	uc.AllowedConnectionTypes.Add(jwt.ConnectionTypeStandard)
	expires := time.Now().Add(spec.TTL)
	uc.Expires = expires.Unix()
	token, err := uc.Encode(acc.kp)
	if err != nil {
		return Creds{}, fmt.Errorf("signing user %s: %w", spec.Name, err)
	}
	seed, err := ukp.Seed()
	if err != nil {
		return Creds{}, err
	}
	file, err := jwt.FormatUserConfig(token, seed)
	if err != nil {
		return Creds{}, err
	}
	return Creds{Public: pub, JWT: token, Seed: seed, Expires: expires, File: file}, nil
}

// Sign signs a server nonce with the user's key, for a connection that presents the certificate
// through callbacks instead of a creds file.
func (c Creds) Sign(nonce []byte) ([]byte, error) {
	kp, err := nkeys.FromSeed(c.Seed)
	if err != nil {
		return nil, err
	}
	return kp.Sign(nonce)
}
