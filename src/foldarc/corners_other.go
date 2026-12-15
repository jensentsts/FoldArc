//go:build !windows

package main

import (
	"os"
	"runtime"
	"strings"
)

func systemRoundedCorners() bool {
	if runtime.GOOS == "darwin" {
		return true
	}
	// The portable browser does not expose compositor geometry. Use the
	// desktop's usual decoration style when available.
	for _, name := range strings.Split(strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP")), ":") {
		switch name {
		case "gnome", "kde", "cosmic", "deepin", "pantheon":
			return true
		}
	}
	return false
}
