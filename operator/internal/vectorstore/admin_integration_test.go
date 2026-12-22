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

// What the indexer's start-up statements need is not listed here: the indexer's own test
// (indexer/.../PgVectorStoreStartupTest) boots its real Spring context as a role this Ensure
// provisions (cmd/vectorstore-provision) and so runs whatever Spring AI issues. This test checks
// what Ensure promises: the extensions exist, the schema is the role's, and the role holds nothing
// more than that.
func TestEnsureLeavesTheExtensionsAndAnUnprivilegedRoleThatOwnsItsSchema(t *testing.T) {
	admin := adminLogin(t)
	tn := uniqueTenant(t, "indexer")
	t.Cleanup(func() { dropTenant(t, admin, tn) })
	ctx := context.Background()
	if err := (PGAdmin{}).Ensure(ctx, admin, tn); err != nil {
		t.Fatal(err)
	}
	conn := connectAs(t, admin, tn.Role, tn.Password)
	for _, ext := range Extensions {
		var n int
		if err := conn.QueryRow(ctx, "SELECT count(*) FROM pg_extension WHERE extname = $1", ext).Scan(&n); err != nil || n != 1 {
			t.Errorf("extension %s is not installed (%v)", ext, err)
		}
	}
	var owner string
	if err := conn.QueryRow(ctx, "SELECT schema_owner FROM information_schema.schemata WHERE schema_name = $1", tn.Schema).Scan(&owner); err != nil || owner != tn.Role {
		t.Errorf("schema %s is owned by %q (%v), want the role %s", tn.Schema, owner, err, tn.Role)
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

// throwawayDatabase creates a database no other test touches, with no extension in it, and
// returns the administrator's login for it. It is dropped when the test ends, so a test that
// removes extensions never changes the shared database.
func throwawayDatabase(t *testing.T) Login {
	t.Helper()
	admin := adminLogin(t)
	root := connectAs(t, admin, admin.Username, admin.Password)
	ctx := context.Background()
	name := "kubemoot_t_" + strconv.FormatInt(time.Now().UnixNano()%1_000_000_000, 36)
	if _, err := root.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = root.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	})
	admin.Endpoint.Database = name
	return admin
}

// A role the operator never provisioned fails on the same statements, the failure the
// indexer Jobs showed: the role is right not to be allowed to create extensions.
func TestARoleWithoutTheExtensionsFailsSpringAIsInitializeSchema(t *testing.T) {
	admin := throwawayDatabase(t)
	tn := uniqueTenant(t, "unprovisioned")
	ctx := context.Background()
	root := connectAs(t, admin, admin.Username, admin.Password)
	// The role of a store that was provisioned before the extensions: only vector exists. The
	// password is quoted by the server, as in production.
	if _, err := root.Exec(ctx, "CREATE EXTENSION vector"); err != nil {
		t.Fatal(err)
	}
	if err := execFormattedConn(ctx, root, "CREATE ROLE %I LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD %L", tn.Role, tn.Password); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := connectAs(t, admin, admin.Username, admin.Password)
		_, _ = c.Exec(context.Background(), "DROP ROLE IF EXISTS "+pgx.Identifier{tn.Role}.Sanitize())
	})
	conn := connectAs(t, admin, tn.Role, tn.Password)
	_, err := conn.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS hstore`)
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("got %v, want permission denied for a role to create an extension that is missing", err)
	}
	// Ensure creates the extensions, so the same role's statement then succeeds.
	if err := (PGAdmin{}).Ensure(ctx, admin, tn); err != nil {
		t.Fatal(err)
	}
	conn2 := connectAs(t, admin, tn.Role, tn.Password)
	if _, err := conn2.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS hstore`); err != nil {
		t.Fatalf("after Ensure the same statement fails: %v", err)
	}
}

// execFormattedConn has the server quote the arguments with format(), as the operator does.
func execFormattedConn(ctx context.Context, conn *pgx.Conn, template string, args ...string) error {
	vals := make([]any, len(args))
	for i, a := range args {
		vals[i] = a
	}
	placeholders := make([]string, len(args))
	for i := range args {
		placeholders[i] = "$" + strconv.Itoa(i+2) + "::text"
	}
	var stmt string
	if err := conn.QueryRow(ctx, "SELECT format($1::text, "+strings.Join(placeholders, ", ")+")", append([]any{template}, vals...)...).Scan(&stmt); err != nil {
		return err
	}
	_, err := conn.Exec(ctx, stmt)
	return err
}

// Every namespace is provisioned again after an upgrade, so many Ensure calls run at once
// against a database that has none of the extensions. Extensions are database-wide, and two
// CREATE EXTENSION IF NOT EXISTS racing fail on pg_extension_name_index unless they are serialized.
func TestEnsureForManyTenantsAtOnceSucceeds(t *testing.T) {
	admin := throwawayDatabase(t)
	const tenants = 8
	var tns []Tenant
	for i := 0; i < tenants; i++ {
		tns = append(tns, uniqueTenant(t, "race-"+strconv.Itoa(i)))
	}
	t.Cleanup(func() {
		for _, tn := range tns {
			dropTenant(t, admin, tn)
		}
	})
	errs := make(chan error, tenants)
	start := make(chan struct{})
	for _, tn := range tns {
		go func(tn Tenant) {
			<-start
			errs <- (PGAdmin{}).Ensure(context.Background(), admin, tn)
		}(tn)
	}
	close(start)
	for i := 0; i < tenants; i++ {
		if err := <-errs; err != nil {
			t.Errorf("a concurrent Ensure failed: %v", err)
		}
	}
}

// closedDatabase makes a database that nobody but its owner may connect to, as CloudNativePG 1.31 does, and returns the
// administrator's login to it.
func closedDatabase(t *testing.T) (Login, *pgx.Conn) {
	t.Helper()
	admin := adminLogin(t)
	conn := connectAs(t, admin, admin.Username, admin.Password)
	closed := admin
	closed.Endpoint.Database = "closed_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	db := pgx.Identifier{closed.Endpoint.Database}.Sanitize()
	for _, stmt := range []string{"CREATE DATABASE " + db, "REVOKE CONNECT ON DATABASE " + db + " FROM PUBLIC"} {
		if _, err := conn.Exec(context.Background(), stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	t.Cleanup(func() { _, _ = conn.Exec(context.Background(), "DROP DATABASE "+db+" WITH (FORCE)") })
	return closed, conn
}

// A role connects to a database closed to the public by a grant of its own, which leaves nothing that keeps the role
// from being dropped.
func TestARoleConnectsToADatabaseThatIsClosedToThePublic(t *testing.T) {
	closed, _ := closedDatabase(t)
	ctx := context.Background()
	tn := uniqueTenant(t, "closed")
	if err := (PGAdmin{}).Ensure(ctx, closed, tn); err != nil {
		t.Fatal(err)
	}
	if err := connectAs(t, closed, tn.Role, tn.Password).Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := (PGAdmin{}).Drop(ctx, closed, tn); err != nil {
		t.Errorf("the grant keeps the role from being dropped: %v", err)
	}
}

// PostgreSQL only warns about a grant the administrator may not make: provisioning reports it, so it is tried again.
func TestAnAdministratorWhoCannotOpenTheDatabaseIsReported(t *testing.T) {
	closed, conn := closedDatabase(t)
	ctx := context.Background()
	guest := uniqueTenant(t, "guest")
	role := pgx.Identifier{guest.Role}.Sanitize()
	if _, err := conn.Exec(ctx, "CREATE ROLE "+role+" LOGIN PASSWORD '"+guest.Password+"'"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = conn.Exec(ctx, "DROP ROLE "+role) })
	if _, err := conn.Exec(ctx, "GRANT CONNECT ON DATABASE "+pgx.Identifier{closed.Endpoint.Database}.Sanitize()+" TO "+role); err != nil {
		t.Fatal(err)
	}
	tx, err := connectAs(t, closed, guest.Role, guest.Password).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = letConnect(ctx, tx, "pg_monitor"); err == nil {
		t.Error("a grant that did nothing passed for one that did")
	}
}
