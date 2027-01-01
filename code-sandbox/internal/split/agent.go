package split

import (
	"archive/tar"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/runner"
)

// Agent is the runner container's side: it runs one call at a time and clears up after each.
type Agent struct {
	key string
	// scratch are the writable directories of the container, wiped around every program.
	scratch []string
	tempDir string
	turn    *gate
	// mu guards cancel, which ends the call that has the turn.
	mu     sync.Mutex
	cancel context.CancelFunc
	// Residue is what outlives a program's processes and files. The zero value names nothing.
	Residue Residue
	// Shield, when set, keeps a program's signals from ending this process.
	Shield *Shield
}

// NewAgent runs the calls that carry key. Programs get their directories under tempDir, and a view must
// lie in one of the scratch directories, which are wiped around every program.
func NewAgent(key, tempDir string, scratch []string) (*Agent, error) {
	if key == "" {
		return nil, errors.New("the runner has no channel key")
	}
	if len(scratch) == 0 {
		return nil, errors.New("the runner has no scratch directory")
	}
	for _, dir := range scratch {
		if !filepath.IsAbs(dir) || filepath.Clean(dir) == "/" {
			return nil, fmt.Errorf("the scratch directory %q is not an absolute path below /", dir)
		}
	}
	return &Agent{key: key, tempDir: tempDir, scratch: scratch, turn: newGate()}, nil
}

// Clear wipes what a program left behind, also one of an earlier life of this container.
func (a *Agent) Clear() error { return errors.Join(wipe(a.scratch), a.Residue.clear()) }

// Stop ends the program that runs, and lets no other start. The runner is to exit once that call is
// answered (Stopped).
func (a *Agent) Stop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.turn.close()
	if a.cancel != nil {
		a.cancel()
	}
}

// Stopped is closed once Stop was called.
func (a *Agent) Stopped() <-chan struct{} { return a.turn.closed }

// stoppable is ctx as Stop can end it. It fails when Stop was already called.
func (a *Agent) stoppable(ctx context.Context) (context.Context, context.CancelFunc, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.turn.isClosed() {
		return nil, nil, errStopping
	}
	ctx, a.cancel = context.WithCancel(ctx)
	return ctx, a.cancel, nil
}

// Handler serves the calls, and a health answer that needs no key.
func (a *Agent) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+healthPath, func(http.ResponseWriter, *http.Request) {
		// Empty on purpose: the health answer is the 200 that net/http sends when nothing is written.
	})
	mux.HandleFunc("POST "+runPath, a.keyed(a.serveRun))
	mux.HandleFunc("POST "+stopPath, a.keyed(func(http.ResponseWriter, *http.Request) { a.Stop() }))
	return mux
}

// keyed serves only the calls that carry the channel key, which no program holds.
func (a *Agent) keyed(serve http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		given, _ := strings.CutPrefix(req.Header.Get(authHeader), authScheme)
		if subtle.ConstantTimeCompare([]byte(given), []byte(a.key)) != 1 {
			http.Error(w, "the call carries no valid channel key", http.StatusUnauthorized)
			return
		}
		serve(w, req)
	}
}

func (a *Agent) serveRun(w http.ResponseWriter, req *http.Request) {
	res, err := a.run(req.Context(), req.Body)
	out := reply{Result: res}
	if err != nil {
		out = reply{Error: err.Error()}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// maxWait is how long a call waits for the program before it, in the server and in the runner. It is the
// tool gateway's timeout of a tool call: after it the caller has given up.
const maxWait = 30 * time.Second

func (a *Agent) run(ctx context.Context, body io.Reader) (res runner.Result, err error) {
	leave, err := a.turn.enter(ctx, maxWait)
	if err != nil {
		return res, err
	}
	defer leave()
	ctx, done, err := a.stoppable(ctx)
	if err != nil {
		return res, err
	}
	defer done()
	if err := a.Clear(); err != nil {
		return res, fmt.Errorf("the program was not run: what an earlier program left could not be cleared: %w", err)
	}
	lower := a.Shield.raise()
	// Every process is gone before the files are, so none can write after the wipe, and before the shield
	// is lowered, so no signal of a program is taken for the kubelet's.
	defer func() {
		err = errors.Join(err, sweep(), a.Clear())
		lower()
	}()
	return a.execute(ctx, body)
}

func (a *Agent) execute(ctx context.Context, body io.Reader) (runner.Result, error) {
	tr := tar.NewReader(body)
	h, err := readHeader(tr)
	if err != nil {
		return runner.Result{}, err
	}
	for _, v := range h.Views {
		if !a.inScratch(v) {
			return runner.Result{}, fmt.Errorf("the program was not run: the workspace directory %s is not "+
				"among the runner's scratch volumes %v", v, a.scratch)
		}
	}
	r := &runner.Runner{Timeout: h.Timeout, MaxOutput: h.MaxOutput, TempDir: a.tempDir}
	if h.Reader {
		r.Reader = &runner.Reader{ToolsDir: h.ToolsDir, Values: h.Env}
	}
	return r.Execute(ctx, h.Language, h.Code, runner.WithPrepare(func(dir string) error {
		if err := receive(tr, dir, h.Views); err != nil {
			return fmt.Errorf("the program was not run: its files could not be written: %w", err)
		}
		// The rest of the body is read so that a caller that leaves now ends the program.
		if _, err := io.Copy(io.Discard, body); err != nil {
			return err
		}
		if ctx.Err() != nil { // the call was ended while its files were written
			return fmt.Errorf("the program was not run: %w", ctx.Err())
		}
		return nil
	}))
}

// inScratch reports whether dir is a scratch directory or below one.
func (a *Agent) inScratch(dir string) bool {
	for _, root := range a.scratch {
		rel, err := filepath.Rel(root, dir)
		if err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}
