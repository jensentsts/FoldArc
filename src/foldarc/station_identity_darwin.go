package main

import (
	"fmt"
	"os"
	"syscall"
)

func stationIdentity(path string, info os.FileInfo) (string, error) {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || s.Ino == 0 {
		return "", errBrokenReference
	}
	return fmt.Sprintf("%x:%x:%x:%x", s.Dev, s.Ino, s.Birthtimespec.Sec, s.Birthtimespec.Nsec), nil
}
