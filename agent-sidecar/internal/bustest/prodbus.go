package bustest

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

// ProdBus is a NATS server run the way production runs it: operator mode, one account per
// namespace, every crew's assets and durable consumers made by the operator's code, and one user per
// component from the production permission profiles. It is the operator's bus-testserver, built once
// per test binary. Namespace "team" holds crews alpha (agent scout) and bravo (agent ranger);
// namespace "other" holds a crew alpha too.
type ProdBus struct {
	URL string `json:"url"`
	// Creds maps "<ns>/<crew>/<agent>/agent", "<ns>/<crew>/<agent>/sidecar", "<ns>/<crew>/gateway",
	// "<ns>/<crew>/materializer", "<ns>/<crew>/workspace-read", "<ns>/<crew>/scheduled",
	// "<ns>/<crew>/fitness", "<ns>/operator" and "KUBEMOOT/<component>" to a creds file.
	Creds map[string]string `json:"creds"`
	Log   string            `json:"log"`

	mu         sync.Mutex
	violations []string
}

// busTestServer names the test server binary, its build directory and its command.
const busTestServer = "bus-testserver"

var (
	buildOnce sync.Once
	binary    string
	buildErr  error
)

// ProdBusBinary is the path of the bus-testserver binary. KUBEMOOT_BUS_TESTSERVER names a prebuilt one.
func prodBusBinary(t testing.TB) string {
	t.Helper()
	if p := os.Getenv("KUBEMOOT_BUS_TESTSERVER"); p != "" {
		return p
	}
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", busTestServer)
		if err != nil {
			buildErr = err
			return
		}
		binary = filepath.Join(dir, busTestServer)
		_, file, _, _ := runtime.Caller(0)
		cmd := exec.Command("go", "build", "-o", binary, "./cmd/bus-testserver")
		cmd.Dir = operatorDir(file)
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = &buildError{err: err, out: string(out)}
		}
	})
	if buildErr != nil {
		t.Fatalf("building the operator's bus-testserver: %v", buildErr)
	}
	return binary
}

type buildError struct {
	err error
	out string
}

func (e *buildError) Error() string { return e.err.Error() + ": " + e.out }

// operatorDir finds the operator module above this source file.
func operatorDir(file string) string {
	dir := filepath.Dir(file)
	for {
		if _, err := os.Stat(filepath.Join(dir, "operator", "cmd", busTestServer)); err == nil {
			return filepath.Join(dir, "operator")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return filepath.Join("..", "operator")
		}
		dir = parent
	}
}

// StartProdBus starts the server and stops it with the test. It skips under -short: it is a medium
// tier test.
func StartProdBus(t testing.TB) *ProdBus {
	t.Helper()
	if testing.Short() {
		t.Skip("medium tier: runs the operator's production bus server")
	}
	dir := t.TempDir()
	cmd := exec.Command(prodBusBinary(t), "-dir", dir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	in, out := pipes(t, cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = cmd.Wait() })
	manifest := awaitReady(t, out)
	if manifest == "" {
		// The server ended before it printed READY: say why instead of reading a manifest that is not there.
		_ = cmd.Wait()
		log, _ := os.ReadFile(filepath.Join(dir, "server.log"))
		t.Fatalf("bus-testserver ended before it was ready (%v)\nstderr: %s\nserver log: %s",
			cmd.ProcessState, stderr.String(), log)
	}
	return readManifest(t, manifest)
}

func pipes(t testing.TB, cmd *exec.Cmd) (io.WriteCloser, io.Reader) {
	t.Helper()
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	return in, out
}

// awaitReady waits for the server's READY line and returns the manifest path it names.
func awaitReady(t testing.TB, out io.Reader) string {
	t.Helper()
	ready := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			if f := strings.Fields(sc.Text()); len(f) == 2 && f[0] == "READY" {
				ready <- f[1]
			}
		}
		close(ready)
	}()
	select {
	case manifest := <-ready:
		return manifest
	case <-time.After(60 * time.Second):
		t.Fatal("bus-testserver did not become ready")
		return ""
	}
}

func readManifest(t testing.TB, path string) *ProdBus {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pb := &ProdBus{}
	if err = json.Unmarshal(raw, pb); err != nil {
		t.Fatal(err)
	}
	return pb
}

// Connect connects as the user named by key, with the reply prefix of that component, and closes
// with the test. A denied JetStream call returns no reply, so it shows as a timeout; the server also
// sends the connection an asynchronous "permissions violation" error, which Violations collects.
func (b *ProdBus) Connect(t testing.TB, key, inboxPrefix string, opts ...nats.Option) *nats.Conn {
	t.Helper()
	path, ok := b.Creds[key]
	if !ok {
		t.Fatalf("no credential %q in the manifest", key)
	}
	record := nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.violations = append(b.violations, key+": "+err.Error())
	})
	opts = append([]nats.Option{nats.UserCredentials(path), nats.CustomInboxPrefix(inboxPrefix), record}, opts...)
	nc, err := nats.Connect(b.URL, opts...)
	if err != nil {
		t.Fatalf("connect as %s: %v", key, err)
	}
	t.Cleanup(nc.Close)
	return nc
}

// Record adds an asynchronous error of a connection the caller opened itself (one Connect did not
// make) under the credential key, so Violations counts it.
func (b *ProdBus) Record(key string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.violations = append(b.violations, key+": "+err.Error())
}

// Violations returns the permission violations the connections made through Connect were told of,
// each prefixed with the credential key. The embedded server writes no log file, so this is the
// client side evidence.
func (b *ProdBus) Violations() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, v := range b.violations {
		if strings.Contains(strings.ToLower(v), "permissions violation") {
			out = append(out, v)
		}
	}
	return out
}
