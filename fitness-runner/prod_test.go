package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"

	"github.com/kubemoot/kubemoot/fitness-runner/internal/prodbus"
)

const (
	crewAlpha     = "alpha"
	inventedNode3 = "node3"
)

var alphaFitness = mesh.Identity{Namespace: "team", Crew: crewAlpha}

// asFitnessJob points the process at the credential and reply prefix the operator mounts into the
// fitness Job of crew alpha.
func asFitnessJob(t *testing.T, pb *prodbus.ProdBus) {
	t.Helper()
	t.Setenv(natsconn.EnvCredsFile, pb.Creds["team/alpha/fitness"])
	t.Setenv(natsconn.EnvInboxPrefix, alphaFitness.InboxPrefix(mesh.ComponentFitness))
}

func TestTheFitnessJobDoesItsWorkUnderItsProductionProfile(t *testing.T) {
	pb := prodbus.StartProdBus(t)
	// The agent's tool call lands in the crew's workspace, written as the sidecar does.
	sc := pb.Connect(t, "team/alpha/scout/sidecar", "_INBOX.alpha.scout.sidecar")
	js, err := sc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	ws, err := js.ObjectStore("kubemoot_workspace_alpha")
	if err != nil {
		t.Fatal(err)
	}
	meta := &nats.ObjectMeta{Name: "team/alpha/t1/k8s-nodes/001-resources_list",
		Headers: nats.Header{"gen_ai.operation.name": []string{"execute_tool"}}}
	if _, err = ws.Put(meta, strings.NewReader(nodeBody)); err != nil {
		t.Fatal(err)
	}
	asFitnessJob(t, pb)

	// Reading the crew's workspace: the evidence check.
	ev := captureEvidence(pb.URL, "team", crewAlpha, &RunOutcome{ThreadID: "t1", Question: "which node ran out of disk?",
		Events: []SignalEvent{
			{Type: evFinding, Agent: "k8s-nodes", Content: "[CALL key=k8s-nodes/001-resources_list tool=resources_list]"},
			{Type: "synthesis", Content: "Triggered by **" + inventedNode3 + "** running out of disk."},
			{Type: evDone},
		}})
	if !ev.Captured || ev.Calls != 1 || !slices.Equal(ev.InventedNames, []string{inventedNode3}) {
		t.Errorf("evidence = %+v; violations %v", ev, pb.Violations())
	}

	// Writing the transcript into the crew's fitness artifacts bucket.
	if err = putObject(pb.URL, "kubemoot_fitness_artifacts_alpha", "team/suite/run/s0-i0.json", []byte(`{}`)); err != nil {
		t.Errorf("the transcript write: %v; violations %v", err, pb.Violations())
	}
}

func TestTheFitnessJobCannotWriteAnotherCrewsBucketOrCreateOne(t *testing.T) {
	pb := prodbus.StartProdBus(t)
	asFitnessJob(t, pb)
	first, attempts := bucketFirstWait, bucketAttempts
	bucketFirstWait, bucketAttempts = 1, 1
	t.Cleanup(func() { bucketFirstWait, bucketAttempts = first, attempts })
	if err := putObject(pb.URL, "kubemoot_fitness_artifacts_bravo", "k", []byte(`{}`)); err == nil {
		t.Error("the fitness Job of crew alpha wrote into crew bravo's bucket")
	}
	if err := putObject(pb.URL, "kubemoot_fitness_artifacts_newcrew", "k", []byte(`{}`)); err == nil {
		t.Error("the fitness Job created a bucket")
	}
}
