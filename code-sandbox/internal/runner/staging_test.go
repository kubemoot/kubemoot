package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopyRefusesAnOversizedFile(t *testing.T) {
	src := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(src, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := t.TempDir()
	in := openInput(t, "a", src)
	if _, err := copyFile(context.Background(), in.File, filepath.Join(run, "big"), 3); err == nil ||
		!strings.Contains(err.Error(), "limit") {
		t.Fatalf("a file over the limit must be refused, got %v", err)
	}
	if _, err := copyFile(context.Background(), in.File, filepath.Join(run, "ok"), 6); err != nil {
		t.Fatalf("a file at the limit is fine: %v", err)
	}
}

func TestCopyStopsWhenTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	src := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(src, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	in := openInput(t, "a", src)
	if _, err := copyFile(ctx, in.File, filepath.Join(t.TempDir(), "d"), 10); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestWorkspaceThatCannotBeExaminedStopsTheRun(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can examine any path")
	}
	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	r := newRunner(t)
	remote := &recordingRemote{} // the run stops on the workspace check, before the runner is called
	r.Remote = remote
	r.WorkspaceDirs = []string{filepath.Join(locked, "workspace")}
	if _, err := r.Execute(context.Background(), "bash", "echo ran"); err == nil ||
		!strings.Contains(err.Error(), "cannot be examined") {
		t.Fatalf("an unreadable workspace path must stop the run, got %v", err)
	}
	if remote.calls != 0 {
		t.Error("the program reached the runner")
	}
}
