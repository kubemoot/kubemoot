package natsconn

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

// credsFixture is a creds file in a directory, and a reload that has read it once.
func credsFixture(t *testing.T) (*credsReload, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nats.creds")
	if err := os.WriteFile(path, []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &credsReload{path: path}
	r.record()
	return r, path
}

func neverReconnect(t *testing.T) func() {
	return func() { t.Error("reconnected when it should not have") }
}

func TestAChangedFileAfterTheConnectionWasMadeForcesAReconnect(t *testing.T) {
	r, path := credsFixture(t)
	if err := os.WriteFile(path, []byte("v2 with new grants"), 0o600); err != nil {
		t.Fatal(err)
	}
	var calls int
	if !r.reloadIfChanged(func() { calls++ }) || calls != 1 {
		t.Fatalf("a changed file must reconnect once, got %d", calls)
	}
}

func TestTheSameContentNeverReconnects(t *testing.T) {
	r, path := credsFixture(t)
	if err := os.WriteFile(path, []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r.reloadIfChanged(neverReconnect(t)) {
		t.Fatal("reconnected for an unchanged credential")
	}
}

func TestAReconnectThatReadsTheNewFileSettlesAndDoesNotLoop(t *testing.T) {
	r, path := credsFixture(t)
	if err := os.WriteFile(path, []byte("v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	var calls int
	r.reloadIfChanged(func() { calls++; r.record() }) // the reconnect reads the file again
	if r.reloadIfChanged(func() { calls++ }) || calls != 1 {
		t.Fatalf("expected one reconnect, got %d", calls)
	}
}

func TestNothingHappensBeforeTheFirstReadOrWhenTheFileIsGone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nats.creds")
	if err := os.WriteFile(path, []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &credsReload{path: path}
	if r.reloadIfChanged(neverReconnect(t)) {
		t.Fatal("no connection was made yet")
	}
	r.record()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if r.reloadIfChanged(neverReconnect(t)) {
		t.Fatal("an unreadable file is not a new credential")
	}
}

// The whole path against a real directory: a new file renamed over the creds file, as the kubelet
// swaps a mounted Secret, reaches the watcher, which hashes the file and asks for a reconnect.
func TestRenamingANewFileOverTheCredsFileTriggersTheReconnect(t *testing.T) {
	r, path := credsFixture(t)
	var reconnects atomic.Int32
	done := make(chan struct{}, 1)
	stop := make(chan struct{})
	ended, err := watchDir(r, func() {
		reconnects.Add(1)
		select {
		case done <- struct{}{}:
		default:
		}
	}, stop)
	if err != nil {
		t.Fatal(err)
	}
	next := path + ".next"
	if err := os.WriteFile(next, []byte("v2 with new grants"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the rename did not reach the watcher")
	}
	close(stop)
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the watch did not end when it was stopped")
	}
}

// A credential reissued after the connection read the file but before the watch was registered is
// caught by the check made once the watch is registered.
func TestAChangeBetweenTheReadAndTheWatchIsCaughtAtRegistration(t *testing.T) {
	r, path := credsFixture(t)
	if err := os.WriteFile(path, []byte("v2 reissued before the watch"), 0o600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	stop := make(chan struct{})
	defer close(stop)
	if _, err := watchDir(r, func() { calls.Add(1) }, stop); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected one reconnect at registration, got %d", calls.Load())
	}
}

func TestTheWrappedCredentialOptionRecordsTheHashBeforeEachRead(t *testing.T) {
	r, path := credsFixture(t)
	r.used = ""
	var read int
	inner := func(o *nats.Options) error {
		o.UserJWT = func() (string, error) { read++; return "jwt", nil }
		return nil
	}
	var o nats.Options
	if err := r.option(inner)(&o); err != nil {
		t.Fatal(err)
	}
	if _, err := o.UserJWT(); err != nil || read != 1 {
		t.Fatalf("the wrapper must still read through the real callback: %v %d", err, read)
	}
	if r.used == "" {
		t.Fatal("the read did not record the file's hash")
	}
	_ = path
}
