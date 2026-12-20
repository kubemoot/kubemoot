package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	pathPrefix  = "PATH="
	k8sHostVar  = "KUBERNETES_SERVICE_HOST"
	promURLVar  = "PROMETHEUS_URL"
	toolsDirFor = "/opt/reader-bin"
)

func TestComputeEnvironmentHasNoReaderVariables(t *testing.T) {
	t.Setenv(k8sHostVar, "10.0.0.1")
	t.Setenv(promURLVar, "http://prometheus:9090")
	r := &Runner{}
	got := r.environment("/tmp/run")
	if !slices.Equal(got, environment("/tmp/run")) {
		t.Fatalf("compute mode changed the environment: %v", got)
	}
	if env := strings.Join(got, "\n"); strings.Contains(env, "KUBERNETES") || strings.Contains(env, "PROMETHEUS") {
		t.Fatalf("compute mode leaked reader variables:\n%s", env)
	}
}

func TestReaderEnvironmentAddsToolsAndInheritedVariables(t *testing.T) {
	t.Setenv("PATH", "/usr/bin")
	t.Setenv(k8sHostVar, "10.0.0.1")
	t.Setenv("KUBERNETES_SERVICE_PORT", "443")
	t.Setenv(promURLVar, "http://prometheus:9090")
	t.Setenv("LOKI_URL", "http://loki:3100")
	t.Setenv("SECRET_TOKEN", "do-not-leak")
	r := &Runner{Reader: &Reader{ToolsDir: toolsDirFor, Env: ParseEnvNames(" LOKI_URL, ,ABSENT")}}
	got := r.environment("/tmp/run")
	for _, want := range []string{pathPrefix + toolsDirFor + ":/usr/bin", k8sHostVar + "=10.0.0.1",
		"KUBERNETES_SERVICE_PORT=443", promURLVar + "=http://prometheus:9090", "LOKI_URL=http://loki:3100"} {
		if !slices.Contains(got, want) {
			t.Errorf("reader environment lacks %q: %v", want, got)
		}
	}
	env := strings.Join(got, "\n")
	if strings.Contains(env, "SECRET_TOKEN") || strings.Contains(env, "ABSENT") {
		t.Errorf("reader environment holds an unlisted or unset variable:\n%s", env)
	}
}

func TestReaderWithoutToolsDirKeepsPath(t *testing.T) {
	t.Setenv("PATH", "/usr/bin")
	r := &Runner{Reader: &Reader{}}
	if !slices.Contains(r.environment("/tmp/run"), pathPrefix+"/usr/bin") {
		t.Fatalf("PATH changed: %v", r.environment("/tmp/run"))
	}
}

func TestParseEnvNames(t *testing.T) {
	if got := ParseEnvNames(""); len(got) != 0 {
		t.Errorf("empty list = %v", got)
	}
	if got := ParseEnvNames("A, B,,C "); !slices.Equal(got, []string{"A", "B", "C"}) {
		t.Errorf("got %v", got)
	}
}

// A reader-mode program sees the variables and finds a tool in the tools directory, in both modes' runs.
func TestReaderProgramSeesToolsAndVariables(t *testing.T) {
	dir := t.TempDir()
	tool := filepath.Join(dir, "reader-probe")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\necho probe-ran\n"), 0o755); err != nil { //nolint:gosec // a test tool
		t.Fatal(err)
	}
	t.Setenv(promURLVar, "http://prom.test")
	r := newRunner(t)
	r.Reader = &Reader{ToolsDir: dir}
	res := execute(t, r, "bash", "reader-probe; echo $"+promURLVar)
	if out := res.Stdout; !strings.Contains(out, "probe-ran") || !strings.Contains(out, "http://prom.test") {
		t.Fatalf("reader program output %q (stderr %q)", out, res.Stderr)
	}
	compute := newRunner(t)
	res = execute(t, compute, "bash", "command -v reader-probe; echo \"[$"+promURLVar+"]\"")
	if strings.Contains(res.Stdout, "probe") || !strings.Contains(res.Stdout, "[]") {
		t.Fatalf("compute program saw reader state: %q", res.Stdout)
	}
}

// The image's tools directory holds the three tools; unit tests run without it, so a missing
// directory skips the test (CI's image build runs scripts/build-sandbox-tools.sh first).
func TestToolsDirHoldsTheReaderTools(t *testing.T) {
	dir := os.Getenv("SANDBOX_TOOLS_DIR")
	if dir == "" {
		t.Skip("SANDBOX_TOOLS_DIR is not set; the tools are built by .github/scripts/build-sandbox-tools.sh")
	}
	for _, name := range Tools {
		if _, err := exec.LookPath(filepath.Join(dir, name)); err != nil {
			t.Errorf("tool %s: %v", name, err)
		}
	}
}
