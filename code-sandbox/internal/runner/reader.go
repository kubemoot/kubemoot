package runner

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Reader is the reader mode of a runner: a program may read the cluster and HTTP services the pod
// reaches. The pod's ServiceAccount, found through the in-cluster environment, is the program's only
// credential, so what a program can read is what the crew gave that account (read-only, no Secrets).
type Reader struct {
	// ToolsDir holds the CLI tools (kubectl, jq, ht): one directory, or several separated by the OS
	// path-list separator, the first winning. It is put first on the program's PATH. Empty means the
	// PATH is unchanged.
	ToolsDir string
	// Env names the environment variables of the server that a program inherits, beside the
	// in-cluster ones in ReaderEnv.
	Env []string
	// Values are variables a program gets as given, "NAME=value": the ones another container resolved.
	Values []string
}

// ReaderEnv are the variables a reader-mode program inherits: the in-cluster configuration of
// kubectl (it finds the API server from these and the ServiceAccount's files) and the Prometheus URL.
var ReaderEnv = []string{"KUBERNETES_SERVICE_HOST", "KUBERNETES_SERVICE_PORT", "PROMETHEUS_URL"}

// DefaultToolsDir is where the image puts the reader tools.
const DefaultToolsDir = "/workspace/reader-bin"

// envName is a plain upper-case variable name: no "=", no lower case.
var envName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// ValidateEnvNames refuses a name SANDBOX_READER_ENV may not list: one that is not a plain upper-case
// variable name, one the base environment already sets (PATH, HOME, ...), one of the in-cluster
// KUBERNETES_* variables (ReaderEnv carries those) and any LD_* variable (a loader setting such as
// LD_PRELOAD would load code into every program). The list is operator-trusted: never name a secret.
func ValidateEnvNames(names []string) error {
	base := map[string]bool{"LD_LIBRARY_PATH": true}
	for _, kv := range environment("") {
		base[strings.SplitN(kv, "=", 2)[0]] = true
	}
	for _, n := range names {
		switch {
		case !envName.MatchString(n):
			return fmt.Errorf("SANDBOX_READER_ENV names %q, which is not an upper-case variable name", n)
		case base[n]:
			return fmt.Errorf("SANDBOX_READER_ENV names %q, which the program environment already sets", n)
		case strings.HasPrefix(n, "KUBERNETES_") || strings.HasPrefix(n, "LD_"):
			return fmt.Errorf("SANDBOX_READER_ENV may not name %q (KUBERNETES_* and LD_* are reserved)", n)
		}
	}
	return nil
}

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
	return append(append(env, r.Reader.inherited()...), r.Reader.Values...)
}

// inherited are the variables of this process a program inherits, those that are set.
func (rd *Reader) inherited() []string {
	var env []string
	for _, name := range append(append([]string{}, ReaderEnv...), rd.Env...) {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return env
}
