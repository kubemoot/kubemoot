package main

import (
	"errors"
	"testing"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/api"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

// Every Moot has a store and the operator tells its door where it is, so a door whose environment names
// none does not serve: there is no mode in which a door keeps no memory.
func TestADoorWithNoStoreInItsEnvironmentRefusesToServe(t *testing.T) {
	t.Setenv(mootstore.EnvURL, "")
	t.Setenv(mootstore.EnvNamespace, "")
	if err := withMemoryStore(api.NewHandler(nil, "team")); !errors.Is(err, errNoStoreEnv) {
		t.Fatalf("err = %v, want %v", err, errNoStoreEnv)
	}
}

func TestADoorTakesItsStoreFromTheEnvironment(t *testing.T) {
	t.Setenv(mootstore.EnvURL, "http://moot-store.team.svc:8080")
	t.Setenv(mootstore.EnvNamespace, "team")
	if err := withMemoryStore(api.NewHandler(nil, "team")); err != nil {
		t.Fatal(err)
	}
}
