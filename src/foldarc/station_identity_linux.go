package main

import (
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"syscall"
)

func stationIdentity(path string, info os.FileInfo) (string, error) {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || s.Ino == 0 {
		return "", errBrokenReference
	}
	// Some filesystems promptly recycle inode numbers. Prefer a birth
	// timestamp wherever the kernel exposes it. ctime would break renames.
	var st unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_INO|unix.STATX_BTIME, &st); err == nil && st.Mask&unix.STATX_BTIME != 0 {
		if s.Ino != st.Ino {
			return "", errBrokenReference
		}
		return fmt.Sprintf("%x:%x:%x:%x", s.Dev, s.Ino, st.Btime.Sec, st.Btime.Nsec), nil
	}
	return fmt.Sprintf("%x:%x", s.Dev, s.Ino), nil
}
