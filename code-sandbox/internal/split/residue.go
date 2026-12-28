package split

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Residue names what a program can leave behind that is neither a process nor a file of a scratch
// directory. An empty field is not looked at.
type Residue struct {
	// SysVDir lists the System V shared memory, semaphores and message queues (Linux's /proc/sysvipc).
	SysVDir string
	// QueueDir is where the POSIX message queues are mounted.
	QueueDir string
	// TerminationLog is the container's termination message file, which any user may write.
	TerminationLog string
}

// ContainerResidue is the residue of a container. It names objects of the whole IPC namespace, so only
// a container's first process may use it: a pod's IPC namespace is its own.
var ContainerResidue = Residue{
	SysVDir: "/proc/sysvipc", QueueDir: "/dev/mqueue", TerminationLog: "/dev/termination-log",
}

// sysvKind is one System V facility: its listing, the listing's id column and how an object is removed.
type sysvKind struct {
	file, idColumn string
	remove         func(id int) error
}

var sysvKinds = []sysvKind{
	{"shm", "shmid", func(id int) error {
		_, err := unix.SysvShmCtl(id, unix.IPC_RMID, nil)
		return err
	}},
	{"sem", "semid", func(id int) error { return ipcCall(unix.SYS_SEMCTL, id, 0, unix.IPC_RMID) }},
	{"msg", "msqid", func(id int) error { return ipcCall(unix.SYS_MSGCTL, id, unix.IPC_RMID, 0) }},
}

func ipcCall(trap uintptr, a, b, c int) error {
	if _, _, errno := unix.Syscall(trap, uintptr(a), uintptr(b), uintptr(c)); errno != 0 {
		return errno
	}
	return nil
}

func (r Residue) clear() error {
	var errs []error
	if r.SysVDir != "" {
		for _, kind := range sysvKinds {
			errs = append(errs, kind.clear(r.SysVDir))
		}
	}
	if r.QueueDir != "" {
		errs = append(errs, unlinkAll(r.QueueDir))
	}
	if r.TerminationLog != "" {
		errs = append(errs, absentIsFine(os.Truncate(r.TerminationLog, 0)))
	}
	return errors.Join(errs...)
}

// clear removes this user's objects of one facility. A kernel without the listing has nothing to remove
// by it.
func (k sysvKind) clear(dir string) error {
	listing, err := os.ReadFile(filepath.Join(dir, k.file))
	if err != nil {
		return absentIsFine(err)
	}
	ids, err := ownIDs(string(listing), k.idColumn, strconv.Itoa(os.Getuid()))
	if err != nil {
		return fmt.Errorf("read the %s listing: %w", k.file, err)
	}
	var errs []error
	for _, id := range ids {
		if err := k.remove(id); err != nil && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.EIDRM) {
			errs = append(errs, fmt.Errorf("remove %s %d: %w", k.file, id, err))
		}
	}
	return errors.Join(errs...)
}

// ownIDs are the ids of the objects a listing shows as owned or made by uid.
func ownIDs(listing, idColumn, uid string) ([]int, error) {
	lines := strings.Split(strings.TrimSpace(listing), "\n")
	header := strings.Fields(lines[0])
	id, owner, creator := slices.Index(header, idColumn), slices.Index(header, "uid"), slices.Index(header, "cuid")
	if id < 0 || owner < 0 || creator < 0 {
		return nil, fmt.Errorf("it has no %s, uid and cuid columns", idColumn)
	}
	var ids []int
	for _, line := range lines[1:] {
		row := strings.Fields(line)
		if len(row) <= max(id, owner, creator) || (row[owner] != uid && row[creator] != uid) {
			continue
		}
		n, err := strconv.Atoi(row[id])
		if err != nil {
			return nil, err
		}
		ids = append(ids, n)
	}
	return ids, nil
}

// unlinkAll removes every queue of the mounted queue file system.
func unlinkAll(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return absentIsFine(err)
	}
	var errs []error
	for _, e := range entries {
		errs = append(errs, absentIsFine(os.Remove(filepath.Join(dir, e.Name()))))
	}
	return errors.Join(errs...)
}

func absentIsFine(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
