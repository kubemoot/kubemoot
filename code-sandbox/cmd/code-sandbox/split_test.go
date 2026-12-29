package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/runner"
	"github.com/kubemoot/kubemoot/code-sandbox/internal/server"
	"github.com/kubemoot/kubemoot/code-sandbox/internal/split"
)

// asMain makes a copy of the test binary run the sandbox's main, as one container of a pod does.
const asMain = "SANDBOX_TEST_AS_MAIN"

// testRunnerAddr is a runner address nothing listens on.
const testRunnerAddr = "127.0.0.1:3999"

// testDeadAddr is the address of a client that no test connects.
const testDeadAddr = "127.0.0.1:1"

func TestMain(m *testing.M) {
	if os.Getenv(asMain) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

// container starts the test binary as the sandbox with args and env, and waits until url answers.
func container(t *testing.T, url string, env []string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(append(os.Environ(), asMain+"=1"), env...)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := http.Get(url)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return cmd
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not answer: %v", url, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The two processes as the pod starts them: a program cannot read the environment, so neither the channel
// key, of the runner or of the server.
func TestAProgramCannotReadTheServersOrTheRunnersEnvironment(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every process")
	}
	runnerAddr, serverAddr := freeAddr(t), freeAddr(t)
	key, callerKey := "the-channel-key", "the-caller-key"
	env := []string{envRunnerAddr + "=" + runnerAddr, envRunnerKey + "=" + key}
	scratch := t.TempDir()
	r := container(t, "http://"+runnerAddr+"/healthz",
		append(env, envScratchDirs+"="+scratch, "SANDBOX_TMPDIR="+scratch), runnerArg)
	_, port, _ := net.SplitHostPort(serverAddr)
	s := container(t, "http://"+serverAddr+"/readyz",
		append(env, envCallerKey+"="+callerKey, "MCP_TRANSPORT=http", "PORT="+port, "SANDBOX_WORKSPACE_DIRS=", "WORKSPACE_DIR="+t.TempDir()+"/none"))
	code := "env; "
	for _, pid := range []int{r.Process.Pid, s.Process.Pid} {
		p := "/proc/" + strconv.Itoa(pid)
		code += "cat " + p + "/environ " + p + "/root/etc/hostname 2>&1; ls " + p + "/cwd/ " + p + "/fd 2>&1; "
	}
	program := &runner.Runner{Timeout: 10 * time.Second, MaxOutput: 1 << 16,
		Remote: split.NewClient(runnerAddr, key)}
	res, err := program.Execute(context.Background(), "bash", code)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Stdout, key) || strings.Contains(res.Stdout, callerKey) ||
		strings.Contains(res.Stdout, envRunnerAddr) {
		t.Fatalf("a program read the channel's settings:\n%s", res.Stdout)
	}
	if n := strings.Count(res.Stdout, "Permission denied"); n < 8 {
		t.Fatalf("want both processes' /proc entries denied, got %d denials:\n%s", n, res.Stdout)
	}
	// The server's MCP endpoint refuses a call from this host, which is the pod's own address.
	resp, err := http.Post("http://"+serverAddr+server.MCPPath, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a call from the pod's own address answered %s", resp.Status)
	}
}

func TestCallsFromThePodsOwnAddressesAreRefused(t *testing.T) {
	own := []string{"127.0.0.1:5", "[::1]:5", "127.0.0.6:5", "169.254.42.1:5", "[fe80::1]:5", "not-an-address"}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			own = append(own, net.JoinHostPort(n.IP.String(), "5"))
		}
	}
	for _, a := range own {
		if !server.FromOwnAddress(a) {
			t.Errorf("%s: want refused", a)
		}
	}
	if server.FromOwnAddress("192.0.2.7:5") {
		t.Error("another pod's address must be served")
	}
	srv := &server.Server{Runner: &runner.Runner{}, Refuse: server.FromOwnAddress}
	handler, err := srv.HTTPHandler()
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{server.MCPPath: http.StatusForbidden, server.HealthPath: http.StatusOK} {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.RemoteAddr = "127.0.0.1:1234"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("%s: status %d, want %d", path, rec.Code, want)
		}
	}
}

func TestReadinessFollowsTheRunner(t *testing.T) {
	remote := split.NewClient(testDeadAddr, "k")
	srv := &server.Server{Runner: &runner.Runner{}}
	guard(srv, remote)
	handler, err := srv.HTTPHandler()
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, server.ReadinessPath, nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestWhichServersRefuseTheirOwnAddresses(t *testing.T) {
	withRunner := split.NewClient(testDeadAddr, "k")
	for _, c := range []struct {
		host   string
		remote *split.Client
		want   bool
	}{{"10.0.0.1", withRunner, true}, {"", withRunner, true}, {"10.0.0.1", nil, false}, {"", nil, false}} {
		t.Setenv("KUBERNETES_SERVICE_HOST", c.host)
		srv := &server.Server{}
		guard(srv, c.remote)
		if (srv.Refuse != nil) != c.want {
			t.Errorf("host %q, runner %t: refuse=%t", c.host, c.remote != nil, srv.Refuse != nil)
		}
	}
}

func TestTheChannelSettings(t *testing.T) {
	cases := []struct{ addr, key, want string }{
		{testRunnerAddr, "k", ""}, {"nonsense", "k", "not host:port"}, {"10.0.0.1:1", "k", "not a loopback"},
		{testDeadAddr, "", "without"},
	}
	for _, c := range cases {
		t.Setenv(envRunnerAddr, c.addr)
		t.Setenv(envRunnerKey, c.key)
		_, _, err := channel()
		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%+v: %v", c, err)
		}
		if _, set := os.LookupEnv(envRunnerKey); set {
			t.Error("the key must leave the environment")
		}
	}
}

func TestOffRunsProgramsHereWithOrWithoutARunner(t *testing.T) {
	for _, addr := range []string{"", testRunnerAddr} {
		t.Setenv(envRunnerAddr, addr)
		for _, transport := range []string{transportHTTP, transportStdio} {
			if c, err := remoteRunner(true, transport); c != nil || err != nil {
				t.Errorf("addr %q, %s: %v %v", addr, transport, c, err)
			}
		}
	}
}

func TestNoRunnerAndNotOffIsRefusedWithBothWaysOut(t *testing.T) {
	t.Setenv(envRunnerAddr, "")
	for _, transport := range []string{transportHTTP, transportStdio} {
		c, err := remoteRunner(false, transport)
		if c != nil || err == nil {
			t.Fatalf("%s: got %v %v", transport, c, err)
		}
		for _, want := range []string{envRunnerAddr, "spec.isolatedExecution", "transport: http",
			"SANDBOX_CONFINEMENT=off"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: the error does not say %q: %v", transport, want, err)
			}
		}
	}
}

func TestARunnerNeedsTheHTTPTransport(t *testing.T) {
	t.Setenv(envRunnerAddr, testRunnerAddr)
	if _, err := remoteRunner(false, transportStdio); err == nil || !strings.Contains(err.Error(), "MCP_TRANSPORT=http") {
		t.Fatalf("stdio with a runner must stop the server, got %v", err)
	}
}

func TestTheLogNamesTheMode(t *testing.T) {
	for r, want := range map[*runner.Runner]string{{}: confinementOff,
		{Remote: split.NewClient(testDeadAddr, "k")}: modeContainer} {
		if got := modeName(r); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestParseConfinement(t *testing.T) {
	for value, want := range map[string]bool{"": false, confinementOff: true} {
		if off, err := parseConfinement(value); err != nil || off != want {
			t.Errorf("%q: off=%t %v", value, off, err)
		}
	}
	for _, value := range []string{"on", "namespaces", "container", "OFF", "false", " off"} {
		_, err := parseConfinement(value)
		if err == nil || !strings.Contains(err.Error(), `"off"`) || !strings.Contains(err.Error(), "unset") {
			t.Errorf("%q: the error must list the valid values, got %v", value, err)
		}
	}
}

// startFails runs the binary as the server with env and returns what it wrote when it exited with a failure.
func startFails(t *testing.T, env ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0])
	cmd.Env = append(append(os.Environ(), asMain+"=1", envRunnerAddr+"=", "MCP_TRANSPORT=http"), env...)
	out, err := cmd.CombinedOutput()
	if err == nil || ctx.Err() != nil {
		t.Fatalf("the server should stop at start: %v\n%s", err, out)
	}
	return string(out)
}

func TestTheServerDoesNotStartWithoutAWayToRunPrograms(t *testing.T) {
	if out := startFails(t, envConfinement+"="); !strings.Contains(out, "no runner container is configured") {
		t.Errorf("got %s", out)
	}
	if out := startFails(t, envConfinement+"=on"); !strings.Contains(out, `"on" is not valid`) {
		t.Errorf("got %s", out)
	}
}

func TestATemporarySizeThatIsNotASizeStopsTheServer(t *testing.T) {
	out := startFails(t, envConfinement+"="+confinementOff, "SANDBOX_TMP_SIZE=lots")
	if !strings.Contains(out, `SANDBOX_TMP_SIZE="lots" is not a size`) {
		t.Errorf("got %s", out)
	}
}

func TestATemporarySizeLetsTheServerStart(t *testing.T) {
	addr := freeAddr(t)
	_, port, _ := net.SplitHostPort(addr)
	container(t, "http://"+addr+server.ReadinessPath, []string{envRunnerAddr + "=",
		envConfinement + "=" + confinementOff, "SANDBOX_TMP_SIZE=256m", "MCP_TRANSPORT=http", "PORT=" + port})
}

func TestTheTerminationMessageIsWrittenOnlyWhereTheFileExists(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "termination-log")
	writeTermination(path, "why")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a missing file must not be made: %v", err)
	}
	if err := os.WriteFile(path, []byte("an older, longer message"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeTermination(path, "why")
	if got, err := os.ReadFile(path); err != nil || string(got) != "why" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestValidSize(t *testing.T) {
	for _, ok := range []string{"1", "256m", "2G", "4k"} {
		if !validSize(ok) {
			t.Errorf("%q should be a size", ok)
		}
	}
	for _, bad := range []string{"", "m", "1m,uid=0", "-1", "1.5g"} {
		if validSize(bad) {
			t.Errorf("%q should not be a size", bad)
		}
	}
}

func TestScratchDirs(t *testing.T) {
	t.Setenv(envScratchDirs, "")
	if got := scratchDirs(1); got != nil {
		t.Fatalf("none named: %v", got)
	}
	t.Setenv(envScratchDirs, " /a, /b ")
	if got := strings.Join(scratchDirs(1), ","); got != "/a,/b,/dev/shm" {
		t.Fatalf("first process: %s", got)
	}
	if got := strings.Join(scratchDirs(7), ","); got != "/a,/b" {
		t.Fatalf("not the first process: %s", got)
	}
}

// Where programs run in their own container the MCP endpoint takes the caller key and nothing else, from
// any address; the health paths take none.
func TestTheMCPEndpointTakesOnlyTheCallerKey(t *testing.T) {
	t.Setenv(envCallerKey, "the-caller-key")
	remote := split.NewClient(testDeadAddr, "k")
	srv := &server.Server{Runner: &runner.Runner{}}
	guard(srv, remote)
	if os.Getenv(envCallerKey) != "" {
		t.Error("the caller key stayed in the environment")
	}
	handler, err := srv.HTTPHandler()
	if err != nil {
		t.Fatal(err)
	}
	status := func(path, authorization string) int {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
		req.RemoteAddr = "192.0.2.7:1234" // another pod: a second replica, or a Service's way back
		req.Header.Set("Authorization", authorization)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	for _, authorization := range []string{"", "Bearer ", "Bearer wrong", "the-caller-key", "Bearer the-caller-key-and-more"} {
		if got := status(server.MCPPath, authorization); got != http.StatusUnauthorized {
			t.Errorf("%q: status %d, want 401", authorization, got)
		}
	}
	if got := status(server.MCPPath, "Bearer the-caller-key"); got == http.StatusUnauthorized || got == http.StatusForbidden {
		t.Errorf("the right key: status %d", got)
	}
	if got := status(server.HealthPath, ""); got != http.StatusOK {
		t.Errorf("health: status %d", got)
	}
}

func TestARunnerWithoutACallerKeyStopsTheServer(t *testing.T) {
	t.Setenv(envRunnerAddr, testRunnerAddr)
	t.Setenv(envRunnerKey, "k")
	t.Setenv(envCallerKey, "")
	if _, err := remoteRunner(false, transportHTTP); err == nil || !strings.Contains(err.Error(), envCallerKey) {
		t.Fatalf("got %v", err)
	}
}

func TestOnlyAContainersFirstProcessTakesItsResidue(t *testing.T) {
	t.Setenv(envScratchDirs, t.TempDir())
	for pid, want := range map[int]split.Residue{1: split.ContainerResidue, 2: {}} {
		agent, err := newAgent("key", pid)
		if err != nil {
			t.Fatal(err)
		}
		if agent.Residue != want {
			t.Errorf("pid %d: residue %+v, want %+v", pid, agent.Residue, want)
		}
	}
}

func TestTheServersStopEndsTheRunner(t *testing.T) {
	t.Setenv(envScratchDirs, t.TempDir())
	agent, err := newAgent("key", 2)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- serveAgent(context.Background(), agent, ln) }()

	srv := &server.Server{Runner: &runner.Runner{}}
	guard(srv, split.NewClient(ln.Addr().String(), "key"))
	front, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, terminate := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- serveListener(ctx, srv, front) }()
	terminate()

	for name, done := range map[string]chan error{"server": stopped, "runner": served} {
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("the %s did not end", name)
		}
	}
}

func TestASignalBetweenProgramsEndsTheRunnerAtOnce(t *testing.T) {
	t.Setenv(envScratchDirs, t.TempDir())
	agent, err := newAgent("key", 2)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, signalled := context.WithCancel(context.Background())
	signalled()
	if err := serveAgent(ctx, agent, ln); err != nil {
		t.Fatal(err)
	}
}
