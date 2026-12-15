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
