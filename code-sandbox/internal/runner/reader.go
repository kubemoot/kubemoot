package runner

import (
	"os"
	"strings"
)

// Reader is the reader mode of a runner: a program may read the cluster and HTTP services the pod
// reaches. The pod's ServiceAccount, found through the in-cluster environment, is the program's only
// credential, so what a program can read is what the crew gave that account (read-only, no Secrets).
type Reader struct {
	// ToolsDir holds the CLI tools (kubectl, jq, ht); it is put first on the program's PATH. Empty
	// means the PATH is unchanged.
	ToolsDir string
	// Env names the environment variables of the server that a program inherits, beside the
	// in-cluster ones in ReaderEnv.
	Env []string
}

// ReaderEnv are the variables a reader-mode program inherits: the in-cluster configuration of
// kubectl (it finds the API server from these and the ServiceAccount's files) and the Prometheus URL.
var ReaderEnv = []string{"KUBERNETES_SERVICE_HOST", "KUBERNETES_SERVICE_PORT", "PROMETHEUS_URL"}

// DefaultToolsDir is where the image puts the reader tools.
const DefaultToolsDir = "/workspace/reader-bin"

// Tools are the CLI programs the image carries for reader mode.
var Tools = []string{"kubectl", "jq", "ht"}

// ParseEnvNames splits a comma separated list of variable names, dropping blanks.
func ParseEnvNames(list string) []string {
	var names []string
	for _, n := range strings.Split(list, ",") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	return names
}

// environment is the environment of a program: the base one, plus, in reader mode, the tools on
// PATH and the inherited variables that are set.
func (r *Runner) environment(home string) []string {
	env := environment(home)
	if r.Reader == nil {
		return env
	}
	if r.Reader.ToolsDir != "" {
		env[0] = "PATH=" + r.Reader.ToolsDir + string(os.PathListSeparator) + strings.TrimPrefix(env[0], "PATH=")
	}
	for _, name := range append(append([]string{}, ReaderEnv...), r.Reader.Env...) {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return env
}
