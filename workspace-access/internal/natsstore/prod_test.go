package natsstore_test

import (
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"

	"github.com/kubemoot/kubemoot/workspace-access/internal/artifact"
	"github.com/kubemoot/kubemoot/workspace-access/internal/materializer"
	"github.com/kubemoot/kubemoot/workspace-access/internal/natsstore"
	"github.com/kubemoot/kubemoot/workspace-access/internal/prodbus"
)

var (
	alpha     = mesh.Identity{Namespace: "team", Crew: "alpha"}
	bravo     = mesh.Identity{Namespace: "team", Crew: "bravo"}
	objectKey = "team/alpha/t1/scout/tool-1"
)

// putObject writes an object into a crew's workspace as that crew's sidecar user does.
func putObject(t *testing.T, pb *prodbus.ProdBus, key, crewKey, bucket, prefix, body string) {
	t.Helper()
	nc := pb.Connect(t, key, prefix)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	obs, err := js.ObjectStore(ctx, bucket)
	if err != nil {
		t.Fatalf("opening %s as %s: %v", bucket, key, err)
	}
	if _, err = obs.PutBytes(ctx, crewKey, []byte(body)); err != nil {
		t.Fatalf("putting %s: %v", crewKey, err)
	}
}

// asWorkspaceRead points the process at the credential and reply prefix the operator mounts into the
// workspace-access pod of crew alpha.
func asWorkspaceRead(t *testing.T, pb *prodbus.ProdBus) {
	t.Helper()
	t.Setenv(natsconn.EnvCredsFile, pb.Creds["team/alpha/workspace-read"])
	t.Setenv(natsconn.EnvInboxPrefix, alpha.InboxPrefix(mesh.ComponentWorkspace))
}

func TestTheWorkspaceReaderReadsItsOwnCrewsWorkspaceUnderItsProductionProfile(t *testing.T) {
	pb := prodbus.StartProdBus(t)
	putObject(t, pb, "team/alpha/scout/sidecar", objectKey, alpha.WorkspaceBucket(), "_INBOX.alpha.scout.sidecar", "alpha rows\n")
	putObject(t, pb, "team/bravo/ranger/sidecar", "team/bravo/t1/ranger/tool-1", bravo.WorkspaceBucket(), "_INBOX.bravo.ranger.sidecar", "bravo rows\n")
	asWorkspaceRead(t, pb)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	s := natsstore.Open(pb.URL, alpha.WorkspaceBucket())
	rc, err := s.Get(ctx, objectKey)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != "alpha rows\n" {
		t.Errorf("got %q", got)
	}
	meta, err := s.Describe(ctx, objectKey)
	if err != nil || meta.Size != uint64(len(got)) {
		t.Errorf("describe: %+v, %v", meta, err)
	}
	list, err := s.List(ctx, "team/alpha/")
	if err != nil || len(list) != 1 || list[0].Key != objectKey {
		t.Errorf("list: %+v, %v", list, err)
	}

	// Crew bravo's workspace is not readable: a denied call gets no answer.
	other := natsstore.Open(pb.URL, bravo.WorkspaceBucket())
	short, cancelShort := context.WithTimeout(ctx, 4*time.Second)
	defer cancelShort()
	if rc, err = other.Get(short, "team/bravo/t1/ranger/tool-1"); err == nil {
		_ = rc.Close()
		t.Fatal("the workspace reader of crew alpha read crew bravo's object")
	}
}

// followAsWorkspaceRead connects as the crew's workspace-read user and follows the crew's notices into
// base, with a second listener on the exact subject standing for any component that has one: a push
// consumer delivers only to a subject with an exact subscriber, a wildcard one does not count.
func followAsWorkspaceRead(t *testing.T, pb *prodbus.ProdBus, base string) {
	t.Helper()
	asWorkspaceRead(t, pb)
	nc, err := natsconn.ForURL(pb.URL).Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	m := &materializer.Materializer{Store: natsstore.Open(pb.URL, alpha.WorkspaceBucket()), BaseDir: base}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if _, err = m.Follow(ctx, nc, "kubemoot.artifacts.team.alpha.>"); err != nil {
		t.Fatalf("a crew's materializer subscribes to its crew's notices: %v", err)
	}
	if _, err = nc.Subscribe("kubemoot.artifacts.team.alpha.t1", func(*nats.Msg) {}); err != nil {
		t.Fatal(err)
	}
	if _, err = nc.Subscribe("kubemoot.artifacts.team.bravo.>", func(*nats.Msg) {}); err != nil {
		t.Log("subscribing to another crew's notices is refused asynchronously:", err)
	}
	_ = nc.Flush()
}

// aimBravoAtAlpha is the forgery: crew bravo's agent places a notice in its own stream and aims a
// consumer of that stream at the subject the materializer listens on. It returns once the server has
// delivered the message.
func aimBravoAtAlpha(t *testing.T, pb *prodbus.ProdBus, forgedKey string) {
	t.Helper()
	atk := pb.Connect(t, "team/bravo/ranger/agent", "_INBOX.bravo.ranger.agent")
	ajs, err := atk.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	notice, _ := artifact.Marshal(artifact.Reference{Key: forgedKey})
	if _, err = ajs.Publish(bravo.DiscussSubject("general", "t1"), []byte(notice)); err != nil {
		t.Fatal(err)
	}
	ci, err := ajs.AddConsumer(bravo.DiscussStream(), &nats.ConsumerConfig{DeliverSubject: "kubemoot.artifacts.team.alpha.t1",
		AckPolicy: nats.AckNonePolicy, DeliverPolicy: nats.DeliverAllPolicy})
	if err != nil {
		t.Fatalf("the server accepts the consumer: %v", err)
	}
	for i := 0; ; i++ {
		info, err := ajs.ConsumerInfo(bravo.DiscussStream(), ci.Name)
		if err == nil && info.Delivered.Consumer >= 1 {
			return
		}
		if i > 200 {
			t.Fatalf("the forged message was never delivered: %v", err)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestTheMaterializerFollowsItsCrewsNoticesAndDropsAForgedOne(t *testing.T) {
	pb := prodbus.StartProdBus(t)
	const forgedKey = "team/alpha/t1/ranger/forged-1"
	putObject(t, pb, "team/alpha/scout/sidecar", objectKey, alpha.WorkspaceBucket(), "_INBOX.alpha.scout.sidecar", "alpha rows\n")
	putObject(t, pb, "team/alpha/scout/sidecar", forgedKey, alpha.WorkspaceBucket(), "_INBOX.alpha.scout.sidecar", "forged rows\n")
	base := t.TempDir()
	followAsWorkspaceRead(t, pb, base)
	aimBravoAtAlpha(t, pb, forgedKey)

	// The real notice, published by alpha's own sidecar, is the barrier.
	sc := pb.Connect(t, "team/alpha/scout/sidecar", "_INBOX.alpha.scout.sidecar")
	real, _ := artifact.Marshal(artifact.Reference{Key: objectKey})
	if err := sc.Publish(alpha.ArtifactSubject("t1"), []byte(real)); err != nil {
		t.Fatal(err)
	}
	waitForFile(t, base+"/"+objectKey, pb, "alpha rows\n")
	if _, err := os.ReadFile(base + "/" + forgedKey); err == nil {
		t.Fatal("the forged notice was materialized")
	}
}

func waitForFile(t *testing.T, path string, pb *prodbus.ProdBus, want string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if b, err := os.ReadFile(path); err == nil {
			if string(b) != want {
				t.Fatalf("materialized %q", b)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the real notice was never materialized; violations %v", pb.Violations())
		}
		time.Sleep(50 * time.Millisecond)
	}
}
