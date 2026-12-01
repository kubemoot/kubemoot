package pgstore_test

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	tcpg "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/kubemoot/kubemoot/spikes/s2-store-contract/pgstore"
	"github.com/kubemoot/kubemoot/spikes/s2-store-contract/store"
	"github.com/kubemoot/kubemoot/spikes/s2-store-contract/store/contract"
)

const image = "pgvector/pgvector:pg17"

var (
	admin string // DSN of the maintenance database
	base  string // DSN prefix, without a database name
	seq   atomic.Int64
)

func TestMain(m *testing.M) {
	ctx := context.Background()
	start := time.Now()
	c, err := tcpg.Run(ctx, image, tcpg.WithDatabase("postgres"), tcpg.WithUsername("moot"), tcpg.WithPassword("moot"), tcpg.BasicWaitStrategies())
	if err != nil {
		fmt.Println("postgres container:", err)
		os.Exit(1)
	}
	admin, err = c.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		panic(err)
	}
	fmt.Printf("container ready in %s\n", time.Since(start).Round(time.Millisecond))
	// Migrate once into a template database; each test clones it.
	exec(ctx, "CREATE DATABASE tmpl")
	if err := pgstore.Migrate(withDB("tmpl")); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = testcontainers.TerminateContainer(c)
	os.Exit(code)
}

func exec(ctx context.Context, sql string) {
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		panic(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, sql); err != nil {
		panic(err)
	}
}

func withDB(name string) string {
	cfg, _ := pgx.ParseConfig(admin)
	return fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable", cfg.User, cfg.Password, cfg.Host, cfg.Port, name)
}

func TestContract(t *testing.T) {
	contract.Run(t, func(t *testing.T, cfg store.Config) store.Store {
		name := fmt.Sprintf("t%d", seq.Add(1))
		exec(context.Background(), "CREATE DATABASE "+name+" TEMPLATE tmpl")
		s, err := pgstore.New(context.Background(), withDB(name), cfg)
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}

func TestAuditIsAppendOnlyInTheDatabase(t *testing.T) {
	exec(context.Background(), "CREATE DATABASE audit_t TEMPLATE tmpl")
	conn, err := pgx.Connect(context.Background(), withDB("audit_t"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	_, _ = conn.Exec(context.Background(), "INSERT INTO audit (at, principal_hash, action, objects) VALUES (now(), '', 'x', '{}')")
	if _, err := conn.Exec(context.Background(), "DELETE FROM audit"); err == nil {
		t.Fatal("audit rows must not be deletable")
	}
	if _, err := conn.Exec(context.Background(), "UPDATE audit SET action = 'y'"); err == nil {
		t.Fatal("audit rows must not be updatable")
	}
}
