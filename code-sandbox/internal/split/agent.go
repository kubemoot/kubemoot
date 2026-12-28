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

// Handler serves the calls, and a health answer that needs no key.
func (a *Agent) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+healthPath, func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("POST "+runPath, a.serveRun)
	return mux
}

func (a *Agent) serveRun(w http.ResponseWriter, req *http.Request) {
	given, _ := strings.CutPrefix(req.Header.Get(authHeader), authScheme)
	if subtle.ConstantTimeCompare([]byte(given), []byte(a.key)) != 1 {
		http.Error(w, "the call carries no valid channel key", http.StatusUnauthorized)
		return
	}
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
	r := &runner.Runner{Timeout: h.Timeout, MaxOutput: h.MaxOutput, TempDir: a.tempDir, Unconfined: true}
	if h.Reader {
		r.Reader = &runner.Reader{ToolsDir: h.ToolsDir, Values: h.Env}
	}
	return r.Execute(ctx, h.Language, h.Code, runner.WithPrepare(func(dir string) error {
		if err := receive(tr, dir, h.Views); err != nil {
			return fmt.Errorf("the program was not run: its files could not be written: %w", err)
		}
		// The rest of the body is read so that a caller that leaves now ends the program.
		_, err := io.Copy(io.Discard, body)
		return err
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
