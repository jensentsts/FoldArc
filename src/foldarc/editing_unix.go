//go:build !windows

package main

import (
	"os"
	"syscall"
)

func openArchiveFile(name string) (*os.File, error) { return os.Open(name) }
func publishFile(from, to string, replace bool) error {
	if replace {
		return os.Rename(from, to)
	}
	return os.Link(from, to) // exclusive publish, caller removes the staging link
}
func heldByEditor(name string) bool {
	f, err := os.Open(name)
	if err != nil {
		return true
	}
	defer f.Close()
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil
}
func moveStaged(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return os.ErrExist
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.Rename(from, to)
}
