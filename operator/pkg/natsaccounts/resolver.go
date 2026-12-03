/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package natsaccounts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

// SystemInboxPrefix is the reply prefix of the operator's system connection.
const SystemInboxPrefix = "_INBOX.operator-system"

// SystemPermissions is what the operator's system user may do: push and drop account certificates,
// and watch connection events (the audit trail of who connected). It holds no data.
func SystemPermissions() mesh.Permissions {
	return mesh.Permissions{
		Publish:   []string{"$SYS.REQ.CLAIMS.UPDATE", "$SYS.REQ.CLAIMS.DELETE"},
		Subscribe: []string{SystemInboxPrefix + ".>", "$SYS.ACCOUNT.*.CONNECT"},
	}
}

const (
	subjectUpdate = "$SYS.REQ.CLAIMS.UPDATE"
	subjectDelete = "$SYS.REQ.CLAIMS.DELETE"
)

// Push gives the server's resolver an account certificate. The full resolver stores it and shares
// it with every server of the cluster; a newer certificate replaces the older one at once.
func Push(nc *nats.Conn, accountJWT string, timeout time.Duration) error {
	msg, err := nc.Request(subjectUpdate, []byte(accountJWT), timeout)
	if err != nil {
		return fmt.Errorf("pushing an account certificate: %w", err)
	}
	return resolverReply(msg.Data)
}

// Delete drops accounts from the resolver, and with them the data they hold. The request is a
// claim signed by the operator key, which the server checks.
func (a *Authority) Delete(nc *nats.Conn, timeout time.Duration, accounts ...string) error {
	opub, err := a.operatorKP.PublicKey()
	if err != nil {
		return err
	}
	gc := jwt.NewGenericClaims(opub)
	gc.Data["accounts"] = accounts
	token, err := gc.Encode(a.operatorKP)
	if err != nil {
		return err
	}
	msg, err := nc.Request(subjectDelete, []byte(token), timeout)
	if err != nil {
		return fmt.Errorf("deleting accounts: %w", err)
	}
	return resolverReply(msg.Data)
}

// ReleaseStorage tells the server the account holds no JetStream storage, by pushing its certificate
// once more with the limits at zero (JetStream off). The server keeps a deleted account loaded with
// its limits until it restarts, so its storage cap would stay counted against the file store and a
// new account could be refused as not fitting; an account is released here before it is deleted. The
// push is acknowledged only after the server has applied it, so on return the cap is free.
func (a *Authority) ReleaseStorage(nc *nats.Conn, timeout time.Duration, seed []byte, name string) error {
	acc, err := a.Account(seed, AccountSpec{Name: name})
	if err != nil {
		return err
	}
	if err = Push(nc, acc.JWT, timeout); err != nil {
		return fmt.Errorf("releasing the storage of account %s: %w", name, err)
	}
	return nil
}

// resolverReply reads the answer of a claims request: {"data":{"code":200,...}} or {"error":...}.
func resolverReply(data []byte) error {
	var r struct {
		Data  *struct{ Code int } `json:"data"`
		Error *struct {
			Code        int
			Description string
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return fmt.Errorf("unreadable resolver reply %q: %w", data, err)
	}
	switch {
	case r.Error != nil:
		return fmt.Errorf("the resolver refused: %d %s", r.Error.Code, r.Error.Description)
	case r.Data != nil && r.Data.Code == 200:
		return nil
	}
	return fmt.Errorf("unexpected resolver reply %q", data)
}

// Fingerprint identifies the content of an account certificate without its issue time, so a
// certificate signed again with the same content is not pushed again.
func Fingerprint(accountJWT string) string {
	ac, err := jwt.DecodeAccountClaims(accountJWT)
	if err != nil {
		return accountJWT
	}
	ac.IssuedAt = 0
	ac.ID = ""
	data, err := json.Marshal(ac)
	if err != nil {
		return accountJWT
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
