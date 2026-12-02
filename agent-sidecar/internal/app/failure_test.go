package app

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"
)

func minimal() mesh.Contract {
	return mesh.Contract{ContractVersion: mesh.ContractVersion,
		Identity: mesh.Identity{Namespace: "n", Crew: "c", Agent: "a"}, Bus: mesh.Bus{NATSURL: "nats://x:4222"},
		Turn:   mesh.Turn{URL: "http://127.0.0.1:9000", Concurrency: 1, DeadlineSeconds: 5},
		Models: mesh.Models{Aliases: map[string]mesh.Alias{mesh.DefaultAlias: {Candidates: []string{"m"}}}}}
}

func TestBusOptionsCarryTheInboxPrefixOfTheEnvironment(t *testing.T) {
	t.Setenv(natsconn.EnvInboxPrefix, "")
	bare, err := busOptions("nats://x:4222")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(natsconn.EnvInboxPrefix, "_INBOX.pilot.scout.sidecar")
	with, err := busOptions("nats://x:4222")
	if err != nil || len(with) != len(bare)+1 {
		t.Errorf("the prefix is one more option: %d vs %d, %v", len(with), len(bare), err)
	}
	t.Setenv(natsconn.EnvCredsFile, filepath.Join(t.TempDir(), "missing"))
	if _, err := busOptions("nats://x:4222"); err == nil {
		t.Error("a creds file that cannot be read fails at startup")
	}
}

func TestFirst(t *testing.T) {
	if first(nil) != "" || first([]string{"a", "b"}) != "a" {
		t.Error("first returns the first element, or nothing")
	}
}

func TestFailureClosesFailedOnceAndTakesThePodOutOfRotation(t *testing.T) {
	a := New(minimal(), Options{})
	a.natsUp.Store(true)
	a.harnessUp.Store(true)
	a.fatal(context.DeadlineExceeded)
	a.fatal(context.Canceled)
	select {
	case <-a.Failed():
	case <-time.After(time.Second):
		t.Fatal("Failed must be closed")
	}
	if a.Ready() {
		t.Error("a failed sidecar is not ready")
	}
	if a.Err() != context.DeadlineExceeded {
		t.Errorf("the first failure is the one kept: %v", a.Err())
	}
}
