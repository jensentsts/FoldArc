//go:build !windows

package main

import "os"

func skipSearchLink(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }

func beginSearchThread() func() { return func() {} }
