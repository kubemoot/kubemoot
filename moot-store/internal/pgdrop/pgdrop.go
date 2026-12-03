// Package pgdrop deletes a Moot's own database on a shared PostgreSQL server. A Moot's data is deleted
// with the Moot: a database inside the Moot's namespace goes with the namespace, but a Moot whose store
// is a database of its own on a shared server leaves that database behind unless it is dropped
// explicitly. The operator does not deploy a PostgreSQL backend yet (the store backend is NATS), so
// nothing calls Drop today; the statement and the drop are here, tested, for the backend that does.
package pgdrop

import (
	"context"
	"fmt"
	"regexp"

	"github.com/jackc/pgx/v5"
)

// databaseName is a database a Moot may own: lower case letters, digits and underscores, starting with a letter.
var databaseName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// serverDatabases are the databases every server has, which no Moot owns and no drop may touch.
var serverDatabases = map[string]bool{"postgres": true, "template0": true, "template1": true}

// Statement is the DROP DATABASE statement for a Moot's database. FORCE ends the connections the store's
// own pool still holds (PostgreSQL 13 and later), so the drop does not wait on a pod that is going away.
// A name that is not a database a Moot may own, or is one the server itself needs, is refused.
func Statement(name string) (string, error) {
	if !databaseName.MatchString(name) {
		return "", fmt.Errorf("%q is not a database name a Moot owns "+
			"(lower case letters, digits and underscores, starting with a letter)", name)
	}
	if serverDatabases[name] {
		return "", fmt.Errorf("%q is a database of the server itself, never a Moot's", name)
	}
	return "DROP DATABASE IF EXISTS " + pgx.Identifier{name}.Sanitize() + " WITH (FORCE)", nil
}

// Drop drops the Moot's database through a connection to the maintenance database named by adminDSN.
// A database that is already gone is not an error.
func Drop(ctx context.Context, adminDSN, name string) error {
	stmt, err := Statement(name)
	if err != nil {
		return err
	}
	conn, err := pgx.Connect(ctx, adminDSN)
	if err != nil {
		return fmt.Errorf("connect to the maintenance database: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, stmt); err != nil {
		return fmt.Errorf("drop database %s: %w", name, err)
	}
	return nil
}
