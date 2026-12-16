package main

import (
	"context"
	"io"
	"os"
	"time"
)

// Avoid repeated reallocations of the largest slice in a wide directory.
// Small folders stay in the first allocation. Pages are private to the
// scan and are released as they are copied into the final contiguous index.
type folderScan struct {
	book  *book
	pages [][]entry
	used  int
}

func (s *folderScan) add(name string, size int64, mod time.Time, dir bool) error {
	b := s.book
	if len(b.items) == cap(b.items) {
		count := len(b.items)
		switch {
		case count == 0:
			b.items = make([]entry, 0, 32)
		case count < 256:
			// Ordinary append growth is cheaper for small folders.
		case s.used+count < maxEntries:
			s.pages = append(s.pages, b.items)
			s.used += count
			b.items = make([]entry, 0, min(1024, maxEntries-s.used))
		default:
			return errEntryLimit
		}
	}
	if dir {
		size = 0
	}
	return b.add(entry{name: name, dir: dir, disk: !dir, size: size, packed: -1, mod: mod})
}

func (s *folderScan) finish(ctx context.Context) error {
	if err := ctx.Err(); err != nil || s.used == 0 {
		return err
	}
	b := s.book
	all := make([]entry, 0, s.used+len(b.items))
	for i, part := range append(s.pages, b.items) {
		if err := ctx.Err(); err != nil {
			return err
		}
		offset := len(all)
		all = append(all, part...)
		for j := offset; j < len(all); j++ {
			all[j].id = j
		}
		if i < len(s.pages) {
			s.pages[i] = nil
		}
	}
	b.items = all
	return nil
}

// The standard library path also handles special Windows file systems.
func scanStandard(ctx context.Context, f *os.File, b *book) error {
	scan := folderScan{book: b}
	for {
		files, readErr := f.ReadDir(256)
		for _, de := range files {
			if err := ctx.Err(); err != nil {
				return err
			}
			fi, err := de.Info()
			if err != nil || !(fi.Mode().IsRegular() || fi.IsDir()) {
				continue
			}
			if err = scan.add(de.Name(), fi.Size(), fi.ModTime(), fi.IsDir()); err != nil {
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
