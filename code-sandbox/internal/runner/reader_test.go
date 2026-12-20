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

func TestValidateEnvNames(t *testing.T) {
	if err := ValidateEnvNames([]string{"LOKI_URL", "_X1", "TEMPO_URL"}); err != nil {
		t.Fatalf("valid names refused: %v", err)
	}
	if err := ValidateEnvNames(nil); err != nil {
		t.Fatalf("no names refused: %v", err)
	}
	for _, bad := range []string{"PATH", "HOME", "LD_PRELOAD", "LD_LIBRARY_PATH", "KUBERNETES_X", "A=B", "loki_url",
		"1ABC", "A B", "PYTHONUNBUFFERED"} {
		if err := ValidateEnvNames([]string{"OK_NAME", bad}); err == nil {
			t.Errorf("ValidateEnvNames accepted %q", bad)
		}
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

// readerTools are the CLI programs the image carries for reader mode, each with arguments that make it
// run once and exit 0 without a cluster or a network.
var readerTools = map[string][]string{
	"kubectl": {"version", "--client"},
	"jq":      {"-n", "1"},
	"ht":      {"--version"},
	"curl":    {"--version"},
}

// The tools directory holds the four tools and each one runs: a broken static binary fails here. Unit
// tests on a machine without the directory skip; CI builds it and sets SANDBOX_TOOLS_DIR.
func TestToolsDirHoldsTheReaderTools(t *testing.T) {
	dir := os.Getenv("SANDBOX_TOOLS_DIR")
	if dir == "" {
		t.Skip("SANDBOX_TOOLS_DIR is not set; the tools are built by .github/scripts/build-sandbox-tools.sh")
	}
	for name, args := range readerTools {
		path := filepath.Join(dir, name)
		if _, err := exec.LookPath(path); err != nil {
			t.Errorf("tool %s: %v", name, err)
			continue
		}
		if out, err := exec.CommandContext(t.Context(), path, args...).CombinedOutput(); err != nil {
			t.Errorf("%s %v: %v\n%s", name, args, err, out)
		}
	}
}
