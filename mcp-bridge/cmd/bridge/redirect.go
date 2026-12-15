package main

import (
	"os"
	"syscall"
)

// redirectFD makes newFD refer to the file oldFD refers to, open across exec. When they are already the same
// descriptor (the process started with newFD closed, so the open took its number), only close-on-exec is cleared.
func redirectFD(oldFD, newFD int) error {
	if oldFD == newFD {
		return keepOnExec(oldFD)
	}
	return dupOnto(oldFD, newFD)
}

// keepOnExec clears close-on-exec on fd, which Go sets on every file it opens.
func keepOnExec(fd int) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_SETFD, 0); errno != 0 {
		return errno
	}
	return nil
}

// closeUnlessAt closes f unless its descriptor is fd, which then holds the redirected file.
func closeUnlessAt(f *os.File, fd int) {
	if int(f.Fd()) != fd {
		_ = f.Close()
	}
}
