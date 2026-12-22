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

package vectorstore

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5"
)

// DefaultSSLMode is the sslmode every connection to the store uses unless the installation
// says otherwise.
const DefaultSSLMode = "require"

// Login is the administrator's login the operator provisions with.
type Login struct {
	Endpoint Endpoint
	Username string
	Password string
	// SSLMode is the PostgreSQL sslmode of the connection (require when empty): the
	// administrator's password never crosses a connection that may fall back to plain text.
	SSLMode string
}

// Tenant is what a namespace gets: a schema, and a role that owns it and nothing else.
type Tenant struct {
	Schema   string
	Role     string
	Password string
	// Fresh says the namespace has no login yet. A schema of the same name that is found is
	// then left over from an earlier namespace of that name, and is dropped, so a new
	// namespace never inherits the vectors of one that is gone.
	Fresh bool
}

// Admin provisions a namespace's schema and role. Ensure is idempotent for a tenant that is
// not Fresh: it makes what is missing and sets the role's password, keeping the data in the
// schema.
type Admin interface {
	Ensure(ctx context.Context, login Login, tenant Tenant) error
	// PutFingerprint stores the vectors of an embedding fingerprint in the tenant's schema, under
	// id. Storing an id that exists changes nothing.
	PutFingerprint(ctx context.Context, login Login, tenant Tenant, fp Fingerprint) error
	// GetFingerprint reads a fingerprint of the tenant's schema; found is false when there is none.
	GetFingerprint(ctx context.Context, login Login, tenant Tenant, id string) (fp Fingerprint, found bool, err error)
	// Drop removes the tenant's schema with everything in it, and its role. A tenant that is
	// already gone is not an error.
	Drop(ctx context.Context, login Login, tenant Tenant) error
}

// PGAdmin provisions through a PostgreSQL connection made as the administrator.
type PGAdmin struct{}

// Statements Ensure runs. Identifiers and the password are quoted by the server (format
// with %I and %L), never joined into the text here.
const (
	sqlExtension  = "SELECT format('CREATE EXTENSION IF NOT EXISTS %I SCHEMA public', $1::text)"
	sqlRoleExists = "SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)"
	roleFlags     = "LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION"
	sqlCreateRole = "SELECT format('CREATE ROLE %I " + roleFlags + " PASSWORD %L', $1::text, $2::text)"
	sqlAlterRole  = "SELECT format('ALTER ROLE %I " + roleFlags + " PASSWORD %L', $1::text, $2::text)"
	sqlDropSchema = "SELECT format('DROP SCHEMA IF EXISTS %I CASCADE', $1::text)"
	// The role holds grants on the public schema, which keep it from being dropped until its
	// privileges and anything it owns are gone.
	sqlDropOwned = "SELECT format('DROP OWNED BY %I', $1::text)"
	sqlDropRole  = "SELECT format('DROP ROLE IF EXISTS %I', $1::text)"
	sqlSchema    = "SELECT format('CREATE SCHEMA IF NOT EXISTS %I AUTHORIZATION %I', $1::text, $2::text)"
	sqlLock      = "SELECT pg_advisory_xact_lock(hashtext($1))"
	// Extensions are database-wide, not per namespace: two namespaces provisioning at once
	// would both run CREATE EXTENSION IF NOT EXISTS and one fail on pg_extension_name_index, so
	// they take one constant lock around it. The database's own grants are changed under it too.
	extensionsLockKey = "kubemoot-extensions"
	// The role gets its schema and the use of public (the vector type lives there), never the
	// right to create in public, which every namespace's role would then share.
	sqlNoPublicCreate = "REVOKE CREATE ON SCHEMA public FROM PUBLIC"
	// The role is granted the connection by name: a database may let nobody but its owner connect (CloudNativePG 1.31
	// revokes CONNECT from PUBLIC on every database it makes).
	sqlConnect      = "SELECT format('GRANT CONNECT ON DATABASE %I TO %I', current_database(), $1::text)"
	sqlCanConnect   = "SELECT has_database_privilege($1::text, current_database(), 'CONNECT')"
	sqlSchemaAccess = "SELECT format('REVOKE ALL ON SCHEMA %1$I FROM PUBLIC; GRANT ALL ON SCHEMA %1$I TO %2$I; REVOKE CREATE ON SCHEMA public FROM %2$I; GRANT USAGE ON SCHEMA public TO %2$I; ALTER ROLE %2$I SET search_path = %1$I, public', $1::text, $2::text)"
)

// ProvisioningVersion changes whenever Ensure provisions more than before (a new extension or grant),
// so a namespace provisioned by an older operator is provisioned again.
const ProvisioningVersion = "3"

// Extensions are what the indexer and the query services need in the store: vector for the
// embeddings, and hstore and uuid-ossp, which Spring AI's PgVectorStore creates (IF NOT
// EXISTS) when it initializes a collection's schema. PostgreSQL skips the privilege check for
// IF NOT EXISTS only when the extension is already there, so the operator, the one party
// with the right to create extensions, creates them all; a namespace's role never holds
// CREATE on the database. They go in the public schema, which every role can use.
var Extensions = []string{"vector", "hstore", "uuid-ossp"}

// Ensure creates the extensions, the role and the schema the role owns, and confines the
// role's search path to the schema. It revokes the schema from everyone else, so one
// namespace's role cannot read another's schema.
func (PGAdmin) Ensure(ctx context.Context, login Login, t Tenant) error {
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
	if err := ensureTenant(ctx, tx, t); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Drop removes the schema and the role of a tenant, in one transaction.
func (PGAdmin) Drop(ctx context.Context, login Login, t Tenant) error {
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
	if err := lockTenant(ctx, tx, t.Schema); err != nil {
		return err
	}
	if err := execFormatted(ctx, tx, sqlDropSchema, t.Schema); err != nil {
		return fmt.Errorf("drop schema %s: %w", t.Schema, err)
	}
	if err := dropRole(ctx, tx, t.Role); err != nil {
		return fmt.Errorf("drop role %s: %w", t.Role, err)
	}
	return tx.Commit(ctx)
}

// dropRole drops the role's privileges and objects, then the role. A role that does not
// exist has nothing to drop.
func dropRole(ctx context.Context, tx pgx.Tx, role string) error {
	var exists bool
	if err := tx.QueryRow(ctx, sqlRoleExists, role).Scan(&exists); err != nil || !exists {
		return err
	}
	if err := execFormatted(ctx, tx, sqlDropOwned, role); err != nil {
		return err
	}
	return execFormatted(ctx, tx, sqlDropRole, role)
}

// ensureTenant runs the provisioning statements in one transaction, serialized per
// schema so two reconciles of one namespace cannot race on CREATE ROLE.
func ensureTenant(ctx context.Context, tx pgx.Tx, t Tenant) error {
	if err := lockTenant(ctx, tx, t.Schema); err != nil {
		return err
	}
	if err := ensureExtensions(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, sqlNoPublicCreate); err != nil {
		return fmt.Errorf("close the public schema to new objects: %w", err)
	}
	if err := ensureRole(ctx, tx, t); err != nil {
		return fmt.Errorf("provision role %s: %w", t.Role, err)
	}
	if err := letConnect(ctx, tx, t.Role); err != nil {
		return fmt.Errorf("let role %s connect: %w", t.Role, err)
	}
	if t.Fresh {
		if err := execFormatted(ctx, tx, sqlDropSchema, t.Schema); err != nil {
			return fmt.Errorf("drop the left-over schema %s: %w", t.Schema, err)
		}
	}
	if err := execFormatted(ctx, tx, sqlSchema, t.Schema, t.Role); err != nil {
		return fmt.Errorf("provision schema %s: %w", t.Schema, err)
	}
	if err := execFormatted(ctx, tx, sqlSchemaAccess, t.Schema, t.Role); err != nil {
		return fmt.Errorf("confine role %s to schema %s: %w", t.Role, t.Schema, err)
	}
	return nil
}

// lockTenant takes the schema's lock and the one of what every tenant shares: the extensions, and the database's grants,
// which provisioning adds to and dropping a role takes from.
func lockTenant(ctx context.Context, tx pgx.Tx, schema string) error {
	for _, key := range []string{schema, extensionsLockKey} {
		if _, err := tx.Exec(ctx, sqlLock, key); err != nil {
			return err
		}
	}
	return nil
}

// letConnect grants the role the connection to the database, and checks it: PostgreSQL answers a grant the administrator
// may not make with a warning, not an error.
func letConnect(ctx context.Context, tx pgx.Tx, role string) error {
	if err := execFormatted(ctx, tx, sqlConnect, role); err != nil {
		return err
	}
	var can bool
	if err := tx.QueryRow(ctx, sqlCanConnect, role).Scan(&can); err != nil {
		return err
	}
	if !can {
		return errors.New("the database lets only named roles connect, and the administrator may not add one: it must own the database")
	}
	return nil
}

// ensureExtensions creates each extension the store's clients need, in the public schema.
func ensureExtensions(ctx context.Context, tx pgx.Tx) error {
	for _, ext := range Extensions {
		if err := execFormatted(ctx, tx, sqlExtension, ext); err != nil {
			return fmt.Errorf("the vector store needs the %s extension: %w", ext, err)
		}
	}
	return nil
}

// ensureRole creates the role, or sets the password of the one that exists.
func ensureRole(ctx context.Context, tx pgx.Tx, t Tenant) error {
	var exists bool
	if err := tx.QueryRow(ctx, sqlRoleExists, t.Role).Scan(&exists); err != nil {
		return err
	}
	stmt := sqlCreateRole
	if exists {
		stmt = sqlAlterRole
	}
	return execFormatted(ctx, tx, stmt, t.Role, t.Password)
}

// execFormatted has the server build a statement with format() from the arguments, so
// each is quoted as the server reads it, then runs the statement it built.
func execFormatted(ctx context.Context, tx pgx.Tx, build string, args ...any) error {
	var stmt string
	if err := tx.QueryRow(ctx, build, args...).Scan(&stmt); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, stmt)
	return err
}

func (l Login) url() string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(l.Username, l.Password),
		Host:   net.JoinHostPort(l.Endpoint.Host, strconv.Itoa(l.Endpoint.Port)),
		Path:   "/" + l.Endpoint.Database,
	}
	mode := l.SSLMode
	if mode == "" {
		mode = DefaultSSLMode
	}
	u.RawQuery = url.Values{"sslmode": {mode}}.Encode()
	return u.String()
}
