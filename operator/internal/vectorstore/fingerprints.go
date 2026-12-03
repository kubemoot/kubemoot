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

// Package vectorstore is the operator's side of the installation's vector store, one
// PostgreSQL with the pgvector extension. It names a namespace's schema and role and a
// RAGSource's collection, reads the endpoint the installation setting gives, and
// provisions the schema and role as the administrator.
package vectorstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// FingerprintTable is the table of a namespace's schema that holds embedding fingerprints: the
// vectors the embedding model made of the probe texts, by fingerprint id. The query service reads
// it with its namespace's role.
const FingerprintTable = "kubemoot_fingerprints"

// Fingerprint is a measurement of an embedding model: the vectors of the probe texts.
type Fingerprint struct {
	ID       string
	ProbeSet string
	Vectors  [][]float32
}

const (
	sqlFingerprintTable = "SELECT format('CREATE TABLE IF NOT EXISTS %1$I.%3$I (id text PRIMARY KEY, probe_set text NOT NULL, vectors jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now()); ALTER TABLE %1$I.%3$I OWNER TO %2$I', $1::text, $2::text, $3::text)"
	sqlFingerprintPut   = "SELECT format('INSERT INTO %1$I.%2$I (id, probe_set, vectors) VALUES ($1, $2, $3::jsonb) ON CONFLICT (id) DO NOTHING', $1::text, $2::text)"
	sqlFingerprintGet   = "SELECT format('SELECT probe_set, vectors FROM %1$I.%2$I WHERE id = $1', $1::text, $2::text)"
)

// PutFingerprint creates the table when the schema has none and stores the fingerprint.
func (PGAdmin) PutFingerprint(ctx context.Context, login Login, t Tenant, fp Fingerprint) error {
	conn, err := pgx.Connect(ctx, login.url())
	if err != nil {
		return fmt.Errorf("connect to the vector store as its administrator: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, sqlLock, t.Schema); err != nil {
		return err
	}
	if err := execFormatted(ctx, tx, sqlFingerprintTable, t.Schema, t.Role, FingerprintTable); err != nil {
		return fmt.Errorf("make the fingerprint table of schema %s: %w", t.Schema, err)
	}
	raw, err := json.Marshal(fp.Vectors)
	if err != nil {
		return err
	}
	var stmt string
	if err := tx.QueryRow(ctx, sqlFingerprintPut, t.Schema, FingerprintTable).Scan(&stmt); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, stmt, fp.ID, fp.ProbeSet, string(raw)); err != nil {
		return fmt.Errorf("store fingerprint %s: %w", fp.ID, err)
	}
	return tx.Commit(ctx)
}

// GetFingerprint reads a fingerprint; a schema without the table has none.
func (PGAdmin) GetFingerprint(ctx context.Context, login Login, t Tenant, id string) (Fingerprint, bool, error) {
	conn, err := pgx.Connect(ctx, login.url())
	if err != nil {
		return Fingerprint{}, false, fmt.Errorf("connect to the vector store as its administrator: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var stmt string
	if err := conn.QueryRow(ctx, sqlFingerprintGet, t.Schema, FingerprintTable).Scan(&stmt); err != nil {
		return Fingerprint{}, false, err
	}
	var raw []byte
	fp := Fingerprint{ID: id}
	err = conn.QueryRow(ctx, stmt, id).Scan(&fp.ProbeSet, &raw)
	var pgErr interface{ SQLState() string }
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Fingerprint{}, false, nil
	case errors.As(err, &pgErr) && (pgErr.SQLState() == "42P01" || pgErr.SQLState() == "3F000"): // no table or schema yet
		return Fingerprint{}, false, nil
	case err != nil:
		return Fingerprint{}, false, err
	}
	if err := json.Unmarshal(raw, &fp.Vectors); err != nil {
		return Fingerprint{}, false, fmt.Errorf("fingerprint %s is not readable: %w", id, err)
	}
	return fp, true, nil
}
