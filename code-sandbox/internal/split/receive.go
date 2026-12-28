package split

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/runner"
)

const (
	// readOnlyDir and readOnlyFile are the modes of the copy, so a write is refused as it is where the
	// folder is mounted read-only.
	readOnlyDir  = 0o555
	readOnlyFile = 0o444
)

// receiver writes the files of a call's tar: inputs into the program's directory, views at their paths.
type receiver struct {
	runDir string
	views  []string
	// folders are the folders of the views, made read-only once everything is written.
	folders []string
	// left is what each view, and the inputs together, may still hold. The sender bounds them too.
	left map[string]*budget
}

// receive creates every view, writes the files of the tar and then makes the views read-only.
func receive(tr *tar.Reader, runDir string, views []string) error {
	rc := &receiver{runDir: runDir, views: views, left: map[string]*budget{}}
	for _, v := range views {
		if err := os.MkdirAll(v, 0o755); err != nil {
			return err
		}
		rc.folders = append(rc.folders, v)
	}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return rc.seal()
		}
		if err != nil {
			return err
		}
		if err := rc.entry(h, tr); err != nil {
			return err
		}
	}
}

func (rc *receiver) entry(h *tar.Header, body io.Reader) error {
	root, rel, mode, err := rc.place(h)
	if err != nil {
		return err
	}
	if err := rc.take(root, h.Size); err != nil {
		return err
	}
	if h.Typeflag == tar.TypeDir {
		rc.folders = append(rc.folders, filepath.Join(root, rel))
		return os.MkdirAll(filepath.Join(root, rel), 0o755)
	}
	return create(filepath.Join(root, rel), body, mode)
}

// take counts an entry against the bound of the root it lands in.
func (rc *receiver) take(root string, size int64) error {
	left, ok := rc.left[root]
	if !ok {
		left = &budget{bytes: maxViewBytes, entries: maxViewEntries}
		if root == rc.runDir {
			left.bytes = int64(runner.MaxTotalBytes)
		}
		rc.left[root] = left
	}
	return left.take(size)
}

// inCanonicalForm reports whether name is a relative path written the one way it can be, with no ".."
// element: "view/0/../../x" would otherwise pass for a local path once cleaned and leave its root.
func inCanonicalForm(name string) bool {
	return filepath.IsLocal(name) && path.Clean(name) == name &&
		!slices.Contains(strings.Split(name, "/"), "..")
}

// place is where an entry goes: its root, its path below it and its mode. A name that would leave its
// root is refused.
func (rc *receiver) place(h *tar.Header) (string, string, fs.FileMode, error) {
	bad := fmt.Errorf("the call holds %q, which is not a file of the call", h.Name)
	name := strings.TrimSuffix(h.Name, "/")
	if !inCanonicalForm(name) {
		return "", "", 0, bad
	}
	if strings.HasPrefix(name, inputsDir) && rc.runDir != "" {
		return rc.runDir, name, 0o600, nil
	}
	rest, isView := strings.CutPrefix(name, viewDir)
	index, rel, ok := strings.Cut(rest, "/")
	i, err := strconv.Atoi(index)
	if !isView || !ok || err != nil || i < 0 || i >= len(rc.views) {
		return "", "", 0, bad
	}
	return rc.views[i], rel, fs.FileMode(h.Mode)&0o111 | readOnlyFile, nil
}

// create writes a new file; it never replaces one. A file that is there already was written for an
// earlier view of this call, by way of a second path of the same volume: everything was wiped before.
func create(dest string, body io.Reader, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = io.Copy(f, body)
	return errors.Join(err, f.Close())
}

// seal makes the folders of the views read-only, the deepest first. A view that is the mount point of its
// volume belongs to the volume and keeps its mode.
func (rc *receiver) seal() error {
	for _, dir := range slices.Backward(rc.folders) {
		err := os.Chmod(dir, readOnlyDir)
		if err != nil && (!slices.Contains(rc.views, dir) || !errors.Is(err, fs.ErrPermission)) {
			return err
		}
	}
	return nil
}
