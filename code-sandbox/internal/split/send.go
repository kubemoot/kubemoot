package split

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/confine"
	"github.com/kubemoot/kubemoot/code-sandbox/internal/inputs"
	"github.com/kubemoot/kubemoot/code-sandbox/internal/runner"
)

// The bounds of one call's copy of a discussion's folders.
const (
	maxViewBytes   = 256 << 20
	maxViewEntries = 20000
)

// budget is what is left of a bound on bytes and entries.
type budget struct {
	bytes   int64
	entries int
}

// ErrViewTooLarge is a discussion whose stored results do not fit what a program can be given.
var ErrViewTooLarge = fmt.Errorf("this discussion's stored results are too large to give a program: "+
	"the limit is %d MiB in %d files and folders", maxViewBytes>>20, maxViewEntries)

func (b *budget) take(size int64) error {
	b.bytes -= size
	b.entries--
	if b.bytes < 0 || b.entries < 0 {
		return ErrViewTooLarge
	}
	return nil
}

// writeCall writes call as a tar: the header, the inputs, then each view.
func writeCall(w io.Writer, call runner.Call, seenAt func(string) string) error {
	tw := tar.NewWriter(w)
	h := headerOf(call)
	for i := range h.Views {
		h.Views[i] = seenAt(h.Views[i])
	}
	if err := writeHeader(tw, h); err != nil {
		return err
	}
	if err := writeInputs(tw, call.Inputs); err != nil {
		return err
	}
	for i, v := range call.Views {
		left := &budget{bytes: maxViewBytes, entries: maxViewEntries}
		if err := writeView(tw, viewDir+strconv.Itoa(i)+"/", v, left); err != nil {
			return fmt.Errorf("copy this discussion's folder of %s: %w", v.Path, err)
		}
	}
	return tw.Close()
}

func writeInputs(tw *tar.Writer, in []inputs.Input) error {
	left := int64(runner.MaxTotalBytes)
	for _, i := range in {
		info, err := i.File.Stat()
		if err != nil {
			return fmt.Errorf("input %q: %w", i.Name, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("input %q: not a regular file", i.Name)
		}
		if info.Size() > min(int64(runner.MaxInputBytes), left) {
			return fmt.Errorf("input %q: is %d bytes; the limit is %d per input and %d for all inputs",
				i.Name, info.Size(), runner.MaxInputBytes, runner.MaxTotalBytes)
		}
		left -= info.Size()
		if err := writeFile(tw, inputsDir+i.Name, i.File, info.Size(), 0o600); err != nil {
			return fmt.Errorf("input %q: %w", i.Name, err)
		}
	}
	return nil
}

func writeFile(tw *tar.Writer, name string, from io.Reader, size int64, mode int64) error {
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: mode, Size: size}); err != nil {
		return err
	}
	if _, err := io.CopyN(tw, from, size); err != nil {
		return fmt.Errorf("%s changed while it was copied: %w", path.Base(name), err)
	}
	return nil
}

// writeView writes the thread's folder under prefix. As where the program runs in this container, a call
// with no discussion, or a folder that is missing, is or sits behind a link, is an empty directory.
func writeView(tw *tar.Writer, prefix string, m confine.Mount, left *budget) error {
	if m.Thread == "" {
		return nil
	}
	dir, err := inputs.OpenDir(m.Path, strings.Split(strings.TrimSuffix(m.Thread, "/"), "/"))
	if err != nil {
		return nil //nolint:nilerr // the program sees an empty directory
	}
	defer func() { _ = dir.Close() }()
	return writeDir(tw, prefix, dir, left)
}

// writeDir writes the entries of dir, each opened relative to it and never through a link.
func writeDir(tw *tar.Writer, prefix string, dir *os.File, left *budget) error {
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return err
	}
	slices.Sort(names)
	for _, name := range names {
		if err := writeEntry(tw, prefix+name, dir, name, left); err != nil {
			return err
		}
	}
	return nil
}

// writeEntry writes one folder or regular file; links, pipes and other special files are left out.
func writeEntry(tw *tar.Writer, full string, parent *os.File, name string, left *budget) error {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENXIO) {
		return nil
	}
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	switch {
	case err != nil:
		return err
	case info.IsDir():
		return writeSubdir(tw, full, f, left)
	case !info.Mode().IsRegular():
		return nil
	}
	if err := left.take(info.Size()); err != nil {
		return err
	}
	return writeFile(tw, full, f, info.Size(), int64(info.Mode().Perm()))
}

func writeSubdir(tw *tar.Writer, full string, dir *os.File, left *budget) error {
	if err := left.take(0); err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: full + "/", Mode: 0o555}); err != nil {
		return err
	}
	return writeDir(tw, full+"/", dir, left)
}
