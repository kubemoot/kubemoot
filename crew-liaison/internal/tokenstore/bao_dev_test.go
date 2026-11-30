package tokenstore_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/crew-liaison/internal/tokenstore"
)

// These tests run the OpenBao backend against a real OpenBao server started in dev mode, an
// in-memory server whose KV version 2 mount "secret" is ready at once. The binary is `bao` on the
// PATH, or the file BAO_BIN names; with neither, each test skips. The root token is made for the
// run and is not a credential of anything. They are medium tests: a server takes about a second to
// start and the time-to-live checks wait out real seconds.
//
//	BAO_BIN=/path/to/bao go test ./internal/tokenstore -run 'DevServer|StoreContract/openbao'

const (
	envBaoBin     = "BAO_BIN"
	baoBinary     = "bao"
	baoStartLimit = 20 * time.Second
	// devMount is the KV version 2 mount a dev server has ready.
	devMount = "secret"
)

// One dev server serves every test of the package run; each test writes under a prefix of its own.
var (
	devOnce  sync.Once
	devAddr  string
	devToken string
	devCmd   *exec.Cmd
	devFail  string
	devSkip  string
)

func TestMain(m *testing.M) {
	code := m.Run()
	if devCmd != nil && devCmd.Process != nil {
		_ = devCmd.Process.Kill()
		_ = devCmd.Wait()
	}
	os.Exit(code)
}

// sharedDevBao returns the dev server's address and root token, starting it on first use. It
// skips the test when there is no binary and fails it when the server does not come up.
func sharedDevBao(t *testing.T) (addr, token string) {
	t.Helper()
	devOnce.Do(startDevBao)
	if devSkip != "" {
		t.Skip(devSkip)
	}
	if devFail != "" {
		t.Fatal(devFail)
	}
	return devAddr, devToken
}

func startDevBao() {
	bin := os.Getenv(envBaoBin)
	if bin == "" {
		bin = baoBinary
	}
	path, err := exec.LookPath(bin)
	if err != nil {
		devSkip = "skipped: no OpenBao binary (" + envBaoBin + " or bao on the PATH) to run a dev server"
		return
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		devFail = err.Error()
		return
	}
	devToken = hex.EncodeToString(raw)
	listen, err := freeLoopbackAddress()
	if err != nil {
		devFail = err.Error()
		return
	}
	var out bytes.Buffer
	cmd := exec.Command(path, "server", "-dev", "-dev-root-token-id="+devToken, "-dev-listen-address="+listen)
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		devFail = "the dev server did not start: " + err.Error()
		return
	}
	devCmd = cmd
	devAddr = "http://" + listen
	if err := waitHealthy(devAddr); err != nil {
		devFail = err.Error() + "\n" + out.String()
	}
}

func freeLoopbackAddress() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer func() { _ = l.Close() }()
	return l.Addr().String(), nil
}

func waitHealthy(addr string) error {
	client := http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(baoStartLimit)
	for time.Now().Before(deadline) {
		resp, err := client.Get(addr + "/v1/sys/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("the dev server was not healthy in time")
}

func devBackend(t *testing.T) *tokenstore.OpenBao {
	t.Helper()
	addr, token := sharedDevBao(t)
	return openBaoAt(t, addr, token, devMount)
}

func devBaoRig(t *testing.T) rig {
	be := devBackend(t)
	s, err := tokenstore.NewSealed(be, testSealer(t, "k1"), testMaxTTL)
	if err != nil {
		t.Fatal(err)
	}
	return rig{store: s, backend: be, advance: time.Sleep}
}

func TestOpenBaoDevServerBackendSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("medium: starts an OpenBao dev server and waits out real time-to-live seconds")
	}
	runOpenBaoSuite(t, devBackend(t), time.Sleep)
}

// TestDevServerHoldsADoorTokenUntilItEnds follows one door-held token through a real vault:
// stored sealed, read back, gone when its time to live passes, and removed at once on revoke.
func TestDevServerHoldsADoorTokenUntilItEnds(t *testing.T) {
	if testing.Short() {
		t.Skip("medium: starts an OpenBao dev server and waits out real time-to-live seconds")
	}
	r := devBaoRig(t)
	ctx := context.Background()
	const secret = "upstream-access-token-xyz"
	person, account := "oidc:jane", accLibrary

	if _, err := r.store.Put(ctx, rec(person, account, secret), integLife, tokenstore.MustNotExist); err != nil {
		t.Fatalf("store: %v", err)
	}
	got, err := r.store.Get(ctx, person, account)
	if err != nil || string(got.Value) != secret {
		t.Fatalf("read: %+v %v", got, err)
	}
	assertVaultHoldsCiphertext(t, r, person, account, secret)

	r.advance(integLife + 2*time.Second)
	if _, err := r.store.Get(ctx, person, account); err == nil {
		t.Fatal("the token must be gone when its time to live ends")
	}
	assertRevokeIsAtOnce(t, r, rec(person, account, secret))
	assertSignOutRemovesAll(t, r)
}

// assertVaultHoldsCiphertext reads the raw value the vault keeps and checks it names neither the
// token nor the person.
func assertVaultHoldsCiphertext(t *testing.T, r rig, person, account, secret string) {
	t.Helper()
	group, name := tokenstore.KeyOf(person, account)
	raw, err := r.backend.Get(context.Background(), group, name)
	if err != nil || containsBytes(raw.Value, secret) || containsBytes(raw.Value, person) {
		t.Fatalf("the vault must hold ciphertext without the token or the person: %v", err)
	}
}

// assertRevokeIsAtOnce stores a record, deletes it and checks it is gone with no wait.
func assertRevokeIsAtOnce(t *testing.T, r rig, record tokenstore.Record) {
	t.Helper()
	ctx := context.Background()
	if _, err := r.store.Put(ctx, record, time.Hour, tokenstore.MustNotExist); err != nil {
		t.Fatalf("store again: %v", err)
	}
	if err := r.store.Delete(ctx, record.Principal, record.Account); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := r.store.Get(ctx, record.Principal, record.Account); err == nil {
		t.Fatal("a revoked token must be gone at once")
	}
}

// assertSignOutRemovesAll checks that deleting by person removes every account of theirs and no
// one else's.
func assertSignOutRemovesAll(t *testing.T, r rig) {
	t.Helper()
	ctx := context.Background()
	for _, p := range []string{"oidc:jane", "oidc:bob"} {
		for _, a := range []string{accLibrary, accMail} {
			if _, err := r.store.Put(ctx, rec(p, a, "v-"+a), time.Hour, tokenstore.AnyRevision); err != nil {
				t.Fatal(err)
			}
		}
	}
	n, err := r.store.DeleteByPrincipal(ctx, "oidc:jane")
	if err != nil || n != 2 {
		t.Fatalf("sign out removed %d: %v", n, err)
	}
	if left, err := r.store.ListByPrincipal(ctx, "oidc:jane"); err != nil || len(left) != 0 {
		t.Fatalf("jane keeps %v %v", left, err)
	}
	if left, err := r.store.ListByPrincipal(ctx, "oidc:bob"); err != nil || len(left) != 2 {
		t.Fatalf("bob keeps %v %v", left, err)
	}
}

func containsBytes(b []byte, s string) bool { return strings.Contains(string(b), s) }
