// Package runner executes a short program in a fresh temporary directory and
// returns its output. Each run gets no stdin (a read returns end of input at
// once), a HOME inside the temporary directory, a bounded amount of captured
// output, and a time limit after which the program's whole process group is
// killed, so nothing it started outlives the call.
package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/inputs"
)

// Language says how to run and how to syntax-check a source file.
type Language struct {
	Ext   string
	Run   []string
	Check []string
}

const bash = "bash"

// pythonCheck compiles the file without running it or writing bytecode.
const pythonCheck = "import sys; compile(open(sys.argv[1]).read(), sys.argv[1], 'exec')"

// Languages are the languages the sandbox runs.
var Languages = map[string]Language{
	"python": {Ext: ".py", Run: []string{"python3"}, Check: []string{"python3", "-c", pythonCheck}},
	bash:     {Ext: ".sh", Run: []string{bash}, Check: []string{bash, "-n"}},
}

// Names lists the supported languages in a stable order.
func Names() []string {
	names := make([]string, 0, len(Languages))
	for name := range Languages {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Result is what one run produced.
type Result struct {
	Stdout    string
	Stderr    string
	ExitCode  int
	Duration  time.Duration
	TimedOut  bool
	Truncated bool
}

// Runner holds the limits every run shares.
type Runner struct {
	Timeout   time.Duration
	MaxOutput int
	// TempDir is where each run's directory is created; empty means the OS default.
	TempDir string
	// WorkspaceDirs are the workspace volume's mount paths. With a Remote, a program sees the calling
	// discussion's own folder at each that exists, or an empty one. Without one, programs run in this
	// container and see the whole volume.
	WorkspaceDirs []string
	// Reader turns on reader mode (see Reader); nil is the compute mode, whose programs get the
	// base environment only.
	Reader *Reader

	// Remote runs a program in another container that never mounts the workspace; nil runs it here.
	// Only Execute uses it: a syntax check runs no code and stays here.
	Remote Remote
}

// Option adjusts one run.
type Option func(*job)

type job struct {
	inputs  []inputs.Input
	thread  string
	prepare func(dir string) error
}

// WithInputs stages stored results as files under inputs/ in the program's directory.
func WithInputs(in []inputs.Input) Option { return func(j *job) { j.inputs = in } }

// WithThread names the discussion the program runs for, as "{namespace}/{crew}/{thread}/". Its folder
// of the workspace is what a program in the runner container sees in place of the whole workspace.
func WithThread(prefix string) Option { return func(j *job) { j.thread = prefix } }

// WithPrepare calls prepare on the program's directory before the program starts; an error stops the run.
func WithPrepare(prepare func(dir string) error) Option {
	return func(j *job) { j.prepare = prepare }
}

// Execute runs code in the given language.
func (r *Runner) Execute(ctx context.Context, language, code string, opts ...Option) (Result, error) {
	j := job{}
	for _, o := range opts {
		o(&j)
	}
	if r.Remote != nil {
		return r.runRemote(ctx, language, code, j)
	}
	return r.withSource(ctx, language, code, func(l Language) []string { return l.Run }, j)
}

// Validate syntax-checks code in the given language without running it.
func (r *Runner) Validate(ctx context.Context, language, code string) (Result, error) {
	return r.withSource(ctx, language, code, func(l Language) []string { return l.Check }, job{})
}

func (r *Runner) withSource(
	ctx context.Context, language, code string, argv func(Language) []string, j job,
) (Result, error) {
	lang, err := lookupLanguage(language)
	if err != nil {
		return Result{}, err
	}
	dir, err := os.MkdirTemp(r.TempDir, "code-sandbox-")
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	file := filepath.Join(dir, "main"+lang.Ext)
	if err := os.WriteFile(file, []byte(code), 0o600); err != nil {
		return Result{}, err
	}
	if err := prepare(ctx, dir, j); err != nil {
		return Result{}, err
	}
	cmdline := append(append([]string{}, argv(lang)...), file)
	return r.run(ctx, cmdline, dir)
}

func lookupLanguage(language string) (Language, error) {
	lang, ok := Languages[language]
	if !ok {
		return Language{}, fmt.Errorf("unsupported language %q; use one of %v", language, Names())
	}
	return lang, nil
}

// prepare stages the inputs into dir and runs the job's own preparation.
func prepare(ctx context.Context, dir string, j job) error {
	if err := stage(ctx, dir, j.inputs); err != nil {
		return err
	}
	if j.prepare != nil {
		return j.prepare(dir)
	}
	return nil
}

// MaxInputBytes and MaxTotalBytes cap one staged input and all the inputs of one run.
const (
	MaxInputBytes = 64 << 20
	MaxTotalBytes = 256 << 20
)

// stage copies each input to inputs/<name> in the run directory, which the program reads as a file.
func stage(ctx context.Context, dir string, in []inputs.Input) error {
	budget := int64(MaxTotalBytes)
	for _, i := range in {
		if !filepath.IsLocal(i.Name) {
			return fmt.Errorf("input %q is not a plain name", i.Name)
		}
		dest := filepath.Join(dir, "inputs", i.Name)
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return err
		}
		n, err := copyFile(ctx, i.File, dest, min(int64(MaxInputBytes), budget))
		if err != nil {
			return fmt.Errorf("input %q: %w", i.Name, err)
		}
		budget -= n
	}
	return nil
}

// copyFile copies an input that was opened and checked as a regular file, and fails past limit bytes or
// when ctx ends. The destination is never a link.
func copyFile(ctx context.Context, from *os.File, dest string, limit int64) (int64, error) {
	info, err := from.Stat()
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, errors.New("not a regular file")
	}
	if info.Size() > limit {
		return 0, fmt.Errorf("is %d bytes; the limit is %d (per input %d, all inputs %d)",
			info.Size(), limit, MaxInputBytes, MaxTotalBytes)
	}
	to, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(to, io.LimitReader(ctxReader{ctx, from}, limit+1))
	if cerr := to.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > limit {
		err = fmt.Errorf("grew past the limit of %d bytes", limit)
	}
	return n, err
}

// ctxReader stops a copy when its context ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func (r *Runner) run(ctx context.Context, argv []string, dir string) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()

	stdout := &cappedBuffer{max: r.MaxOutput}
	stderr := &cappedBuffer{max: r.MaxOutput}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = r.environment(dir)
	cmd.Stdin = nil // os/exec connects the null device: a read sees end of input
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killGroup(cmd) }
	// A background child that keeps stdout open gets this long before the pipes close.
	cmd.WaitDelay = 250 * time.Millisecond

	start := time.Now()
	err := cmd.Run()
	_ = killGroup(cmd) // background children of a finished program
	res := Result{
		ExitCode:  exitCode(cmd),
		Stdout:    stdout.String(),
		Stderr:    stderr.String(),
		Duration:  time.Since(start),
		TimedOut:  errors.Is(ctx.Err(), context.DeadlineExceeded),
		Truncated: stdout.truncated || stderr.truncated,
	}
	return exitStatus(res, err)
}

// exitStatus fills in the exit code. A program that ran and failed is a result,
// not an error; only a program that could not start is an error.
func exitStatus(res Result, err error) (Result, error) {
	var exitErr *exec.ExitError
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		return res, nil
	case errors.As(err, &exitErr):
		res.ExitCode = exitErr.ExitCode()
		return res, nil
	case res.TimedOut:
		res.ExitCode = -1
		return res, nil
	default:
		return res, err
	}
}

func exitCode(cmd *exec.Cmd) int {
	if cmd.ProcessState == nil {
		return 0
	}
	return cmd.ProcessState.ExitCode()
}

func killGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

func environment(home string) []string {
	path := os.Getenv("PATH")
	if path == "" {
		path = "/usr/local/bin:/usr/bin:/bin"
	}
	env := []string{
		"PATH=" + path,
		"HOME=" + home,
		"LANG=C.UTF-8",
		"PYTHONDONTWRITEBYTECODE=1",
		"PYTHONUNBUFFERED=1",
	}
	// An interpreter built as a shared library finds libpython through this.
	if libs := os.Getenv("LD_LIBRARY_PATH"); libs != "" {
		env = append(env, "LD_LIBRARY_PATH="+libs)
	}
	return env
}

// cappedBuffer keeps the first max bytes written and notes that more arrived.
type cappedBuffer struct {
	buf       []byte
	max       int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	room := b.max - len(b.buf)
	if b.max <= 0 || len(p) <= room {
		b.buf = append(b.buf, p...)
		return len(p), nil
	}
	if room > 0 {
		b.buf = append(b.buf, p[:room]...)
	}
	b.truncated = true
	return len(p), nil
}

func (b *cappedBuffer) String() string { return string(b.buf) }
