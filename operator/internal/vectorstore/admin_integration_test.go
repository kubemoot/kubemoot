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
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// testDatabaseEnv names the administrator's URL of a PostgreSQL with the pgvector
// extension, for example postgres://postgres:admin@127.0.0.1:5432/vectors. Without it these
// tests skip; the repository's CI runs a pgvector service container and sets it.
const testDatabaseEnv = "KUBEMOOT_TEST_DATABASE_URL"

func adminLogin(t *testing.T) Login {
	t.Helper()
	raw := os.Getenv(testDatabaseEnv)
	if raw == "" {
		t.Skipf("%s is not set", testDatabaseEnv)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	pass, _ := u.User.Password()
	return Login{
		Endpoint: Endpoint{Host: u.Hostname(), Port: port, Database: u.Path[1:]},
		Username: u.User.Username(),
		Password: pass,
		SSLMode:  sslModeOf(u),
	}
}

// sslModeOf is the sslmode the test URL names; a test database without a certificate uses none.
func sslModeOf(u *url.URL) string {
	if m := u.Query().Get("sslmode"); m != "" {
		return m
	}
	return "disable"
}

func connectAs(t *testing.T, admin Login, role, password string) *pgx.Conn {
	t.Helper()
	as := admin
	as.Username, as.Password = role, password
	conn, err := pgx.Connect(context.Background(), as.url())
	if err != nil {
		t.Fatalf("connect as %s: %v", role, err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func dropTenant(t *testing.T, admin Login, tn Tenant) {
	t.Helper()
	conn := connectAs(t, admin, admin.Username, admin.Password)
	ctx := context.Background()
	_, _ = conn.Exec(ctx, "DROP SCHEMA IF EXISTS "+pgx.Identifier{tn.Schema}.Sanitize()+" CASCADE")
	_, _ = conn.Exec(ctx, "DROP ROLE IF EXISTS "+pgx.Identifier{tn.Role}.Sanitize())
}

func uniqueTenant(t *testing.T, ns string) Tenant {
	t.Helper()
	name := SchemaName(ns + "-" + strconv.FormatInt(time.Now().UnixNano()%1_000_000, 36))
	return Tenant{Schema: name, Role: name, Password: "pw-" + name}
}

func TestEnsureGivesANamespaceItsOwnSchemaAndRole(t *testing.T) {
	admin := adminLogin(t)
	a, b := uniqueTenant(t, "team-a"), uniqueTenant(t, "team-b")
	t.Cleanup(func() { dropTenant(t, admin, a); dropTenant(t, admin, b) })
	ctx := context.Background()
	for _, tn := range []Tenant{a, b} {
		if err := (PGAdmin{}).Ensure(ctx, admin, tn); err != nil {
			t.Fatalf("Ensure %s: %v", tn.Schema, err)
		}
	}
	ca := connectAs(t, admin, a.Role, a.Password)
	if _, err := ca.Exec(ctx, "CREATE TABLE data_docs (id int, embedding vector(3))"); err != nil {
		t.Fatalf("a role cannot create a table with a vector column in its own schema: %v", err)
	}
	var schema string
	if err := ca.QueryRow(ctx, "SELECT table_schema FROM information_schema.tables WHERE table_name = 'data_docs'").Scan(&schema); err != nil || schema != a.Schema {
		t.Fatalf("the table landed in %q (%v), want the role's schema %q through its search path", schema, err, a.Schema)
	}
	if _, err := ca.Exec(ctx, "CREATE TABLE public.shared_channel (id int)"); err == nil {
		_, _ = ca.Exec(ctx, "DROP TABLE public.shared_channel")
		t.Fatal("a namespace's role created an object in the public schema every namespace shares")
	}
	cb := connectAs(t, admin, b.Role, b.Password)
	if _, err := cb.Exec(ctx, "SELECT * FROM "+pgx.Identifier{a.Schema, "data_docs"}.Sanitize()); err == nil {
		t.Fatal("one namespace's role read another namespace's schema")
	}
	if _, err := cb.Exec(ctx, "CREATE TABLE "+pgx.Identifier{a.Schema, "stray"}.Sanitize()+" (id int)"); err == nil {
		t.Fatal("one namespace's role created a table in another namespace's schema")
	}
}

func TestEnsureIsRepeatableAndRotatesThePassword(t *testing.T) {
	admin := adminLogin(t)
	tn := uniqueTenant(t, "rotate")
	t.Cleanup(func() { dropTenant(t, admin, tn) })
	ctx := context.Background()
	if err := (PGAdmin{}).Ensure(ctx, admin, tn); err != nil {
		t.Fatal(err)
	}
	conn := connectAs(t, admin, tn.Role, tn.Password)
	if _, err := conn.Exec(ctx, "CREATE TABLE data_keep (id int)"); err != nil {
		t.Fatal(err)
	}
	tn.Password += "-rotated"
	if err := (PGAdmin{}).Ensure(ctx, admin, tn); err != nil { // not Fresh: the data stays
		t.Fatalf("second Ensure: %v", err)
	}
	again := connectAs(t, admin, tn.Role, tn.Password)
	var n int
	if err := again.QueryRow(ctx, "SELECT count(*) FROM data_keep").Scan(&n); err != nil {
		t.Fatalf("the data did not survive a repeated Ensure: %v", err)
	}
}

func TestEnsureReportsAnAdministratorItCannotUse(t *testing.T) {
	admin := adminLogin(t)
	admin.Password = "not-the-password"
	if err := (PGAdmin{}).Ensure(context.Background(), admin, uniqueTenant(t, "bad")); err == nil {
		t.Fatal("Ensure accepted a wrong administrator password")
	}
}

func TestEnsureQuotesHostileNames(t *testing.T) {
	admin := adminLogin(t)
	tn := Tenant{Schema: `kubemoot_x"; DROP TABLE y; --`, Role: `kubemoot_x"; DROP TABLE y; --`, Password: `p'w"; --`}
	t.Cleanup(func() { dropTenant(t, admin, tn) })
	if err := (PGAdmin{}).Ensure(context.Background(), admin, tn); err != nil {
		t.Fatalf("a hostile name was not quoted safely: %v", err)
	}
	connectAs(t, admin, tn.Role, tn.Password)
}

// A namespace of a name that was used before starts empty: what the earlier namespace left in
// the schema is not handed to it.
func TestAFreshTenantDoesNotInheritALeftOverSchema(t *testing.T) {
	admin := adminLogin(t)
	tn := uniqueTenant(t, "reborn")
	t.Cleanup(func() { dropTenant(t, admin, tn) })
	ctx := context.Background()
	if err := (PGAdmin{}).Ensure(ctx, admin, tn); err != nil {
		t.Fatal(err)
	}
	old := connectAs(t, admin, tn.Role, tn.Password)
	if _, err := old.Exec(ctx, "CREATE TABLE data_old (id int)"); err != nil {
		t.Fatal(err)
	}

	tn.Fresh, tn.Password = true, "new-"+tn.Password
	if err := (PGAdmin{}).Ensure(ctx, admin, tn); err != nil {
		t.Fatal(err)
	}
	conn := connectAs(t, admin, tn.Role, tn.Password)
	if _, err := conn.Exec(ctx, "SELECT * FROM data_old"); err == nil {
		t.Fatal("a new namespace of an old name inherited the old namespace's table")
	}
}

func TestDropRemovesTheSchemaAndRoleAndIsRepeatable(t *testing.T) {
	admin := adminLogin(t)
	tn := uniqueTenant(t, "dropme")
	ctx := context.Background()
	if err := (PGAdmin{}).Ensure(ctx, admin, tn); err != nil {
		t.Fatal(err)
	}
	conn := connectAs(t, admin, tn.Role, tn.Password)
	if _, err := conn.Exec(ctx, "CREATE TABLE data_docs (id int)"); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ {
		if err := (PGAdmin{}).Drop(ctx, admin, tn); err != nil {
			t.Fatalf("Drop #%d: %v", i+1, err)
		}
	}

	root := connectAs(t, admin, admin.Username, admin.Password)
	var n int
	if err := root.QueryRow(ctx, "SELECT (SELECT count(*) FROM pg_namespace WHERE nspname = $1) + (SELECT count(*) FROM pg_roles WHERE rolname = $1)", tn.Schema).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d of the schema and role remain, %v", n, err)
	}
}

func TestAFingerprintIsStoredByIDAndTheRoleCanReadIt(t *testing.T) {
	admin := adminLogin(t)
	tn := uniqueTenant(t, "fp")
	t.Cleanup(func() { dropTenant(t, admin, tn) })
	ctx := context.Background()
	if err := (PGAdmin{}).Ensure(ctx, admin, tn); err != nil {
		t.Fatal(err)
	}
	assertNoFingerprint(t, admin, tn, "fp-1")
	fp := Fingerprint{ID: "fp-1", ProbeSet: "v1", Vectors: [][]float32{{0.5, 0.25}, {1, 0}}}
	for i := 0; i < 2; i++ { // a second store of the same id changes nothing
		if err := (PGAdmin{}).PutFingerprint(ctx, admin, tn, fp); err != nil {
			t.Fatal(err)
		}
	}
	got, found, err := (PGAdmin{}).GetFingerprint(ctx, admin, tn, "fp-1")
	if err != nil || !found || got.ProbeSet != "v1" || len(got.Vectors) != 2 || got.Vectors[0][0] != 0.5 {
		t.Fatalf("got %+v, found %v, %v", got, found, err)
	}
	assertRoleReadsFingerprint(t, admin, tn)
	assertNoFingerprint(t, admin, tn, "never-stored")
}

func assertNoFingerprint(t *testing.T, admin Login, tn Tenant, id string) {
	t.Helper()
	if _, found, err := (PGAdmin{}).GetFingerprint(context.Background(), admin, tn, id); err != nil || found {
		t.Errorf("%s: found %v, %v; want none", id, found, err)
	}
}

func assertRoleReadsFingerprint(t *testing.T, admin Login, tn Tenant) {
	t.Helper()
	var probeSet string
	row := connectAs(t, admin, tn.Role, tn.Password).QueryRow(context.Background(), "SELECT probe_set FROM "+FingerprintTable+" WHERE id = 'fp-1'")
	if err := row.Scan(&probeSet); err != nil || probeSet != "v1" {
		t.Errorf("the namespace's own role cannot read its fingerprint: %v", err)
	}
}

// springAIInitializeSchema is what Spring AI's PgVectorStore runs when initialize-schema is
// on (the indexer's setting), in the order it runs it: the extensions, then the table and
// the index of a collection, unqualified, so they land in the first schema of the search
// path. The indexer's version of Spring AI is the source of the text.
var springAIInitializeSchema = []string{
	`CREATE EXTENSION IF NOT EXISTS vector`,
	`CREATE EXTENSION IF NOT EXISTS hstore`,
	`CREATE EXTENSION IF NOT EXISTS "uuid-ossp"`,
	`CREATE TABLE IF NOT EXISTS data_docs (
	id uuid DEFAULT uuid_generate_v4() PRIMARY KEY,
	content text,
	metadata json,
	embedding vector(3)
)`,
	`CREATE INDEX IF NOT EXISTS spring_ai_vector_index ON data_docs USING HNSW (embedding vector_cosine_ops)`,
}

func TestTheRoleRunsSpringAIsInitializeSchemaAfterEnsure(t *testing.T) {
	admin := adminLogin(t)
	tn := uniqueTenant(t, "indexer")
	t.Cleanup(func() { dropTenant(t, admin, tn) })
	ctx := context.Background()
	if err := (PGAdmin{}).Ensure(ctx, admin, tn); err != nil {
		t.Fatal(err)
	}
	conn := connectAs(t, admin, tn.Role, tn.Password)
	for _, stmt := range springAIInitializeSchema {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("the namespace role cannot run Spring AI's initialize-schema statement %q: %v", stmt, err)
		}
	}
	var schema string
	if err := conn.QueryRow(ctx, "SELECT table_schema FROM information_schema.tables WHERE table_name = 'data_docs'").Scan(&schema); err != nil || schema != tn.Schema {
		t.Fatalf("the collection table landed in %q (%v), want the role's schema %q", schema, err, tn.Schema)
	}
	assertRoleUnprivileged(t, conn)
}

// assertRoleUnprivileged fails when the connection's role holds any privilege that is the operator's.
func assertRoleUnprivileged(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	ctx := context.Background()
	var super, createDB, createRole bool
	if err := conn.QueryRow(ctx, "SELECT rolsuper, rolcreatedb, rolcreaterole FROM pg_roles WHERE rolname = current_user").Scan(&super, &createDB, &createRole); err != nil || super || createDB || createRole {
		t.Fatalf("role flags super=%v createdb=%v createrole=%v (%v), want none", super, createDB, createRole, err)
	}
	var canCreate bool
	if err := conn.QueryRow(ctx, "SELECT has_database_privilege(current_user, current_database(), 'CREATE')").Scan(&canCreate); err != nil || canCreate {
		t.Fatalf("the role holds CREATE on the database (%v), which only the operator may", err)
	}
}

// A role the operator never provisioned fails on the same statements, the failure the
// indexer Jobs showed: the role is right not to be allowed to create extensions.
func TestARoleWithoutTheExtensionsFailsSpringAIsInitializeSchema(t *testing.T) {
	admin := adminLogin(t)
	tn := uniqueTenant(t, "unprovisioned")
	t.Cleanup(func() { dropTenant(t, admin, tn) })
	ctx := context.Background()
	root := connectAs(t, admin, admin.Username, admin.Password)
	for _, ext := range Extensions {
		if _, err := root.Exec(ctx, "DROP EXTENSION IF EXISTS "+pgx.Identifier{ext}.Sanitize()+" CASCADE"); err != nil {
			t.Fatal(err)
		}
	}
	// The role of a store that was provisioned before the extensions: only vector exists.
	if _, err := root.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS vector"); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, "CREATE ROLE "+pgx.Identifier{tn.Role}.Sanitize()+" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '"+tn.Password+"'"); err != nil {
		t.Fatal(err)
	}
	conn := connectAs(t, admin, tn.Role, tn.Password)
	_, err := conn.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS hstore`)
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("got %v, want permission denied for a role to create an extension that is missing", err)
	}
	// Ensure puts the extensions back, so the same role's statement then succeeds.
	if err := (PGAdmin{}).Ensure(ctx, admin, tn); err != nil {
		t.Fatal(err)
	}
	conn2 := connectAs(t, admin, tn.Role, tn.Password)
	if _, err := conn2.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS hstore`); err != nil {
		t.Fatalf("after Ensure the same statement fails: %v", err)
	}
}
