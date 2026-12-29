package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/runner"
	"github.com/kubemoot/kubemoot/code-sandbox/internal/server"
	"github.com/kubemoot/kubemoot/code-sandbox/internal/split"
)

// runnerArg starts the binary as the runner container's process.
const runnerArg = "runner"

// The settings of the channel between the server and the runner. The operator sets them.
const (
	envRunnerAddr  = "SANDBOX_RUNNER_ADDR"
	envRunnerKey   = "SANDBOX_RUNNER_KEY"
	envScratchDirs = "SANDBOX_SCRATCH_DIRS"
	envCallerKey   = "SANDBOX_CALLER_KEY"
	sharedMemory   = "/dev/shm"
)

// channel is the runner's address and the channel key. The key leaves the environment, so nothing this
// process starts inherits it.
func channel() (addr, key string, err error) {
	addr, key = os.Getenv(envRunnerAddr), os.Getenv(envRunnerKey)
	_ = os.Unsetenv(envRunnerKey)
	host, _, err := net.SplitHostPort(addr)
	switch {
	case err != nil:
		return "", "", fmt.Errorf("%s=%q is not host:port", envRunnerAddr, addr)
	case !net.ParseIP(host).IsLoopback():
		return "", "", fmt.Errorf("%s=%q is not a loopback address: the channel never leaves the pod", envRunnerAddr, addr)
	case key == "":
		return "", "", fmt.Errorf("%s is set without %s", envRunnerAddr, envRunnerKey)
	}
	return addr, key, nil
}

// errNoRunner is why a server with no runner container and confinement not off does not start.
var errNoRunner = errors.New("no runner container is configured (" + envRunnerAddr + " is unset) and " +
	envConfinement + " is not " + confinementOff + ", so there is nowhere to run programs apart from this " +
	"server. Either declare spec.isolatedExecution (with transport: http) on the MCPServer, or set " +
	envConfinement + "=" + confinementOff + " and accept that a program reads every discussion's files and the " +
	"server's environment, with no isolation between concurrent runs")

// remoteRunner is the client of the runner container, or nil where SANDBOX_CONFINEMENT=off has programs run
// in this one. With neither there is no client and an error.
func remoteRunner(off bool, transport string) (*split.Client, error) {
	if off {
		log.Printf("code-sandbox: confinement is declared off")
		return nil, nil
	}
	if os.Getenv(envRunnerAddr) == "" {
		return nil, errNoRunner
	}
	if transport != transportHTTP {
		return nil, errors.New("a runner container needs MCP_TRANSPORT=http: the stdio bridge listens on the " +
			"pod's loopback, where a program could call it")
	}
	addr, key, err := channel()
	if err != nil {
		return nil, err
	}
	if os.Getenv(envCallerKey) == "" {
		return nil, fmt.Errorf("%s is set without %s: a program could call this server", envRunnerAddr, envCallerKey)
	}
	if err := split.Harden(); err != nil {
		return nil, fmt.Errorf("keep the server's memory from programs: %w", err)
	}
	return split.NewClient(addr, key), nil
}

// useRunner sends r's programs to the runner container unless confinement is off. A server that has no
// usable way to run them stops.
func useRunner(r *runner.Runner, off bool, transport string) *split.Client {
	remote, err := remoteRunner(off, transport)
	if err != nil {
		fatal(err)
	}
	if remote != nil {
		r.Remote = remote
	}
	return remote
}

func runnerMain() {
	if err := runRunner(); err != nil {
		fatal(err)
	}
}

// guard sets what the HTTP server asks of a caller and of the runner. A program shares the pod's network,
// so a server with a runner refuses the pod's own addresses and takes only the caller key: a program
// cannot call it with another discussion's prefix.
func guard(srv *server.Server, remote *split.Client) {
	if remote != nil {
		srv.Ready = remote.Ready
		srv.CallerKey = os.Getenv(envCallerKey)
		srv.Refuse = server.FromOwnAddress
		srv.Stopping = func(ctx context.Context) {
			if err := remote.Stop(ctx); err != nil {
				log.Printf("code-sandbox: %v", err)
			}
		}
	}
	_ = os.Unsetenv(envCallerKey)
}

// modeContainer is the log's name for programs that run in the runner container.
const modeContainer = "container"

// modeName is how the log names where programs run.
func modeName(r *runner.Runner) string {
	if r.Remote != nil {
		return modeContainer
	}
	return confinementOff
}

// runRunner serves the calls of the server container until a signal or the server ends it.
func runRunner() error {
	addr, key, err := channel()
	if err != nil {
		return err
	}
	if err := errors.Join(split.Harden(), split.AdoptOrphans()); err != nil {
		return err
	}
	agent, err := newAgent(key, os.Getpid())
	if err != nil {
		return err
	}
	if err := agent.Clear(); err != nil {
		return err
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	agent.Shield = split.NewShield(stop)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	log.Printf("code-sandbox runner up: %s", addr)
	return serveAgent(ctx, agent, ln)
}

// newAgent is the runner of a container whose process id is pid. Only the first process of a container
// owns what split.ContainerResidue and the shared memory directory name.
func newAgent(key string, pid int) (*split.Agent, error) {
	agent, err := split.NewAgent(key, os.Getenv("SANDBOX_TMPDIR"), scratchDirs(pid))
	if err != nil {
		return nil, err
	}
	if pid == 1 {
		agent.Residue = split.ContainerResidue
	}
	return agent, nil
}

// serveAgent serves the server's calls until ctx ends (a signal between programs) or the server says
// stop, when the call that runs is answered first.
func serveAgent(ctx context.Context, agent *split.Agent, ln net.Listener) error {
	hs := &http.Server{Handler: agent.Handler(), ReadHeaderTimeout: headerTimeout}
	done := make(chan error, 1)
	go func() { done <- hs.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		_ = hs.Close()
	case <-agent.Stopped():
		sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := hs.Shutdown(sctx); err != nil {
			_ = hs.Close()
		}
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// scratchDirs are the writable directories wiped around every program: the ones SANDBOX_SCRATCH_DIRS
// names (comma separated), and the shared memory directory where this is the container's first process.
func scratchDirs(pid int) []string {
	var dirs []string
	for _, d := range strings.Split(os.Getenv(envScratchDirs), ",") {
		if d = strings.TrimSpace(d); d != "" {
			dirs = append(dirs, d)
		}
	}
	if len(dirs) > 0 && pid == 1 {
		dirs = append(dirs, sharedMemory)
	}
	return dirs
}
