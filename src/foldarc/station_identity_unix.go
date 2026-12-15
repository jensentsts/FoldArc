//go:build !windows && !linux && !darwin

package main

import (
	"fmt"
	"os"
	"syscall"
)

func stationIdentity(_ string, info os.FileInfo) (string, error) {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || s.Ino == 0 {
		return "", errBrokenReference
	}
	return fmt.Sprintf("%x:%x", s.Dev, s.Ino), nil
}
