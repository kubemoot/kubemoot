// Command code-sandbox is an MCP server, over stdio or Streamable HTTP, that
// runs short Python or bash programs for an agent. It is meant to run in a pod
// that is itself the sandbox: no credentials, no network except what the pod's
// policy allows, and a shared /kubemoot/workspace directory holding the data the program
// reads.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/inputs"
	"github.com/kubemoot/kubemoot/code-sandbox/internal/runner"
	"github.com/kubemoot/kubemoot/code-sandbox/internal/server"
	"github.com/kubemoot/kubemoot/code-sandbox/internal/volumes"
)

const (
	defaultTimeoutSeconds = 30
	defaultMaxOutputBytes = 64 * 1024
)

// terminationLog is the file Kubernetes reads a container's termination message from.
var terminationLog = "/dev/termination-log"

// fatal logs err with the program prefix, records it as the container's termination message and exits.
func fatal(err error) {
	writeTermination(terminationLog, "code-sandbox: "+err.Error())
	log.Fatalf("code-sandbox: %v", err)
}

// writeTermination writes message to path when it exists. Outside a container it does not, and the log
// alone carries the message.
func writeTermination(path, message string) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = f.WriteString(message)
}

func main() {
	log.SetOutput(os.Stderr) // in stdio mode stdout carries the MCP protocol
	if len(os.Args) > 1 && os.Args[1] == runnerArg {
		runnerMain() // the second container's process, not the server
		return
	}
	transport, err := parseTransport(os.Getenv("MCP_TRANSPORT"))
	if err != nil {
		fatal(err)
	}
	port, err := listenPort(transport, os.Getenv("PORT"))
	if err != nil {
		fatal(err)
	}
	r := &runner.Runner{
		Timeout:   time.Duration(envInt("EXECUTION_TIMEOUT", defaultTimeoutSeconds)) * time.Second,
		MaxOutput: envInt("MAX_OUTPUT_BYTES", defaultMaxOutputBytes),
		TempDir:   os.Getenv("SANDBOX_TMPDIR"),

		WorkspaceDirs: workspaceDirs(),
	}
	off, err := parseConfinement(os.Getenv(envConfinement))
	if err != nil {
		fatal(err)
	}
	checkTempSize(os.Getenv("SANDBOX_TMP_SIZE"))
	reader, rc, err := readerSetup(os.Getenv("SANDBOX_MODE"))
	if err != nil {
		fatal(err)
	}
	r.Reader = rc
	remote := useRunner(r, off, transport)
	commands := toolCommands(r)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	checkMounts(r)
	log.Printf("code-sandbox up: languages=%v timeout=%s maxOutput=%d transport=%s port=%d "+
		"workspace=%v confinement=%s reader=%t",
		runner.Names(), r.Timeout, r.MaxOutput, transport, port, r.WorkspaceDirs, modeName(r), reader)
	srv := &server.Server{Runner: r, Inputs: inputs.Resolver{Roots: r.WorkspaceDirs}, Reader: reader,
		Commands: commands}
	guard(srv, remote)
	if err := serve(ctx, transport, srv, port); err != nil && ctx.Err() == nil {
		fatal(err)
	}
}

// checkMounts stops a server with a runner when a workspace volume is left out of its list: a program
// would find that path empty in the runner container.
func checkMounts(r *runner.Runner) {
	if r.Remote == nil {
		return
	}
	if extra := volumes.UnlistedOnHost(r.WorkspaceDirs); len(extra) > 0 {
		fatal(fmt.Errorf("a workspace volume is mounted at %v, which a program would not see; "+
			"name it in WORKSPACE_DIR or SANDBOX_WORKSPACE_DIRS (or set SANDBOX_CONFINEMENT=off)", extra))
	}
}

// envConfinement says whether programs may run in the server's own container; its one value is off.
const (
	envConfinement = "SANDBOX_CONFINEMENT"
	confinementOff = "off"
)

// parseConfinement reports whether SANDBOX_CONFINEMENT declares confinement off. Unset, programs run in
// the runner container; any value but off stops the server at start.
func parseConfinement(v string) (bool, error) {
	switch v {
	case "":
		return false, nil
	case confinementOff:
		return true, nil
	}
	return false, fmt.Errorf("%s=%q is not valid: leave it unset (programs run in the runner container) or set it to %q",
		envConfinement, v, confinementOff)
}

// The values of SANDBOX_MODE.
const (
	modeCompute = "compute"
	modeReader  = "reader"
)

// parseMode reports whether SANDBOX_MODE asks for reader mode. Empty or "compute" is the compute mode;
// any other value stops the server at start.
func parseMode(v string) (bool, error) {
	switch v {
	case "", modeCompute:
		return false, nil
	case modeReader:
		return true, nil
	}
	return false, fmt.Errorf("SANDBOX_MODE=%q is not %q or %q", v, modeCompute, modeReader)
}

// readerSetup is the mode and the reader configuration SANDBOX_MODE and the reader variables ask for;
// the configuration is nil in compute mode, and a name SANDBOX_READER_ENV may not list is an error.
func readerSetup(mode string) (bool, *runner.Reader, error) {
	reader, err := parseMode(mode)
	if err != nil {
		return false, nil, err
	}
	rc := readerConfig(reader)
	if rc != nil {
		err = runner.ValidateEnvNames(rc.Env)
	}
	return reader, rc, err
}

// readerConfig is the runner's reader configuration: nil in compute mode. The tools directory is
// SANDBOX_TOOLS_DIR (default the image's; several directories are separated as in PATH), and
// SANDBOX_READER_ENV names more variables a program inherits.
func readerConfig(reader bool) *runner.Reader {
	if !reader {
		return nil
	}
	dir := os.Getenv("SANDBOX_TOOLS_DIR")
	if dir == "" {
		dir = runner.DefaultToolsDir
	}
	return &runner.Reader{ToolsDir: dir, Env: runner.ParseEnvNames(os.Getenv("SANDBOX_READER_ENV"))}
}

// toolCommands are the commands of the reader's tools directories, read once at start; a directory
// that cannot give a program its tools stops the server.
func toolCommands(r *runner.Runner) []string {
	commands, err := r.ReaderCommands()
	if err != nil {
		fatal(fmt.Errorf("SANDBOX_TOOLS_DIR: %w", err))
	}
	return commands
}

const (
	defaultWorkspaceDir = "/kubemoot/workspace"
	// legacyWorkspaceDir is the old mount name, which a crew may still mount beside the new one.
	legacyWorkspaceDir = "/artifacts"
)

// workspaceDirs are the paths the workspace volume may be mounted at: the one workspace-access
// stages into (WORKSPACE_DIR, or its old name ARTIFACT_DIR), the old /artifacts, and any named in
// SANDBOX_WORKSPACE_DIRS (comma separated).
func workspaceDirs() []string {
	dirs := baseWorkspaceDirs()
	for _, extra := range strings.Split(os.Getenv("SANDBOX_WORKSPACE_DIRS"), ",") {
		if extra = strings.TrimSpace(extra); extra != "" {
			dirs = append(dirs, extra)
		}
	}
	return dirs
}

func baseWorkspaceDirs() []string {
	dir := os.Getenv("WORKSPACE_DIR")
	if dir == "" {
		dir = os.Getenv("ARTIFACT_DIR")
	}
	if dir == "" {
		dir = defaultWorkspaceDir
	}
	if dir == legacyWorkspaceDir {
		return []string{dir}
	}
	return []string{dir, legacyWorkspaceDir}
}

// sizePattern is a tmpfs size: digits and an optional unit.
var sizePattern = regexp.MustCompile(`^[0-9]+[kKmMgG]?$`)

// validSize reports whether s is a size for the runner's temporary directory, like 256m.
func validSize(s string) bool { return sizePattern.MatchString(s) }

// checkTempSize stops the server when SANDBOX_TMP_SIZE, which sizes the runner's temporary directory, is
// set and is not a size.
func checkTempSize(v string) {
	if v != "" && !validSize(v) {
		fatal(fmt.Errorf("SANDBOX_TMP_SIZE=%q is not a size like 256m", v))
	}
}

// envInt reads a positive integer from the environment, or returns def.
func envInt(name string, def int) int {
	v, err := strconv.Atoi(os.Getenv(name))
	if err != nil || v <= 0 {
		return def
	}
	return v
}
