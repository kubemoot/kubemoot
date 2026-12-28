package runner

import (
	"context"
	"syscall"
	"time"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/confine"
	"github.com/kubemoot/kubemoot/code-sandbox/internal/inputs"
)

// Call is one program to run in another container: the program, its limits and what it may see.
type Call struct {
	Language string
	Code     string
	// Inputs are the stored results staged as files under inputs/.
	Inputs []inputs.Input
	// Views are the workspace directories the program sees at their own paths, each holding the calling
	// discussion's folder only.
	Views []confine.Mount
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
func distinct(views []confine.Mount) []confine.Mount {
	var out []confine.Mount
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

// runRemote hands the run to the remote with the view this runner would have given the program here.
func (r *Runner) runRemote(ctx context.Context, language, code string, j job) (Result, error) {
	if _, err := lookupLanguage(language); err != nil {
		return Result{}, err
	}
	views, err := r.mounts(j)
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
