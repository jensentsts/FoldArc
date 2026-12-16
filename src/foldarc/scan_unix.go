//go:build linux || darwin

package main

import (
	"context"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// Resolve metadata relative to the descriptor being enumerated. A directory
// moved during the scan cannot silently redirect these stats to a new path.
// As with DirEntry.Info, do not traverse links, sockets or FIFOs.
func scanDirectory(ctx context.Context, f *os.File, b *book) error {
	scan := folderScan{book: b}
	fd := int(f.Fd())
	for {
		names, readErr := f.Readdirnames(256)
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			var st unix.Stat_t
			if err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				continue
			}
			t := st.Mode & unix.S_IFMT
			if t != unix.S_IFDIR && t != unix.S_IFREG {
				continue
			}
			if err := scan.add(name, st.Size, time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec)), t == unix.S_IFDIR); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			return scan.finish(ctx)
		}
		if readErr != nil {
			return readErr
		}
	}
}
