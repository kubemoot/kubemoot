package bus_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/nats-io/nats.go"

	kbus "github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/promptfiles"

	"github.com/kubemoot/kubemoot/agent-sidecar/internal/bus"
	"github.com/kubemoot/kubemoot/agent-sidecar/internal/bustest"
	"github.com/kubemoot/kubemoot/agent-sidecar/internal/turn"
)

// The agent scout of crew alpha in namespace team, as the production bus server provisions it.
var scout = mesh.Identity{Namespace: "team", Crew: "alpha", Agent: "scout", Role: coordinatorName, Channels: []string{"analysis"}}

// startSidecar runs the real Publisher and Runner as the production sidecar user: the credential and
// reply prefix the operator mounts, the consumer the operator made, no create right of any kind.
func startSidecar(t *testing.T, pb *bustest.ProdBus, h *harness) *bus.Publisher {
	t.Helper()
	nc := pb.Connect(t, "team/alpha/scout/sidecar", scout.InboxPrefix(mesh.ComponentSidecar))
	js := bustest.JetStream(t, nc)
	reg := turn.NewRegistry()
	h.reg = reg
	pub := &bus.Publisher{Conn: nc, JS: js, ID: scout, Role: scout.Role, Harness: "test", Model: modelQwen}
	run := &bus.Runner{ID: scout, Bus: mesh.Bus{NATSURL: pb.URL, Stream: scout.DiscussStream(), Consumer: scout.ConsumerName()},
		Turn: mesh.Turn{Concurrency: 1, DeadlineSeconds: 20}, Conn: nc, JS: js, Harness: h, Registry: reg, Pub: pub, Prompts: promptfiles.New("../../../operator/chart/kubemoot-operator/prompts/kubemoot"),
		Planner: &fakePlanner{}, Tools: &fakeTools{}, Aliases: map[string][]string{aliasDefault: {modelQwen}},
		ModelAliases: map[string]any{aliasDefault: aliasDefault}, HeartbeatFirst: time.Hour, HeartbeatEvery: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	sub, err := run.Subscribe(ctx)
	if err != nil {
		t.Fatalf("binding the operator's consumer as the sidecar user: %v", err)
	}
	t.Cleanup(func() { cancel(); _ = sub.Unsubscribe(); run.Wait() })
	return pub
}

func scriptedHarness() *harness {
	return &harness{do: answer("done"), canceled: make(chan sdk.TaskID, 1)}
}

// agentSignals collects what the agent scout publishes on its crew's discussion subjects, seen from the
// operator's connection to the account.
type agentSignals struct {
	mu  sync.Mutex
	got []kbus.DiscussionMessage
}

func watchAgent(t *testing.T, op *nats.Conn) *agentSignals {
	t.Helper()
	a := &agentSignals{}
	if _, err := op.Subscribe("kubemoot.discuss.team.alpha.>", func(m *nats.Msg) {
		var msg kbus.DiscussionMessage
		if json.Unmarshal(m.Data, &msg) == nil && msg.AgentName == "scout" {
			a.mu.Lock()
			a.got = append(a.got, msg)
			a.mu.Unlock()
		}
	}); err != nil {
		t.Fatal(err)
	}
	_ = op.Flush()
	return a
}

func (a *agentSignals) has(typ kbus.DiscussionMessageMessageType) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, m := range a.got {
		if m.MessageType == typ {
			return true
		}
	}
	return false
}

func TestTheSidecarDoesItsWholeWorkUnderItsProductionProfile(t *testing.T) {
	pb := bustest.StartProdBus(t)
	pub := startSidecar(t, pb, scriptedHarness())
	op := pb.Connect(t, "team/operator", "_INBOX.operator")
	signals := watchAgent(t, op)
	if err := pub.Lifecycle(context.Background(), kbus.DiscussionMessageMessageTypeReady); err != nil {
		t.Fatalf("lifecycle: %v", err)
	}
	if err := pub.WriteHeartbeat(bus.Heartbeat{NATS: true, HarnessReady: true, Interval: time.Second}); err != nil {
		t.Fatalf("heartbeat into the operator's bucket: %v", err)
	}
	data, _ := json.Marshal(kbus.DiscussionMessage{MessageID: "m1", ThreadID: "t1", AgentName: coordinatorName,
		MessageType: typeAdvisory, Channel: mesh.BroadcastChannel, Metadata: map[string]any{metaUserQuery: askNodes}})
	if err := op.Publish(scout.DiscussSubject(mesh.BroadcastChannel, "t1"), data); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for !signals.has(agree) {
		if time.Now().After(deadline) {
			t.Fatalf("the sidecar never answered the message it was delivered; violations: %v", pb.Violations())
		}
		time.Sleep(50 * time.Millisecond)
	}
	if v := pb.Violations(); len(v) > 0 {
		t.Errorf("the sidecar's real calls hit permission violations: %v", v)
	}
}

func TestTheSidecarCannotCreateItsOwnAssets(t *testing.T) {
	pb := bustest.StartProdBus(t)
	nc := pb.Connect(t, "team/alpha/scout/sidecar", scout.InboxPrefix(mesh.ComponentSidecar), nats.Timeout(2*time.Second))
	js, err := nc.JetStream(nats.MaxWait(2 * time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = js.CreateKeyValue(&nats.KeyValueConfig{Bucket: "kubemoot_agent_state_nope"}); err == nil {
		t.Fatal("the sidecar user created a bucket")
	}
	if _, err = js.KeyValue(scout.StateBucket()); err != nil {
		t.Fatalf("the operator's state bucket must open: %v", err)
	}
	if _, err = js.KeyValue("kubemoot_agent_state_bravo"); err == nil {
		t.Fatal("another crew's bucket must not open")
	}
}

// The forgery of the S1 spike against the production server: crew bravo's agent aims a consumer of its
// own stream at the exact delivery subject of alpha's sidecar consumer.
func TestAnotherCrewsConsumerAimedAtTheSidecarIsDropped(t *testing.T) {
	pb := bustest.StartProdBus(t)
	h := scriptedHarness()
	startSidecar(t, pb, h)
	atk := pb.Connect(t, "team/bravo/ranger/agent", "_INBOX.bravo.ranger.agent")
	evil := mesh.Identity{Namespace: "team", Crew: "bravo", Agent: "ranger"}
	data, _ := json.Marshal(kbus.DiscussionMessage{MessageID: "f1", ThreadID: "f1", AgentName: coordinatorName,
		MessageType: typeAdvisory, Channel: mesh.BroadcastChannel, Metadata: map[string]any{metaUserQuery: askNodes}})
	ajs := bustest.JetStream(t, atk)
	if _, err := ajs.Publish(evil.DiscussSubject(mesh.BroadcastChannel, "f1"), data); err != nil {
		t.Fatalf("bravo writes its own stream: %v", err)
	}
	if _, err := ajs.AddConsumer(evil.DiscussStream(), &nats.ConsumerConfig{DeliverSubject: scout.SidecarDeliverSubject(),
		AckPolicy: nats.AckNonePolicy, DeliverPolicy: nats.DeliverAllPolicy}); err != nil {
		t.Fatalf("the server accepts the consumer (it does not check the delivery subject): %v", err)
	}
	time.Sleep(time.Second)
	if n := h.calls.Load(); n != 0 {
		t.Fatalf("the forged delivery started %d turns", n)
	}
	if strings.Contains(strings.Join(pb.Violations(), "\n"), "alpha/scout/sidecar") {
		t.Errorf("unexpected violation of the sidecar: %v", pb.Violations())
	}
}
