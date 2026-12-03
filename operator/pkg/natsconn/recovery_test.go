package natsconn_test

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts/natstest"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"
)

const recoveryWait = 20 * time.Second

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(recoveryWait)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

func mint(t *testing.T, acc *natsaccounts.Account, name string) natsaccounts.Creds {
	t.Helper()
	c, err := acc.MintUser(natsaccounts.UserSpec{Name: name, TTL: time.Hour,
		Permissions: mesh.Permissions{Publish: []string{"ping"}, Subscribe: []string{"_INBOX.>"}}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func writeCreds(t *testing.T, path string, c natsaccounts.Creds) {
	t.Helper()
	tmp := path + ".new"
	if err := os.WriteFile(tmp, c.File, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil { // an atomic replace, as a mounted Secret is updated
		t.Fatal(err)
	}
}

// A client whose credential is revoked while it is connected reconnects with the credential the operator
// re-mints into the creds file, however many refusals come first.
func TestAClientRereadsItsCredsFileAfterItsUserIsRevoked(t *testing.T) {
	srv := natstest.Start(t)
	seed, err := natsaccounts.NewAccountSeed()
	if err != nil {
		t.Fatal(err)
	}
	spec := natsaccounts.AccountSpec{Name: "team"}
	acc, err := srv.Authority.Account(seed, spec)
	if err != nil {
		t.Fatal(err)
	}
	srv.Push(t, acc)

	old := mint(t, acc, "door")
	path := filepath.Join(t.TempDir(), "door.creds")
	writeCreds(t, path, old)
	nc, err := natsconn.Config{URL: srv.URL, CredsFile: path}.Connect(nats.ReconnectWait(100*time.Millisecond), nats.Timeout(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)

	// The old user is revoked: the server drops it, and refuses it each time it comes back. The creds file
	// still holds the old credential for a while, so the client sees several refusals.
	time.Sleep(1100 * time.Millisecond) // the new user must be issued after the revocation time
	spec.Revoked = map[string]time.Time{old.Public: time.Now()}
	revoked, err := srv.Authority.Account(seed, spec)
	if err != nil {
		t.Fatal(err)
	}
	srv.Push(t, revoked)
	eventually(t, "the revoked client to be dropped", func() bool { return !nc.IsConnected() })
	time.Sleep(1500 * time.Millisecond) // several refused attempts with the old credential
	if nc.IsClosed() {
		t.Fatal("the client gave up after repeated refusals instead of waiting for a new credential")
	}

	time.Sleep(1100 * time.Millisecond)
	writeCreds(t, path, mint(t, revoked, "door-again"))
	eventually(t, "the client to reconnect with the credential now in the file", nc.IsConnected)
}

// A client survives a restart of its server: it reconnects by itself and is never closed.
func TestAClientSurvivesAServerRestart(t *testing.T) {
	start := func(port int) *server.Server {
		s, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: port, NoLog: true, NoSigs: true})
		if err != nil {
			t.Fatal(err)
		}
		go s.Start()
		if !s.ReadyForConnections(10 * time.Second) {
			t.Fatal("server not ready")
		}
		return s
	}
	first := start(-1)
	url := first.ClientURL()
	nc, err := natsconn.Config{URL: url}.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	tcp := first.Addr().(*net.TCPAddr)
	first.Shutdown()
	first.WaitForShutdown()
	eventually(t, "the client to notice the outage", func() bool { return !nc.IsConnected() })
	second := start(tcp.Port)
	t.Cleanup(second.Shutdown)
	eventually(t, "the client to reconnect after the restart", nc.IsConnected)
	if nc.IsClosed() {
		t.Fatal("the client closed instead of reconnecting")
	}
}

// Every client that dials with Options (the sidecar) adds RecoveryOptions: they set a connection to
// reconnect without end and to keep trying after a refusal.
func TestRecoveryOptionsReconnectForeverAndSurviveRefusals(t *testing.T) {
	o := nats.GetDefaultOptions()
	for _, opt := range natsconn.RecoveryOptions() {
		if err := opt(&o); err != nil {
			t.Fatal(err)
		}
	}
	if o.MaxReconnect != -1 || !o.IgnoreAuthErrorAbort || o.ReconnectWait != natsconn.ReconnectWait {
		t.Fatalf("max reconnects %d, ignore auth abort %v, wait %v", o.MaxReconnect, o.IgnoreAuthErrorAbort, o.ReconnectWait)
	}
}
