package split

import (
	"archive/tar"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/runner"
)

// listed writes a listing that names only id as this user's, so a test removes nothing else of the host.
func listed(t *testing.T, dir, file, idColumn string, id int) {
	t.Helper()
	uid := strconv.Itoa(os.Getuid())
	put(t, filepath.Join(dir, file), "key "+idColumn+" perms uid cuid\n0 "+strconv.Itoa(id)+" 600 "+uid+" "+uid+
		"\n0 999999 600 4000000 4000000\n")
}

func TestSystemVObjectsAreRemoved(t *testing.T) {
	makers := map[string]func() (int, error){
		"shm": func() (int, error) { return unix.SysvShmGet(unix.IPC_PRIVATE, 4096, unix.IPC_CREAT|0o600) },
		"sem": func() (int, error) { return ipcGet(unix.SYS_SEMGET, 1, unix.IPC_CREAT|0o600) },
		"msg": func() (int, error) { return ipcGet(unix.SYS_MSGGET, unix.IPC_CREAT|0o600, 0) },
	}
	for _, kind := range sysvKinds {
		t.Run(kind.file, func(t *testing.T) {
			id, err := makers[kind.file]()
			if err != nil {
				t.Skipf("this kernel has no %s: %v", kind.file, err)
			}
			dir := t.TempDir()
			listed(t, dir, kind.file, kind.idColumn, id)
			if err := (Residue{SysVDir: dir}).clear(); err != nil {
				t.Fatal(err)
			}
			if err := kind.remove(id); err == nil {
				t.Errorf("%s %d was still there", kind.file, id)
			}
		})
	}
}

func ipcGet(trap uintptr, b, c int) (int, error) {
	id, _, errno := unix.Syscall(trap, uintptr(unix.IPC_PRIVATE), uintptr(b), uintptr(c))
	if errno != 0 {
		return 0, errno
	}
	return int(id), nil
}

func TestTheKernelsListingsAreUnderstood(t *testing.T) {
	for _, kind := range sysvKinds {
		listing, err := os.ReadFile(filepath.Join(ContainerResidue.SysVDir, kind.file))
		if err != nil {
			t.Skipf("this kernel lists no %s: %v", kind.file, err)
		}
		header, _, _ := strings.Cut(string(listing), "\n")
		if _, err := ownIDs(header, kind.idColumn, "0"); err != nil {
			t.Errorf("%s: %v", kind.file, err)
		}
	}
}

func TestAListingThatCannotBeReadStopsTheClear(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "shm"), "something else\n")
	if err := (Residue{SysVDir: dir}).clear(); err == nil {
		t.Fatal("want an error: nothing can be known to be gone")
	}
}

func TestQueuesAndTheTerminationLogAreCleared(t *testing.T) {
	queues, log := t.TempDir(), filepath.Join(t.TempDir(), "termination-log")
	put(t, filepath.Join(queues, "a-queue"), "")
	put(t, log, "left for the next program")
	r := Residue{QueueDir: queues, TerminationLog: log}
	if err := r.clear(); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(queues); len(left) != 0 {
		t.Errorf("queues left: %v", left)
	}
	if info, err := os.Stat(log); err != nil || info.Size() != 0 {
		t.Errorf("termination log: %v %v", info, err)
	}
	missing := Residue{SysVDir: "/does/not/exist", QueueDir: "/does/not/exist", TerminationLog: "/does/not/exist"}
	if err := missing.clear(); err != nil {
		t.Errorf("a kernel without these has nothing to clear: %v", err)
	}
}

func TestAProgramsSignalsDoNotStopTheRunner(t *testing.T) {
	stopped := make(chan struct{})
	p := newPod(t)
	p.agent.Shield = NewShield(func() { close(stopped) })
	res := p.run(t, langSh, "for s in TERM INT HUP QUIT ABRT ILL TRAP BUS FPE SEGV SYS; do kill -$s $PPID; done; echo ok")
	if res.Stdout != "ok\n" {
		t.Fatalf("got %+v", res)
	}
	select {
	case <-stopped:
		t.Fatal("a program's signal stopped the runner")
	case <-time.After(200 * time.Millisecond):
	}
	// Between programs the kubelet's signal is taken.
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("a signal between programs did not stop the runner")
	}
}

func TestEntriesThatOnlyLookLocalAreRefused(t *testing.T) {
	rc := &receiver{runDir: "/run/x", views: []string{"/w"}}
	for _, name := range []string{"view/0/../../x", "inputs/../x", "view/0//x", "view/0/./x", "/view/0/x", "..", "view/0/.."} {
		if _, _, _, err := rc.place(&tar.Header{Name: name}); err == nil {
			t.Errorf("%q was accepted", name)
		}
	}
}

func TestTheReceivingSideBoundsWhatItWrites(t *testing.T) {
	rc := &receiver{runDir: "/run/x", left: map[string]*budget{}}
	for range maxViewEntries {
		if err := rc.take("/w", 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := rc.take("/w", 0); !errors.Is(err, ErrViewTooLarge) {
		t.Errorf("entries: %v", err)
	}
	if err := rc.take("/other", maxViewBytes+1); !errors.Is(err, ErrViewTooLarge) {
		t.Errorf("view bytes: %v", err)
	}
	if err := rc.take(rc.runDir, int64(runner.MaxTotalBytes)+1); !errors.Is(err, ErrViewTooLarge) {
		t.Errorf("input bytes: %v", err)
	}
}
