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
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/confine"
	"github.com/kubemoot/kubemoot/code-sandbox/internal/inputs"
	"github.com/kubemoot/kubemoot/code-sandbox/internal/runner"
	"github.com/kubemoot/kubemoot/code-sandbox/internal/server"
)

const (
	defaultTimeoutSeconds = 30
	defaultMaxOutputBytes = 64 * 1024
)

// fatal logs err with the program prefix and exits.
func fatal(err error) {
	log.Fatalf("code-sandbox: %v", err)
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == confine.Arg {
		confine.Main(os.Args[2:]) // a program's confining helper, not the server
	}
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
		Unconfined:    os.Getenv("SANDBOX_CONFINEMENT") == confinementOff,
		TempSize:      tempSize(),
		RequireProc:   os.Getenv("SANDBOX_REQUIRE_PROC") != "",
	}
	reader, rc, err := readerSetup(os.Getenv("SANDBOX_MODE"))
	if err != nil {
		fatal(err)
	}
	r.Reader = rc
	remote := useRunner(r, transport)
	commands := toolCommands(r)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	checkMounts(r)
	log.Printf("code-sandbox up: languages=%v timeout=%s maxOutput=%d transport=%s port=%d "+
		"workspace=%v confinement=%s reader=%t",
		runner.Names(), r.Timeout, r.MaxOutput, transport, port, r.WorkspaceDirs, confinementName(r), reader)
	srv := &server.Server{Runner: r, Inputs: inputs.Resolver{Roots: r.WorkspaceDirs}, Reader: reader,
		Commands: commands}
	guard(srv, r, remote)
	if err := serve(ctx, transport, srv, port); err != nil && ctx.Err() == nil {
		fatal(err)
	}
}

// checkMounts stops the server when a confined run would leave a workspace volume out: unlisted, a program
// would see it here and see it missing in the runner container.
func checkMounts(r *runner.Runner) {
	if r.Unconfined {
		return
	}
	if extra := confine.UnlistedWorkspaceMountsOfHost(r.WorkspaceDirs); len(extra) > 0 {
		fatal(fmt.Errorf("a workspace volume is mounted at %v, which a program would see; "+
			"name it in WORKSPACE_DIR or SANDBOX_WORKSPACE_DIRS (or set SANDBOX_CONFINEMENT=off)", extra))
	}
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
	confinementOff     = "off"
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

// tempSize is the private temporary directory's size limit from SANDBOX_TMP_SIZE; a value that is not a
// size stops the server at start.
func tempSize() string {
	v := os.Getenv("SANDBOX_TMP_SIZE")
	if v != "" && !confine.ValidSize(v) {
		fatal(fmt.Errorf("SANDBOX_TMP_SIZE=%q is not a size like 256m", v))
	}
	return v
}

// envInt reads a positive integer from the environment, or returns def.
func envInt(name string, def int) int {
	v, err := strconv.Atoi(os.Getenv(name))
	if err != nil || v <= 0 {
		return def
	}
	return v
}
