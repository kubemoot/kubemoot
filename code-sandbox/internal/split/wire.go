// Package split runs programs in a second container of the pod, which never mounts the workspace.
//
// The server container holds the workspace. For each call it streams to the runner container, over the
// pod's loopback, a tar of the program, the inputs it named and a copy of the calling discussion's folder
// under each workspace directory (Client). The runner writes the copy at the same paths in its own scratch
// volumes, runs the program, kills every process it left and wipes the scratch before the next call (Agent).
// Containers of a pod have their own mounts and process lists, so the program has no path to the
// workspace or to the server's processes, and needs no namespace of its own.
package split

import (
	"archive/tar"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/runner"
)

const (
	runPath    = "/run"
	stopPath   = "/stop"
	healthPath = "/healthz"
	headerName = "call.json"
	inputsDir  = "inputs/"
	viewDir    = "view/"
	authHeader = "Authorization"
	authScheme = "Bearer "
)

// header is the first entry of a call's tar: everything but the files.
type header struct {
	Language  string        `json:"language"`
	Code      string        `json:"code"`
	Views     []string      `json:"views,omitempty"`
	Reader    bool          `json:"reader,omitempty"`
	ToolsDir  string        `json:"toolsDir,omitempty"`
	Env       []string      `json:"env,omitempty"`
	Timeout   time.Duration `json:"timeout"`
	MaxOutput int           `json:"maxOutput"`
}

// reply is what the runner answers: the run's result, or why there is none.
type reply struct {
	Result runner.Result `json:"result"`
	Error  string        `json:"error,omitempty"`
}

func headerOf(call runner.Call) header {
	h := header{Language: call.Language, Code: call.Code, Reader: call.Reader, ToolsDir: call.ToolsDir,
		Env: call.Env, Timeout: call.Timeout, MaxOutput: call.MaxOutput}
	for _, v := range call.Views {
		h.Views = append(h.Views, v.Path)
	}
	return h
}

func writeHeader(tw *tar.Writer, h header) error {
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: headerName, Mode: 0o600, Size: int64(len(b))}); err != nil {
		return err
	}
	_, err = tw.Write(b)
	return err
}

// maxHeaderBytes bounds the header: the program's code and a few settings.
const maxHeaderBytes = 8 << 20

func readHeader(tr *tar.Reader) (header, error) {
	var h header
	first, err := tr.Next()
	if err != nil || first.Name != headerName {
		return h, fmt.Errorf("the call has no %s: %v", headerName, err)
	}
	if err := json.NewDecoder(io.LimitReader(tr, maxHeaderBytes)).Decode(&h); err != nil {
		return h, fmt.Errorf("the call's %s: %w", headerName, err)
	}
	return h, nil
}
