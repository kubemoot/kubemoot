package runner

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/inputs"
)

const (
	threadA = "ns/crew/thread-a/"
	threadB = "ns/crew/thread-b/"
)

// workspace builds a workspace directory with one result for each of two discussions.
func workspace(t *testing.T) string {
	t.Helper()
	ws := filepath.Join(t.TempDir(), "workspace")
	for path, body := range map[string]string{
		threadA + "k8s-config/001-resources_get": "mine\n",
		threadB + "k8s-config/001-resources_get": "other discussion\n",
	} {
		full := filepath.Join(ws, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return ws
}

func TestUnconfinedRunLeavesTheWorkspaceVisible(t *testing.T) {
	ws := workspace(t)
	r := newRunner(t)
	r.WorkspaceDirs = []string{ws}
	res := execute(t, r, "bash", "cat "+ws+"/"+threadB+"k8s-config/001-resources_get")
	if !strings.Contains(res.Stdout, "other discussion") {
		t.Fatalf("an unconfined run should read the file, got %q", res.Stdout)
	}
}

func TestAMissingWorkspaceIsNotAView(t *testing.T) {
	r := newRunner(t)
	remote := &recordingRemote{}
	r.Remote = remote
	r.WorkspaceDirs = []string{filepath.Join(t.TempDir(), "absent")}
	execute(t, r, "bash", "echo ok")
	if remote.calls != 1 || len(remote.last.Views) != 0 {
		t.Fatalf("calls %d, views %v", remote.calls, remote.last.Views)
	}
}

func TestEachWorkspaceDirectoryIsAViewOfTheCallsDiscussion(t *testing.T) {
	r := newRunner(t)
	r.WorkspaceDirs = []string{workspace(t)}
	remote := &recordingRemote{}
	r.Remote = remote
	if _, err := r.Execute(context.Background(), "bash", "true", WithThread(threadA)); err != nil {
		t.Fatal(err)
	}
	want := View{Path: r.WorkspaceDirs[0], Thread: threadA}
	if len(remote.last.Views) != 1 || remote.last.Views[0] != want {
		t.Fatalf("views %v, want %v", remote.last.Views, want)
	}
}

func TestStagedInputIsAFileTheProgramCountsOver(t *testing.T) {
	ws := workspace(t)
	csv := "name,state\n"
	want := 0
	for i := 0; i < 1500; i++ {
		state := "active"
		if i%7 == 0 {
			state = "decommissioned"
			want++
		}
		csv += "host-" + itoa(i) + "," + state + "\n"
	}
	yaml := "apiVersion: v1\nkind: ConfigMap\ndata:\n  hosts.csv: |\n" + indent(csv)
	full := filepath.Join(ws, threadA, "k8s-config/002-resources_get")
	if err := os.WriteFile(full, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	r := newRunner(t)
	in := openInput(t, "k8s-config/002-resources_get", full)
	code := "n = sum(1 for line in open('inputs/k8s-config/002-resources_get') if line.rstrip().endswith(',decommissioned'))\nprint(n)\n"
	res, err := r.Execute(context.Background(), "python", code, WithThread(threadA),
		WithInputs([]inputs.Input{in}))
	if err != nil || strings.TrimSpace(res.Stdout) != itoa(want) {
		t.Fatalf("count = %q (%v), want %d; stderr %s", res.Stdout, err, want, res.Stderr)
	}
}

func TestInputNamesMustBePlain(t *testing.T) {
	in := openInput(t, "../escape", "/etc/hostname")
	_, err := newRunner(t).Execute(context.Background(), "bash", "true", WithInputs([]inputs.Input{in}))
	if err == nil {
		t.Fatal("a name that leaves inputs/ must be refused")
	}
}

// recordingRemote stands in for the runner container and keeps the last call it was given.
type recordingRemote struct {
	calls int
	last  Call
}

func (f *recordingRemote) Run(_ context.Context, call Call) (Result, error) {
	f.calls++
	f.last = call
	return Result{}, nil
}

func itoa(n int) string { return strconv.Itoa(n) }

func indent(s string) string {
	var b strings.Builder
	for _, line := range strings.SplitAfter(s, "\n") {
		if line != "" {
			b.WriteString("    " + line)
		}
	}
	return b.String()
}

// openInput opens path as a staged input of the given name; the test closes it.
func openInput(t *testing.T, name, path string) inputs.Input {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return inputs.Input{Name: name, File: f}
}
