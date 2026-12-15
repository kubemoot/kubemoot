package main

import "syscall"

// redirectFD makes newFD refer to the file oldFD refers to. Linux on arm64 has no dup2 system call, so this uses
// dup3, which every Linux architecture has.
func redirectFD(oldFD, newFD int) error {
	return syscall.Dup3(oldFD, newFD, 0)
}
