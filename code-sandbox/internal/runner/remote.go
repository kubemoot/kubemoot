package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/inputs"
)

// View is one workspace directory as a program sees it: Path holds the folder Thread, "ns/crew/thread"
// (empty for none), and nothing else of the volume.
type View struct {
	Path   string
	Thread string
}

// Call is one program to run in another container: the program, its limits and what it may see.
type Call struct {
	Language string
	Code     string
	// Inputs are the stored results staged as files under inputs/.
	Inputs []inputs.Input
	// Views are the workspace directories the program sees at their own paths, each holding the calling
	// discussion's folder only.
	Views []View
	// Reader selects the reader mode, with its tools directories and the variables a program inherits.
	Reader    bool
	ToolsDir  string
	Env       []string
	Timeout   time.Duration
	MaxOutput int
}

// distinct drops a view of a directory an earlier view already shows: one volume mounted at two paths is
// copied once, and the other container mounts its own volume at both paths too. A directory that cannot be
// examined is kept.
func distinct(views []View) []View {
	var out []View
	seen := map[directory]bool{}
	for _, v := range views {
		var st syscall.Stat_t
		if err := syscall.Stat(v.Path, &st); err == nil {
			d := directory{inode: st.Ino, modified: st.Mtim, changed: st.Ctim}
			if seen[d] {
				continue
			}
			seen[d] = true
		}
		out = append(out, v)
	}
	return out
}

// directory tells one directory from another without its device number: gVisor gives two mounts of one
// volume different device numbers, and the same inode and times.
type directory struct {
	inode             uint64
	modified, changed syscall.Timespec
}

// Remote runs programs in another container.
type Remote interface {
	Run(ctx context.Context, call Call) (Result, error)
}

// views are the views of the workspace directories that exist. A directory that cannot be examined for a
// reason other than being absent stops the run: its discussion's folder could not be copied.
func (r *Runner) views(j job) ([]View, error) {
	var out []View
	for _, dir := range r.WorkspaceDirs {
		info, err := os.Stat(dir)
		switch {
		case errors.Is(err, os.ErrNotExist):
			continue
		case err != nil:
			return nil, fmt.Errorf("the workspace %s cannot be examined, so the program cannot be given its view: %w",
				dir, err)
		case !info.IsDir():
			continue
		}
		out = append(out, View{Path: dir, Thread: j.thread})
	}
	return out, nil
}

// runRemote hands the run to the remote with the view of the workspace the program gets.
func (r *Runner) runRemote(ctx context.Context, language, code string, j job) (Result, error) {
	if _, err := lookupLanguage(language); err != nil {
		return Result{}, err
	}
	views, err := r.views(j)
	if err != nil {
		return Result{}, err
	}
	call := Call{Language: language, Code: code, Inputs: j.inputs, Views: distinct(views),
		Timeout: r.Timeout, MaxOutput: r.MaxOutput}
	if r.Reader != nil {
		call.Reader, call.ToolsDir, call.Env = true, r.Reader.ToolsDir, r.Reader.inherited()
	}
	return r.Remote.Run(ctx, call)
}
