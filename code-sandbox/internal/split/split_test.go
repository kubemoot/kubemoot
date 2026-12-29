package split

import (
	"archive/tar"
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/inputs"
	"github.com/kubemoot/kubemoot/code-sandbox/internal/runner"
)

const (
	testKey = "channel-key"
	threadA = "ns/crew/thread-a/"
	mine    = "k8s-config/001-resources_get"
	langSh  = "bash"
)

func TestMain(m *testing.M) {
	// Programs' orphans must become children of the test process, as they do of the runner.
	if err := AdoptOrphans(); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

// pod is a server's workspace and a runner with its own scratch, as two containers have them. The
// view's path is the same string on both sides: the client is told to read the source from another root.
type pod struct {
	client  *Client
	server  *runner.Runner
	agent   *Agent
	ws      string // the workspace path a program sees, in the runner's scratch
	scratch string
	tmp     string
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newPod(t *testing.T) *pod {
	t.Helper()
	base := t.TempDir()
	p := &pod{scratch: filepath.Join(base, "kubemoot"), tmp: filepath.Join(base, "tmp")}
	p.ws = filepath.Join(p.scratch, "workspace")
	for _, dir := range []string{p.scratch, p.tmp} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	agent, err := NewAgent(testKey, p.tmp, []string{p.scratch, p.tmp})
	if err != nil {
		t.Fatal(err)
	}
	p.agent = agent
	ts := httptest.NewServer(agent.Handler())
	t.Cleanup(ts.Close)
	t.Cleanup(func() { _ = wipe(agent.scratch) })
	p.client = NewClient(strings.TrimPrefix(ts.URL, "http://"), testKey)
	p.server = &runner.Runner{Timeout: 20 * time.Second, MaxOutput: 4096, Remote: p.client}
	return p
}

// workspace gives the server a workspace with one result for each of two discussions, which the runner
// shows at p.ws.
func (p *pod) workspace(t *testing.T) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "workspace")
	put(t, filepath.Join(src, threadA, mine), "mine\n")
	put(t, filepath.Join(src, "ns/crew/thread-b", mine), "other discussion\n")
	p.server.WorkspaceDirs = []string{src}
	p.client.seenAt = func(string) string { return p.ws }
	return src
}

func (p *pod) run(t *testing.T, language, code string, opts ...runner.Option) runner.Result {
	t.Helper()
	res, err := p.server.Execute(context.Background(), language, code, opts...)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return res
}

func TestARunReturnsWhatTheProgramPrinted(t *testing.T) {
	p := newPod(t)
	res := p.run(t, "python", "import sys\nprint('out')\nprint('err', file=sys.stderr)\nsys.exit(3)")
	if res.Stdout != "out\n" || res.Stderr != "err\n" || res.ExitCode != 3 || res.TimedOut || res.Duration <= 0 {
		t.Fatalf("got %+v", res)
	}
}

func TestTheViewHoldsOnlyThisDiscussionAtTheWorkspacePathAndIsReadOnly(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes to read-only files")
	}
	p := newPod(t)
	src := p.workspace(t)
	code := "cd " + p.ws + " && find . | sort && cat " + mine + "; " +
		"echo x >> " + mine + " || echo refused-append; : > k8s-config/new || echo refused-create; " +
		": > forged || echo refused-root; test -e ns || echo no-other"
	res := p.run(t, langSh, code, runner.WithThread(threadA))
	want := ".\n./k8s-config\n./" + mine + "\nmine\nrefused-append\nrefused-create\nrefused-root\nno-other\n"
	if res.Stdout != want {
		t.Fatalf("program saw:\n%s(%s)\nwant:\n%s", res.Stdout, res.Stderr, want)
	}
	if b, _ := os.ReadFile(filepath.Join(src, threadA, mine)); string(b) != "mine\n" {
		t.Fatalf("the stored result changed: %q", b)
	}
	if _, err := os.Stat(p.ws); !os.IsNotExist(err) {
		t.Fatalf("the view must be gone after the run: %v", err)
	}
}

func TestNoDiscussionOrALinkedFolderGivesAnEmptyView(t *testing.T) {
	p := newPod(t)
	src := p.workspace(t)
	if err := os.Symlink(filepath.Join(src, "ns/crew/thread-b"), filepath.Join(src, "ns/crew/linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(src, "ns/crew/thread-b", mine), filepath.Join(src, threadA, "planted")); err != nil {
		t.Fatal(err)
	}
	for thread, want := range map[string]string{"": "", "ns/crew/linked/": "", "ns/crew/missing/": "",
		threadA: "k8s-config\n"} {
		res := p.run(t, langSh, "ls -A "+p.ws, runner.WithThread(thread))
		if res.Stdout != want || res.ExitCode != 0 {
			t.Errorf("thread %q: got %+v, want %q", thread, res, want)
		}
	}
}

func TestInputsArriveAsFiles(t *testing.T) {
	p := newPod(t)
	src := p.workspace(t)
	in, err := inputs.Resolver{Roots: []string{src}}.Resolve(threadA, []string{mine})
	if err != nil {
		t.Fatal(err)
	}
	defer inputs.Close(in)
	res := p.run(t, langSh, "cat inputs/"+mine+"; echo $HOME | grep -c code-sandbox-", runner.WithInputs(in))
	if res.Stdout != "mine\n1\n" {
		t.Fatalf("got %+v", res)
	}
}

func TestTimeoutAndOutputCapHoldInTheRunner(t *testing.T) {
	p := newPod(t)
	p.server.MaxOutput = 10
	res := p.run(t, langSh, "printf '%100s' x")
	if len(res.Stdout) != 10 || !res.Truncated {
		t.Fatalf("got %+v", res)
	}
	p.server.Timeout = 300 * time.Millisecond
	res = p.run(t, langSh, "sleep 30")
	if !res.TimedOut {
		t.Fatalf("got %+v", res)
	}
}

func TestNothingOfAProgramIsLeftForTheNext(t *testing.T) {
	p := newPod(t)
	p.workspace(t)
	first := "setsid sleep 60 >/dev/null 2>&1 & echo $!; echo left > " + p.tmp + "/left; " +
		"echo left > " + p.scratch + "/left; mkdir -p " + p.tmp + "/d/e; echo x > " + p.tmp + "/d/e/f; " +
		"chmod 0 " + p.tmp + "/d/e " + p.tmp + "/d"
	res := p.run(t, langSh, first, runner.WithThread(threadA))
	pid, err := strconv.Atoi(strings.TrimSpace(res.Stdout))
	if err != nil {
		t.Fatalf("got %+v", res)
	}
	res = p.run(t, langSh, "test -d /proc/"+strconv.Itoa(pid)+" && echo alive; ls "+p.scratch+"/left "+p.tmp+"/d "+
		p.tmp+"/left 2>/dev/null; true")
	if res.Stdout != "" {
		t.Fatalf("an earlier program left: %q", res.Stdout)
	}
}

func TestACallWithoutTheKeyIsRefused(t *testing.T) {
	p := newPod(t)
	for _, key := range []string{"", "wrong"} {
		p.client.key = key
		_, err := p.server.Execute(context.Background(), langSh, "echo ran")
		if err == nil || !strings.Contains(err.Error(), "refused the call") {
			t.Errorf("key %q: got %v", key, err)
		}
	}
	rec := httptest.NewRecorder()
	p.agent.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, runPath, nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("no header: status %d", rec.Code)
	}
}

func TestAnUnreachableRunnerIsAnErrorThatNamesIt(t *testing.T) {
	r := &runner.Runner{Timeout: time.Second, MaxOutput: 10, Remote: NewClient("127.0.0.1:1", testKey)}
	_, err := r.Execute(context.Background(), langSh, "true")
	if err == nil || !strings.Contains(err.Error(), "runner at 127.0.0.1:1 could not be reached") {
		t.Fatalf("got %v", err)
	}
	if err := r.Remote.(*Client).Ready(context.Background()); err == nil {
		t.Fatal("an unreachable runner is not ready")
	}
	p := newPod(t)
	if err := p.client.Ready(context.Background()); err != nil {
		t.Fatalf("ready: %v", err)
	}
}

func TestAWorkspaceDirectoryTheRunnerCannotWriteStopsTheRun(t *testing.T) {
	p := newPod(t)
	p.workspace(t)
	p.client.seenAt = func(string) string { return filepath.Join(filepath.Dir(p.scratch), "elsewhere") }
	_, err := p.server.Execute(context.Background(), langSh, "echo ran", runner.WithThread(threadA))
	if err == nil || !strings.Contains(err.Error(), "not among the runner's scratch volumes") {
		t.Fatalf("got %v", err)
	}
}

func TestAnOversizedDiscussionFolderIsAClearError(t *testing.T) {
	p := newPod(t)
	src := p.workspace(t)
	big := filepath.Join(src, threadA, "big")
	put(t, big, "")
	if err := os.Truncate(big, maxViewBytes+1); err != nil {
		t.Fatal(err)
	}
	_, err := p.server.Execute(context.Background(), langSh, "echo ran", runner.WithThread(threadA))
	if err == nil || !strings.Contains(err.Error(), "too large to give a program") {
		t.Fatalf("got %v", err)
	}
	left := &budget{bytes: 10, entries: 1}
	if err := left.take(1); err != nil {
		t.Fatal(err)
	}
	if err := left.take(0); err == nil {
		t.Fatal("the entry bound must hold")
	}
}

func TestProgramsRunOneAtATime(t *testing.T) {
	p := newPod(t)
	mark := filepath.Join(t.TempDir(), "mark")
	code := "test -e " + mark + " && echo overlap; touch " + mark + "; sleep 0.05; rm " + mark
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := p.server.Execute(context.Background(), langSh, code)
			if err != nil || res.Stdout != "" {
				t.Errorf("got %+v, %v", res, err)
			}
		}()
	}
	wg.Wait()
}

func TestTheWaitForATurnIsBounded(t *testing.T) {
	g := newGate()
	leave, err := g.enter(context.Background(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.enter(context.Background(), 10*time.Millisecond); err == nil ||
		!strings.Contains(err.Error(), "still running another program") {
		t.Errorf("past the limit: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := g.enter(ctx, time.Minute); err == nil || !strings.Contains(err.Error(), "the call ended") {
		t.Errorf("a caller that left: %v", err)
	}
	g.waiting.Store(maxWaiting)
	if _, err := g.enter(context.Background(), time.Minute); err != errBusy {
		t.Errorf("a full queue: %v", err)
	}
	g.waiting.Store(0)
	leave()
	if leave, err = g.enter(context.Background(), time.Second); err != nil {
		t.Fatal(err)
	}
	leave()
}

func TestReaderModeInTheRunner(t *testing.T) {
	p := newPod(t)
	tools := t.TempDir()
	put(t, filepath.Join(tools, "tool-a"), "#!/bin/sh\necho from-the-tool\n")
	if err := os.Chmod(filepath.Join(tools, "tool-a"), fs.FileMode(0o755)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PROMETHEUS_URL", "http://prom:9090")
	t.Setenv("LOKI_URL", "http://loki:3100")
	t.Setenv("SERVER_ONLY", "secret")
	p.server.Reader = &runner.Reader{ToolsDir: tools, Env: []string{"LOKI_URL"}}
	call := runner.Call{Reader: true, ToolsDir: tools, Env: []string{"LOKI_URL=http://from-the-server"}}
	if h := headerOf(call); !h.Reader || h.ToolsDir != tools || len(h.Env) != 1 {
		t.Fatalf("the call must carry the reader settings: %+v", h)
	}
	res := p.run(t, langSh, "tool-a; echo $PROMETHEUS_URL $LOKI_URL")
	if res.Stdout != "from-the-tool\nhttp://prom:9090 http://loki:3100\n" {
		t.Fatalf("got %+v", res)
	}
}

// descriptors are the targets of this process's descriptors above stderr: those it opened itself (closed
// on exec) and those it was started with.
func descriptors(t *testing.T) (opened, inherited map[string]bool) {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	opened, inherited = map[string]bool{}, map[string]bool{}
	for _, e := range entries {
		fd, err := strconv.Atoi(e.Name())
		if err != nil || fd < 3 {
			continue
		}
		target, linkErr := os.Readlink("/proc/self/fd/" + e.Name())
		flags, flagErr := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		switch {
		case linkErr != nil || flagErr != nil: // closed since it was listed
		case flags&unix.FD_CLOEXEC != 0:
			opened[target] = true
		default:
			inherited[target] = true
		}
	}
	return opened, inherited
}

// The runner holds its listener, the call's connection and the call's files while a program runs. The
// program gets none of them. What the test process was itself started with is not the runner's.
func TestARunnerProgramHoldsOnlyItsStandardDescriptors(t *testing.T) {
	p := newPod(t)
	signals := t.TempDir()
	listed, release := filepath.Join(signals, "listed"), filepath.Join(signals, "release")
	code := "import os, time\n" +
		"for fd in range(3, 256):\n" +
		"    try:\n        print(os.readlink('/proc/self/fd/%d' % fd), flush=True)\n" +
		"    except OSError:\n        pass\n" +
		"open('" + listed + "', 'w').close()\n" +
		"while not os.path.exists('" + release + "'):\n    time.sleep(0.01)\n"
	done := make(chan runner.Result, 1)
	go func() {
		res, err := p.server.Execute(context.Background(), "python", code)
		if err != nil {
			t.Error(err)
		}
		done <- res
	}()
	waitFor(t, "the program's listing", func() bool { return exists(listed) })
	opened, inherited := descriptors(t)
	put(t, release, "")
	res := <-done
	if res.ExitCode != 0 || len(opened) == 0 {
		t.Fatalf("the check saw nothing to compare: opened %v, %+v", opened, res)
	}
	for _, target := range strings.Fields(res.Stdout) {
		if opened[target] && !inherited[target] {
			t.Errorf("the program holds the runner's descriptor %s", target)
		}
	}
}

func TestNewAgentRefusesWhatItCannotRunSafely(t *testing.T) {
	for name, args := range map[string]struct {
		key     string
		scratch []string
	}{"no key": {"", []string{"/x"}}, "no scratch": {"k", nil}, "the root": {"k", []string{"/"}},
		"relative": {"k", []string{"x"}}} {
		if _, err := NewAgent(args.key, "", args.scratch); err == nil {
			t.Errorf("%s: want a refusal", name)
		}
	}
}

func TestEntriesOutsideTheCallAreRefused(t *testing.T) {
	rc := &receiver{runDir: "/run", views: []string{"/v"}}
	for _, name := range []string{"../x", "/etc/passwd", "view/1/x", "view/x/y", "view/0", "other"} {
		if _, _, _, err := rc.place(tarHeader(name)); err == nil {
			t.Errorf("%q: want a refusal", name)
		}
	}
}

// A realistic large folder: 50 MiB in 2000 files. The time of the copy is logged.
func TestCopyingALargeDiscussionFolder(t *testing.T) {
	if testing.Short() {
		t.Skip("writes 100 MiB")
	}
	p := newPod(t)
	src := p.workspace(t)
	body := strings.Repeat("x", 25<<10)
	for i := range 2000 {
		put(t, filepath.Join(src, threadA, "agent-"+strconv.Itoa(i%10), strconv.Itoa(i)), body)
	}
	start := time.Now()
	res := p.run(t, langSh, "find "+p.ws+" -type f | wc -l", runner.WithThread(threadA))
	t.Logf("2001 files, 50 MiB: copied, run and cleared in %s", time.Since(start))
	if strings.TrimSpace(res.Stdout) != "2001" {
		t.Fatalf("got %+v", res)
	}
}

func tarHeader(name string) *tar.Header { return &tar.Header{Name: name} }

// One workspace volume at two paths, as the operator mounts it at its old and new name: the program sees
// the folder at both, and a second path that shows the same volume does not fail the copy.
func TestAWorkspaceAtTwoPathsIsSeenAtBoth(t *testing.T) {
	p := newPod(t)
	src := p.workspace(t)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(src, alias); err != nil {
		t.Fatal(err)
	}
	p.server.WorkspaceDirs = []string{src, alias}
	res := p.run(t, langSh, "cat "+p.ws+"/"+mine, runner.WithThread(threadA))
	if res.Stdout != "mine\n" {
		t.Fatalf("got %+v", res)
	}
	// Two views that land in one directory, as two mounts of one volume in the runner do.
	p.server.WorkspaceDirs = []string{src, copyOf(t)}
	res = p.run(t, langSh, "cat "+p.ws+"/"+mine, runner.WithThread(threadA))
	if res.Stdout != "mine\n" {
		t.Fatalf("got %+v", res)
	}
}

// copyOf is another directory with the same discussion folder.
func copyOf(t *testing.T) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "copy")
	put(t, filepath.Join(dst, threadA, mine), "mine\n")
	return dst
}
