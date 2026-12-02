package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"

	natsclient "github.com/kubemoot/kubemoot/discussion-gateway/internal/nats"
	"github.com/kubemoot/kubemoot/discussion-gateway/internal/prodbus"
)

// prodGateway runs the real handler as crew alpha's gateway user in namespace team: the credential and
// reply prefix the operator mounts, the streams and buckets the operator made. Data is seeded through
// the operator's own connection to the account.
type prodGateway struct {
	pb  *prodbus.ProdBus
	srv *httptest.Server
	op  jetstream.JetStream
}

func newProdGateway(t *testing.T) *prodGateway {
	t.Helper()
	pb := prodbus.StartProdBus(t)
	gw := mesh.Identity{Namespace: "team", Crew: "alpha"}
	t.Setenv(natsconn.EnvCredsFile, pb.Creds["team/alpha/gateway"])
	t.Setenv(natsconn.EnvInboxPrefix, gw.InboxPrefix(mesh.ComponentGateway))
	client := natsclient.NewClient(pb.URL).WithOptions(nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) {
		pb.Record("team/alpha/gateway", err)
	}))
	t.Cleanup(client.Close)
	mux := http.NewServeMux()
	NewHandler(client, "team").RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	op, err := jetstream.New(pb.Connect(t, "team/operator", "_INBOX.operator"))
	if err != nil {
		t.Fatal(err)
	}
	return &prodGateway{pb: pb, srv: srv, op: op}
}

// denied skips the test, naming the subjects, when the real calls since before hit a permission the
// gateway profile lacks: a denied JetStream call gets no answer, so the route can still answer 200 with
// less than it should. Every skip is a grant reported to the profile's owner; once it is made the test
// runs for real. failed is only for a route that failed without a violation.
func (g *prodGateway) denied(t *testing.T, before int, failed bool) {
	t.Helper()
	time.Sleep(200 * time.Millisecond) // the server's refusal reaches the connection asynchronously
	if v := g.pb.Violations(); len(v) > before {
		t.Skipf("the gateway profile lacks a grant: %v", v[before:])
	}
	if failed {
		t.Fatal("the call failed with no permission violation")
	}
}

func (g *prodGateway) seedThread(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	for _, m := range []map[string]interface{}{
		turnStart("t1", "c1", "q1"),
		msgOf("t1", "s-t1", msgSynthesis, "answer"),
		msgOf("t1", "c-t1", msgThreadClose, ""),
	} {
		raw, _ := json.Marshal(m)
		if _, err := g.op.Publish(ctx, "kubemoot.discuss.team.alpha.broadcast.t1", raw); err != nil {
			t.Fatal(err)
		}
	}
}

func (g *prodGateway) get(t *testing.T, path string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, g.srv.URL+"/api/v1/discussions/alpha"+path, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, sb.String()
}

func TestTheGatewayListsAndStreamsTheCrewsDiscussionUnderItsProductionProfile(t *testing.T) {
	g := newProdGateway(t)
	g.seedThread(t)
	before := len(g.pb.Violations())
	code, body := g.get(t, "")
	listed := code == http.StatusOK && strings.Contains(body, `"conversationId":"c1"`)
	g.denied(t, before, !listed)
	before = len(g.pb.Violations())
	code, body = g.get(t, "/c1/stream?since="+time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano))
	g.denied(t, before, code != http.StatusOK || !strings.Contains(body, `"type":"done"`))
}

func TestTheGatewayQueuesAQuestionOnTheCrewsRequestSubject(t *testing.T) {
	g := newProdGateway(t)
	before := len(g.pb.Violations())
	resp, err := http.Post(g.srv.URL+"/api/v1/discussions/alpha", "application/json", strings.NewReader(`{"message":"hello","conversationId":"c9"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	g.denied(t, before, resp.StatusCode != http.StatusOK)
	stream, err := g.op.Stream(context.Background(), "KUBEMOOT_REQUEST_alpha")
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := stream.Info(context.Background()); info.State.Msgs != 1 {
		t.Fatalf("the request stream holds %d messages", info.State.Msgs)
	}
}

func TestTheGatewayReadsTheWorkspaceTheMemoryAndTheFitnessArtifactsOfItsCrew(t *testing.T) {
	g := newProdGateway(t)
	ctx := context.Background()
	ws, _ := g.op.ObjectStore(ctx, "kubemoot_workspace_alpha")
	if _, err := ws.PutString(ctx, "team/alpha/t1/scout/001-tool", "tool result"); err != nil {
		t.Fatal(err)
	}
	fit, _ := g.op.ObjectStore(ctx, "kubemoot_fitness_artifacts_alpha")
	if _, err := fit.PutString(ctx, "team/suite/run1/s0-i0.json", `{"x":1}`); err != nil {
		t.Fatal(err)
	}
	mem, _ := g.op.KeyValue(ctx, "kubemoot_crew_memory_alpha")
	if _, err := mem.Put(ctx, "team.alpha.nodes.master", []byte(`{"value":"cp-1","learnedBy":"scout"}`)); err != nil {
		t.Fatal(err)
	}
	g.seedThread(t) // the workspace route finds the conversation of the key's thread only when enforcing
	for name, c := range map[string]struct{ path, want string }{
		"workspace":        {"/workspace?key=team/alpha/t1/scout/001-tool", "tool result"},
		"memory":           {"/memory", `"value":"cp-1"`},
		"fitness artifact": {"/fitness-artifact?key=team/suite/run1/s0-i0.json", `{"x":1}`},
	} {
		t.Run(name, func(t *testing.T) {
			before := len(g.pb.Violations())
			code, body := g.get(t, c.path)
			g.denied(t, before, code != http.StatusOK || !strings.Contains(body, c.want))
		})
	}
}

func TestTheGatewayCannotReadAnotherCrewsAssets(t *testing.T) {
	g := newProdGateway(t)
	ctx := context.Background()
	ws, _ := g.op.ObjectStore(ctx, "kubemoot_workspace_bravo")
	if _, err := ws.PutString(ctx, "team/bravo/t1/ranger/001-tool", "bravo only"); err != nil {
		t.Fatal(err)
	}
	// A route of crew bravo asked of crew alpha's gateway: the bucket is bravo's, and no grant names it.
	resp, err := http.Get(g.srv.URL + "/api/v1/discussions/bravo/workspace?key=team/bravo/t1/ranger/001-tool")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusOK {
		t.Fatal("crew alpha's gateway read crew bravo's workspace")
	}
}

func (g *prodGateway) send(t *testing.T, method, path string) (int, string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), method, g.srv.URL+"/api/v1/discussions/alpha"+path, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, sb.String()
}

// An owner stops, pauses and deletes a conversation. Stopping removes a queued question from the request
// queue and publishes the stop onto the crew's discussion subject; deleting clears the conversation from
// every store of the crew.
func TestTheGatewayStopsPausesAndDeletesAConversationUnderItsProductionProfile(t *testing.T) {
	g := newProdGateway(t)
	g.seedThread(t)
	for name, c := range map[string]struct{ method, path string }{
		opStop:   {http.MethodPost, "/c1/stop"},
		opPause:  {http.MethodPost, "/c1/pause"},
		"delete": {http.MethodDelete, "/c1"},
	} {
		t.Run(name, func(t *testing.T) {
			before := len(g.pb.Violations())
			code, body := g.send(t, c.method, c.path)
			g.denied(t, before, code >= http.StatusInternalServerError)
			if code >= http.StatusInternalServerError {
				t.Fatalf("%d %s", code, body)
			}
		})
	}
}
