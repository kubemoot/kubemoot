/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// ledgerAction is the action name of a retired crew's entry in the Moot store's audit trail, the
// store's records facet.
const ledgerAction = "crew.retired"

// The key of each object id of a ledger entry. The store keeps the audit trail content-free (ids
// of printable characters, no spaces), so the purpose and the former are digests and times are
// RFC 3339.
const (
	ledgerKeyCrew    = "crew:"
	ledgerKeyPurpose = "purpose-sha256:"
	ledgerKeyFormer  = "former-sha256:"
	ledgerKeyFormed  = "formed:"
	ledgerKeyRetired = "retired:"
	ledgerKeyOutcome = "outcome:"
)

// CrewLedger is the store's part of a crew's ledger entry: the Moot store's audit trail.
type CrewLedger interface {
	// Namespace is the Moot's namespace the store serves.
	Namespace() string
	// AppendAudit records an action and the ids it is about. The principal is empty for the system.
	AppendAudit(ctx context.Context, principal, action string, objects []string) error
}

// ledgerEntry is what the ledger keeps of one retired crew.
type ledgerEntry struct {
	Crew       string
	Purpose    string
	FormedAt   time.Time
	RetiredAt  time.Time
	FormerHash string
	Outcome    string
}

// sha256Hex is the SHA-256 of a text, in hexadecimal.
func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// objects are the entry's ids for the audit trail. The purpose is stored as its digest: the
// trail holds ids, never text, and the readable purpose is on the crew's Event. A crew formed
// with no former has no former id.
func (e ledgerEntry) objects() []string {
	out := []string{
		ledgerKeyCrew + e.Crew,
		ledgerKeyPurpose + sha256Hex(e.Purpose),
		ledgerKeyFormed + e.FormedAt.UTC().Format(time.RFC3339),
		ledgerKeyRetired + e.RetiredAt.UTC().Format(time.RFC3339),
		ledgerKeyOutcome + e.Outcome,
	}
	if e.FormerHash != "" {
		out = append(out, ledgerKeyFormer+e.FormerHash)
	}
	return out
}
