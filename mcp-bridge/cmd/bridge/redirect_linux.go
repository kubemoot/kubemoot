package main

import "syscall"

// dupOnto makes newFD a copy of oldFD. Linux on arm64 has no dup2 system call, so this uses dup3, which every Linux
// architecture has.
func dupOnto(oldFD, newFD int) error {
	return syscall.Dup3(oldFD, newFD, 0)
}
