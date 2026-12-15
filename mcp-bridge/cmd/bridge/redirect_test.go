package main

import (
	"io"
	"os"
	"syscall"
	"testing"
)

func TestRedirectFDPointsTheTargetAtTheSourceFile(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	target, err := os.CreateTemp(t.TempDir(), "target")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = target.Close() }()

	if err := redirectFD(int(w.Fd()), int(target.Fd())); err != nil {
		t.Fatalf("redirectFD: %v", err)
	}
	_ = w.Close()
	if _, err := target.Write([]byte("through the pipe")); err != nil {
		t.Fatalf("write to the redirected descriptor: %v", err)
	}
	_ = target.Close()
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "through the pipe" {
		t.Fatalf("read %q from the pipe, want what was written to the redirected descriptor", got)
	}
}

func TestRedirectFDRefusesAnInvalidSource(t *testing.T) {
	target, err := os.CreateTemp(t.TempDir(), "target")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = target.Close() }()
	if err := redirectFD(-1, int(target.Fd())); err != syscall.EBADF {
		t.Fatalf("redirectFD of descriptor -1 = %v, want EBADF", err)
	}
}

func TestRedirectFDOntoItselfKeepsTheFileOpenAcrossExec(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "same")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	fd := int(f.Fd())
	if err := redirectFD(fd, fd); err != nil {
		t.Fatalf("redirectFD onto itself: %v", err)
	}
	flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
	if errno != 0 {
		t.Fatal(errno)
	}
	if flags&syscall.FD_CLOEXEC != 0 {
		t.Fatal("close-on-exec is still set, so the program the bridge execs would lose the file")
	}
}

func TestCloseUnlessAtKeepsTheRedirectedDescriptor(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "kept")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	closeUnlessAt(f, int(f.Fd()))
	if _, err := f.Write([]byte("x")); err != nil {
		t.Fatalf("the file at the target descriptor was closed: %v", err)
	}
	other, err := os.CreateTemp(t.TempDir(), "closed")
	if err != nil {
		t.Fatal(err)
	}
	closeUnlessAt(other, int(f.Fd()))
	if _, err := other.Write([]byte("x")); err == nil {
		t.Fatal("a file at another descriptor was left open")
	}
}
