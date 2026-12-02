// Package pgstore implements the Moot store contract on PostgreSQL with
// pgvector. Queries are plain SQL in queries.sql, compiled by sqlc into typed
// Go (package db); the schema is versioned by golang-migrate. It is built and
// tested in 0.98 and not deployed: 0.99 wires it with its operator.
//
// The embedding dimension is pinned per Moot when the store first opens. The
// schema holds an unconstrained vector column; pinDimension adds a check on the
// pinned dimension and an HNSW index over it. A model change is therefore a
// re-embedding migration, never a silent reconfiguration.
package pgstore

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/puddle/v2"
	pgxvec "github.com/pgvector/pgvector-go/pgx"

	"github.com/kubemoot/kubemoot/moot-store/internal/pgstore/db"
	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// Store is the PostgreSQL implementation.
type Store struct {
	cfg  store.Config
	pool *pgxpool.Pool
	q    *db.Queries
}

// New migrates the database, opens the pool and pins the embedding dimension.
func New(ctx context.Context, dsn string, cfg store.Config) (*Store, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := Migrate(dsn); err != nil {
		return nil, err
	}
	pc, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	pc.AfterConnect = func(ctx context.Context, c *pgx.Conn) error { return pgxvec.RegisterTypes(ctx, c) }
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, wrap(err)
	}
	s := &Store{cfg: cfg.WithDefaults(), pool: pool, q: db.New(pool)}
	if err := s.pinDimension(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

// The DDL of the pinned dimension, formatted with the validated integer.
const (
	ddlDimensionCheck = "ALTER TABLE facts ADD CONSTRAINT facts_embedding_dim " +
		"CHECK (embedding IS NULL OR vector_dims(embedding) = %d)"
	ddlVectorIndex = "CREATE INDEX facts_embedding ON facts USING hnsw ((embedding::vector(%d)) vector_cosine_ops)"
)

// pinDimension writes the Moot's dimension on first open and refuses another
// value afterwards. A transaction-scoped advisory lock serializes two replicas
// opening an empty database at once.
func (s *Store) pinDimension(ctx context.Context) error {
	return wrap(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('moot-store-dimension'))"); err != nil {
			return err
		}
		var pinned string
		err := tx.QueryRow(ctx, "SELECT value FROM moot_meta WHERE key = 'vector_dim'").Scan(&pinned)
		if err == nil {
			if pinned != strconv.Itoa(s.cfg.VectorDim) {
				return store.ErrDimensionPinned
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		n := s.cfg.VectorDim // an integer, validated: safe to format into DDL
		for _, ddl := range []string{
			fmt.Sprintf(ddlDimensionCheck, n),
			fmt.Sprintf(ddlVectorIndex, n),
		} {
			if _, err := tx.Exec(ctx, ddl); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, "INSERT INTO moot_meta (key, value) VALUES ('vector_dim', $1)", strconv.Itoa(n))
		return err
	}))
}

// Capabilities declares vector recall.
func (s *Store) Capabilities() store.Capabilities {
	return store.Capabilities{SemanticRecall: true, VectorDim: s.cfg.VectorDim, People: s.cfg.People}
}

// Close closes the pool.
func (s *Store) Close() error { s.pool.Close(); return nil }

func (s *Store) now() time.Time { return s.cfg.Clock() }

func wrap(err error) error {
	if err == nil || errors.Is(err, store.ErrDimensionPinned) {
		return err
	}
	var ne net.Error
	var ce *pgconn.ConnectError
	if errors.Is(err, puddle.ErrClosedPool) || errors.As(err, &ne) || errors.As(err, &ce) ||
		errors.Is(err, context.DeadlineExceeded) {
		return errors.Join(store.ErrUnavailable, err)
	}
	return err
}

func (s *Store) tx(ctx context.Context, fn func(q *db.Queries) error) error {
	return wrap(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return fn(s.q.WithTx(tx)) }))
}

// serializationFailure is PostgreSQL's SQLSTATE for a transaction that lost a race.
const serializationFailure = "40001"

// maxSerializableAttempts bounds the retries of a serializable transaction.
const maxSerializableAttempts = 5

// serializable runs fn in a serializable transaction and runs it again when it
// loses a race. Promotion and erasure read what they are about to delete (a fact's
// sources, a crew's facts), so a write that commits in between would be deleted
// with them under READ COMMITTED; serializable turns that into a retry.
func (s *Store) serializable(ctx context.Context, fn func(q *db.Queries) error) error {
	var err error
	for i := 0; i < maxSerializableAttempts; i++ {
		err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.Serializable},
			func(tx pgx.Tx) error { return fn(s.q.WithTx(tx)) })
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != serializationFailure {
			return wrap(err)
		}
	}
	return wrap(err)
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// Ping reports whether the database answers. It is the readiness check, not
// part of the data contract.
func (s *Store) Ping(ctx context.Context) error { return wrap(s.pool.Ping(ctx)) }
