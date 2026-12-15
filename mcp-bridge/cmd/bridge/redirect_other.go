//go:build !linux

package main

import "syscall"

// dupOnto makes newFD a copy of oldFD.
func dupOnto(oldFD, newFD int) error {
	return syscall.Dup2(oldFD, newFD)
}
