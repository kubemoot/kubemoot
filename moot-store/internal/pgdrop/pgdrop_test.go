package pgdrop_test

import (
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/moot-store/internal/pgdrop"
)

func TestStatementQuotesTheNameAndForcesTheDrop(t *testing.T) {
	got, err := pgdrop.Statement("moot_pilot")
	if err != nil {
		t.Fatal(err)
	}
	if got != `DROP DATABASE IF EXISTS "moot_pilot" WITH (FORCE)` {
		t.Errorf("statement = %q", got)
	}
}

func TestStatementRefusesANameThatIsNotAMootsDatabase(t *testing.T) {
	for _, name := range []string{
		"", "Pilot", "1pilot", "pilot-x", "pilot;drop database x", `pilot"`, "pilot x",
		strings.Repeat("a", 64), "postgres", "template0", "template1",
	} {
		if got, err := pgdrop.Statement(name); err == nil {
			t.Errorf("%q gave %q: an unsafe or server-owned name must be refused", name, got)
		}
	}
	if _, err := pgdrop.Statement(strings.Repeat("a", 63)); err != nil {
		t.Errorf("the longest name PostgreSQL accepts: %v", err)
	}
}
