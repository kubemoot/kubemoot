package split

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strconv"

	"golang.org/x/sys/unix"
)

// Harden makes this process non-dumpable, so a program running as the same user can read neither its
// memory, its environment nor its files through /proc and cannot attach to it.
func Harden() error {
	return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
}

// AdoptOrphans makes processes whose parent ends become children of this one, so Sweep finds everything
// a program started. The first process of a container has them already.
func AdoptOrphans() error {
	return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0)
}

// sweep kills every child of this process, and every process that becomes one as its parent dies, and
// waits for each. It returns when this process has no child. Only the runner, which runs one program
// at a time and has no other children, may call it.
func sweep() error {
	for {
		kids, err := children()
		if err != nil {
			return err
		}
		for _, pid := range kids {
			_ = unix.Kill(pid, unix.SIGKILL)
		}
		options := 0
		if len(kids) == 0 {
			options = unix.WNOHANG // a child that was adopted during the scan is listed on the next one
			runtime.Gosched()
		}
		var status unix.WaitStatus
		_, err = unix.Wait4(-1, &status, options, nil)
		switch {
		case errors.Is(err, unix.ECHILD):
			return nil
		case err != nil && !errors.Is(err, unix.EINTR):
			return fmt.Errorf("wait for the program's processes: %w", err)
		}
	}
}

// children are the processes whose parent is this one.
func children() ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	self := []byte(strconv.Itoa(os.Getpid()))
	var out []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue // it ended
		}
		// The fields after the command, which may hold anything, are the state and the parent.
		fields := bytes.Fields(stat[bytes.LastIndexByte(stat, ')')+1:])
		if len(fields) > 1 && bytes.Equal(fields[1], self) {
			out = append(out, pid)
		}
	}
	return out, nil
}

// wipe removes everything inside each directory, whatever modes a program left on it. Another volume
// mounted inside one is left alone.
func wipe(dirs []string) error {
	var errs []error
	for _, dir := range dirs {
		var st unix.Stat_t
		err := unix.Stat(dir, &st)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			err = empty(unix.AT_FDCWD, dir, st.Dev)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("clear %s: %w", dir, err))
		}
	}
	return errors.Join(errs...)
}

// empty removes the entries of the directory name, relative to parent, on the device dev.
func empty(parent int, name string, dev uint64) error {
	// A program may have taken away the right to list or change a directory it made.
	_ = unix.Fchmodat(parent, name, 0o700, 0)
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	dir := os.NewFile(uintptr(fd), name)
	defer func() { _ = dir.Close() }()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return err
	}
	for _, entry := range names {
		if err := remove(fd, entry, dev); err != nil {
			return err
		}
	}
	return nil
}

func remove(parent int, name string, dev uint64) error {
	var st unix.Stat_t
	if err := unix.Fstatat(parent, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return unix.Unlinkat(parent, name, 0)
	}
	if st.Dev != dev {
		return nil
	}
	if err := empty(parent, name, dev); err != nil {
		return err
	}
	err := unix.Unlinkat(parent, name, unix.AT_REMOVEDIR)
	if errors.Is(err, unix.EBUSY) || errors.Is(err, unix.ENOTEMPTY) {
		return nil // it holds another volume's mount point
	}
	return err
}
