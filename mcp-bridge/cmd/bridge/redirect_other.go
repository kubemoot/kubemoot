//go:build !linux

package main

import "syscall"

// redirectFD makes newFD refer to the file oldFD refers to.
func redirectFD(oldFD, newFD int) error {
	return syscall.Dup2(oldFD, newFD)
}
