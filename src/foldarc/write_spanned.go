package main

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Reserve indivisible records before writing. ZIP disk numbers start at 0.
func (w *volumeWriter) reserve(size int64) (int, int64, error) {
	if size > w.limit {
		return 0, 0, errors.New("目录记录过长，请增大分卷大小")
	}
	if w.used+size > w.limit {
		w.used = w.limit
	}
	if w.part == nil || w.used == w.limit {
		if w.count >= 65535 {
			return 0, 0, errors.New("分卷过多，请增大分卷大小")
		}
		return w.count, 0, nil
	}
	return w.count - 1, w.used, nil
}
func packSpanned(ctx context.Context, files []string, out, mode, pw string, limit int64, notify progress) error {
	return packNamedSpanned(ctx, files, out, mode, pw, limit, notify, nil)
}
func packNamedSpanned(ctx context.Context, files []string, out, mode, pw string, limit int64, notify progress, names draftNames) (err error) {
	if formatOf(out) != "zip" || limit < 64<<10 || limit > 1<<40 {
		return errors.New("传统 ZIP 分卷需要指定 ZIP 格式和分卷大小")
	}
	siblings, err := zipSiblings(out)
	if err != nil {
		return err
	}
	if len(siblings) > 0 {
		return errors.New("目标分卷已存在，请换一个名称")
	}
	stage, err := os.MkdirTemp(filepath.Dir(out), ".foldarc-spanned-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	src := filepath.Join(stage, "source.zip")
	if err = packNamedVolumes(ctx, files, src, mode, pw, 0, notify, names); err != nil {
		return err
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	z, err := readZipEnd(f, fi.Size())
	if err != nil {
		return err
	}
	if z.offset > fi.Size()-z.size {
		return zip.ErrFormat
	}
	w := &volumeWriter{ctx: ctx, dest: out, staging: stage, spanned: true, limit: limit}
	defer func() { err = w.finish(errors.Join(err, f.Close())) }()
	if _, err = w.Write([]byte{'P', 'K', 7, 8}); err != nil {
		return err
	}
	m := meter{ctx: ctx, notify: notify, total: fi.Size()}
	var cursor int64
	copyUntil := func(end int64) error {
		if end < cursor || end > z.offset {
			return zip.ErrFormat
		}
		length := end - cursor
		if length == 0 {
			return nil
		}
		r := io.NewSectionReader(f, cursor, length)
		cursor = end
		return m.copy(w, r, entry{name: filepath.Base(out), size: length})
	}
	dir, err := zipDirectory(ctx, f, z.offset, z, func(d int, off int64) (int, int64, error) {
		if d != 0 || off >= z.offset {
			return 0, 0, zip.ErrFormat
		}
		if err := copyUntil(off); err != nil {
			return 0, 0, err
		}
		var h [30]byte
		if _, err := f.ReadAt(h[:], off); err != nil {
			return 0, 0, err
		}
		if zipLE.Uint32(h[:]) != 0x04034b50 {
			return 0, 0, zip.ErrFormat
		}
		return w.reserve(30 + int64(zipLE.Uint16(h[26:])) + int64(zipLE.Uint16(h[28:])))
	})
	if err != nil {
		return err
	}
	if err = copyUntil(z.offset); err != nil {
		return err
	}
	z.size = int64(len(dir))
	prev, here := -1, 0
	for i := 0; i < z.count; i++ {
		n := 46 + int(zipLE.Uint16(dir[28:])) + int(zipLE.Uint16(dir[30:])) + int(zipLE.Uint16(dir[32:]))
		disk, pos, e := w.reserve(int64(n))
		if e != nil {
			return e
		}
		if i == 0 {
			z.first = disk
			z.offset = pos
		}
		if disk != prev {
			prev, here = disk, 0
		}
		here++
		if _, err = w.Write(dir[:n]); err != nil {
			return err
		}
		dir = dir[n:]
	}
	disk, pos, err := w.reserve(int64(len(z.trailer(here, 0))))
	if err != nil {
		return err
	}
	if disk != prev {
		here = 0
	}
	z.disk = disk
	_, err = w.Write(z.trailer(here, pos))
	return err
}
