package pgstore_test

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	tcpg "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/kubemoot/kubemoot/moot-store/conformance"
	"github.com/kubemoot/kubemoot/moot-store/internal/apitest"
	"github.com/kubemoot/kubemoot/moot-store/internal/pgdrop"
	"github.com/kubemoot/kubemoot/moot-store/internal/pgstore"
	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/moot-store/internal/store/contract"
)

// pgvectorImage (PostgreSQL 17 with pgvector) is pinned by digest: the medium tier runs the same bytes everywhere.
const pgvectorImage = "pgvector/pgvector@sha256:b513c48566e4777cd3370451400000c78eda6a08131d68f4c31d4a76f27bd8fd"

var (
	admin string // DSN of the maintenance database
	seq   atomic.Int64
)

// testURLEnv names a pgvector-enabled PostgreSQL server (a CI service container) to use
// instead of starting one with testcontainers. The user must be allowed to create databases.
const testURLEnv = "MOOT_STORE_TEST_PG_URL"

// TestMain skips the whole package under -short: these tests are the medium tier, run in
// the staging workflow. They start a PostgreSQL container, or use the server in testURLEnv.
func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		fmt.Println("medium tier: skipped under -short")
		return
	}
	ctx := context.Background()
	stop := startPostgres(ctx)
	// Migrate once into a template database; each test clones it.
	exec(ctx, "DROP DATABASE IF EXISTS tmpl")
	exec(ctx, "CREATE DATABASE tmpl")
	if err := pgstore.Migrate(withDB("tmpl")); err != nil {
		panic(err)
	}
	code := m.Run()
	stop()
	os.Exit(code)
}

func startPostgres(ctx context.Context) (stop func()) {
	if url := os.Getenv(testURLEnv); url != "" {
		admin = url
		return func() {}
	}
	c, err := tcpg.Run(ctx, pgvectorImage, tcpg.WithDatabase("postgres"), tcpg.WithUsername("moot"),
		tcpg.WithPassword("moot"),
		tcpg.BasicWaitStrategies())
	if err != nil {
		fmt.Println("postgres container (or set "+testURLEnv+"):", err)
		os.Exit(1)
	}
	if admin, err = c.ConnectionString(ctx, "sslmode=disable"); err != nil {
		panic(err)
	}
	return func() { _ = testcontainers.TerminateContainer(c) }
}

func exec(ctx context.Context, sql string) {
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		panic(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, sql); err != nil {
		panic(err)
	}
}

func withDB(name string) string {
	cfg, err := pgx.ParseConfig(admin)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable", cfg.User, cfg.Password, cfg.Host, cfg.Port, name)
}

func freshDB() string {
	name := fmt.Sprintf("t%d", seq.Add(1))
	exec(context.Background(), "CREATE DATABASE "+name+" TEMPLATE tmpl")
	return withDB(name)
}

// TestContract runs the one contract suite against the PostgreSQL store.
func TestContract(t *testing.T) {
	contract.Run(t, func(t *testing.T, cfg store.Config) store.Store {
		s, err := pgstore.New(context.Background(), freshDB(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}

func TestDimensionIsPinned(t *testing.T) {
	dsn := freshDB()
	contract.RunPinned(t, func(cfg store.Config) (store.Store, error) {
		return pgstore.New(context.Background(), dsn, cfg)
	})
}

func TestPeopleTurnedOffIsEnforcedBySweep(t *testing.T) {
	dsn := freshDB()
	contract.RunPeopleTurnedOff(t, func(cfg store.Config) (store.Store, error) {
		return pgstore.New(context.Background(), dsn, cfg)
	})
}

func TestAuditIsAppendOnlyInTheDatabase(t *testing.T) {
	conn, err := pgx.Connect(context.Background(), freshDB())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(context.Background(),
		"INSERT INTO audit (at, principal_hash, action, objects) VALUES (now(), '', 'x', '{}')"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(context.Background(), "DELETE FROM audit"); err == nil {
		t.Fatal("audit rows must not be deletable")
	}
	if _, err := conn.Exec(context.Background(), "UPDATE audit SET action = 'y'"); err == nil {
		t.Fatal("audit rows must not be updatable")
	}
}

// TestNoRawPrincipalIsStored reads every text column the store wrote.
func TestNoRawPrincipalIsStored(t *testing.T) {
	ctx := context.Background()
	dsn := freshDB()
	cfg := store.Config{People: true, HashKey: []byte("extra-test-key-0123456789"), VectorDim: 3}
	s, err := pgstore.New(ctx, dsn, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	const principal = "oidc|https://dex.example|subject-4711"
	writeThroughEveryPath(t, s, principal)
	all := allRows(t, dsn)
	if len(all) == 0 {
		t.Fatal("no rows read, so the test proves nothing")
	}
	for _, r := range all {
		for _, raw := range []string{principal, "subject-4711", "dex.example"} {
			if strings.Contains(r, raw) {
				t.Fatalf("a row holds %q: %s", raw, r)
			}
		}
	}
}

func writeThroughEveryPath(t *testing.T, s *pgstore.Store, principal string) {
	t.Helper()
	ctx := context.Background()
	if _, err := s.Claim(ctx, "conv-1", principal, "a title"); err != nil {
		t.Fatal(err)
	}
	f := store.Fact{ID: "f", Text: "the registry mirror is slow", Source: store.Source{ConversationID: "conv-1", Principal: principal}}
	for _, ref := range []store.ScopeRef{{Scope: store.ScopeMoot}, {Scope: store.ScopePerson, Ref: principal}} {
		if _, err := s.Write(ctx, ref, f); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AppendAudit(ctx, store.AuditEntry{Principal: principal, Action: "ask", Objects: []string{"conv-1"}}); err != nil {
		t.Fatal(err)
	}
}

// allRows returns every row of every table the store writes, as JSON text.
func allRows(t *testing.T, dsn string) []string {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	tables := []string{"conversations", "turns", "facts", "fact_sources", "audit"}
	selects := make([]string, len(tables))
	for i, table := range tables {
		selects[i] = "SELECT row_to_json(t)::text FROM " + table + " t"
	}
	rows, err := conn.Query(ctx, strings.Join(selects, " UNION ALL "))
	if err != nil {
		t.Fatal(err)
	}
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// TestForgottenRecordsAreContentFree reads every row of the forgotten table the store wrote.
func TestForgottenRecordsAreContentFree(t *testing.T) {
	var dsn string
	contract.RunForgottenIsContentFree(t, func(t *testing.T, cfg store.Config) store.Store {
		dsn = freshDB()
		s, err := pgstore.New(context.Background(), dsn, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}, func(store.Store) []string { return forgottenRows(t, dsn) })
}

func forgottenRows(t *testing.T, dsn string) []string {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	rows, err := conn.Query(ctx, "SELECT row_to_json(t)::text FROM forgotten t")
	if err != nil {
		t.Fatal(err)
	}
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func TestARotatedHashKeyUnmatchesTheForgottenRecords(t *testing.T) {
	dsn := freshDB()
	contract.RunForgottenKeyRotation(t, func(cfg store.Config) (store.Store, error) {
		return pgstore.New(context.Background(), dsn, cfg)
	})
}

// TestADeletedMootsDatabaseIsDropped drops a Moot's own database on the shared server, with a pool still
// connected to it, and checks that it is gone and that dropping it again is not an error.
func TestADeletedMootsDatabaseIsDropped(t *testing.T) {
	dsn := freshDB()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	s, err := pgstore.New(context.Background(), dsn, store.Config{People: true, HashKey: []byte("drop-test-key-0123456789"), VectorDim: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := pgdrop.Drop(context.Background(), admin, cfg.Database); err != nil {
		t.Fatal(err)
	}
	if conn, err := pgx.Connect(context.Background(), dsn); err == nil {
		_ = conn.Close(context.Background())
		t.Fatal("the Moot's database still accepts connections after its drop")
	}
	if err := pgdrop.Drop(context.Background(), admin, cfg.Database); err != nil {
		t.Errorf("a second drop: %v", err)
	}
}

// TestAPIConformance holds the PostgreSQL backend, served by the real handler, to the Moot store API
// conformance suite: the same checks the NATS backend passes in the short tier.
func TestAPIConformance(t *testing.T) {
	s, err := pgstore.New(context.Background(), freshDB(), apitest.StoreConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	conformance.Run(t, apitest.Serve(t, s).Config)
}
