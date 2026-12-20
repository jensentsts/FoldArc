package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Binary volumes are one continuous archive stream, like 7-Zip's .001 files.
// Splitting is performed below the encoder so central directories and encrypted
// entries can straddle a boundary without another copy of the whole archive.
const maxVolumes = 999999

func volumeLimit(value string) (int64, error) {
	s := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(value), " ", ""))
	if s == "" || s == "0" {
		return 0, nil
	}
	end := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	if end < 0 {
		end = len(s)
	}
	unit := map[string]int64{"b": 1, "k": 1024, "kb": 1024, "kib": 1024, "": 1 << 20, "m": 1 << 20, "mb": 1 << 20, "mib": 1 << 20, "g": 1 << 30, "gb": 1 << 30, "gib": 1 << 30}[s[end:]]
	n, err := strconv.ParseInt(s[:end], 10, 64)
	if err != nil || unit == 0 || n > (1<<40)/unit || n*unit < 64<<10 {
		return 0, errors.New("分卷大小应为 64 KiB 至 1 TiB，如 100M 或 2G")
	}
	return n * unit, nil
}

func volumePath(base string, number int) string { return fmt.Sprintf("%s.%03d", base, number) }
func volumeNumber(file string) (string, int) {
	ext := filepath.Ext(file)
	if len(ext) < 4 || len(ext) > 7 {
		return file, 0
	}
	n, x := strconv.Atoi(ext[1:])
	if x != nil || n < 1 || n > maxVolumes || fmt.Sprintf(".%03d", n) != ext {
		return file, 0
	}
	return strings.TrimSuffix(file, ext), n
}
func scanParts(base string) (map[int]string, error) {
	files, err := os.ReadDir(filepath.Dir(base))
	if err != nil {
		return nil, err
	}
	result := map[int]string{}
	for _, file := range files {
		name, n := volumeNumber(file.Name())
		if n > 0 && strings.EqualFold(name, filepath.Base(base)) {
			if result[n] != "" {
				return nil, errors.New("重复的分卷编号")
			}
			result[n] = filepath.Join(filepath.Dir(base), file.Name())
		}
	}
	return result, nil
}

type volumeWriter struct {
	spanned       bool
	ctx           context.Context
	dest, staging string
	part          *os.File
	limit, used   int64
	count         int
}

func (w *volumeWriter) Write(p []byte) (n int, err error) {
	for len(p) > 0 {
		if w.ctx.Err() != nil {
			return n, w.ctx.Err()
		}
		if w.part == nil || w.used == w.limit {
			if w.part != nil {
				if err = w.part.Close(); err != nil {
					return n, err
				}
			}
			if w.count == maxVolumes {
				return n, errors.New("分卷过多，请增大分卷大小")
			}
			w.count++
			w.used = 0
			w.part, err = os.OpenFile(volumePath(filepath.Join(w.staging, "part"), w.count), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return n, err
			}
		}
		amount := min(int64(len(p)), w.limit-w.used)
		m, x := w.part.Write(p[:amount])
		w.used += int64(m)
		n += m
		if x != nil {
			return n, x
		}
		if int64(m) != amount {
			return n, io.ErrShortWrite
		}
		p = p[m:]
	}
	return n, nil
}
func (w *volumeWriter) finish(cause error) (err error) {
	defer os.RemoveAll(w.staging)
	if w.part != nil {
		err = w.part.Close()
	}
	if cause != nil {
		return cause
	}
	if err != nil {
		return err
	}
	if w.count == 0 {
		return errors.New("未生成分卷")
	}
	// Publish the entry point last. Never overwrite or remove unrelated files.
	written := map[string]os.FileInfo{}
	defer func() {
		if err != nil {
			for file, info := range written {
				if now, e := os.Lstat(file); e == nil && os.SameFile(now, info) {
					_ = os.Remove(file)
				}
			}
		}
	}()
	for seq := w.count; seq > 0; seq-- {
		n := seq
		if w.spanned {
			n = w.count - seq + 1
		}
		if x := w.ctx.Err(); x != nil {
			return x
		}
		tmp := volumePath(filepath.Join(w.staging, "part"), n)
		dest := volumePath(w.dest, n)
		if w.spanned {
			dest = w.dest
			if n != w.count {
				dest = zipPartPath(w.dest, n)
			}
		}
		fi, e := os.Stat(tmp)
		if e != nil {
			return e
		}
		if !os.SameFile(fi, fi) {
			return errors.New("无法检查分卷")
		}
		if err = publishStaged(w.ctx, func() error { return publishFile(tmp, dest, false) }); err != nil {
			return err
		}
		written[dest] = fi
	}
	return nil
}
func archiveOutput(ctx context.Context, out string, limit int64) (io.Writer, func(error) error, error) {
	if limit == 0 {
		f, e := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return nil, nil, e
		}
		return f, func(reason error) error {
			err := errors.Join(reason, f.Close())
			if err != nil {
				_ = os.Remove(out)
			}
			return err
		}, nil
	}
	if limit < 64<<10 || limit > 1<<40 {
		return nil, nil, errors.New("分卷大小超出范围")
	}
	existing, e := scanParts(out)
	if e != nil {
		return nil, nil, e
	}
	if len(existing) > 0 {
		return nil, nil, errors.New("目标分卷已存在，请换一个名称")
	}
	tmp, e := os.MkdirTemp(filepath.Dir(out), ".foldarc-volumes-")
	if e != nil {
		return nil, nil, e
	}
	w := &volumeWriter{ctx: ctx, dest: out, staging: tmp, limit: limit}
	return w, w.finish, nil
}

// Keep at most one volume open. ReadAt is shared by ZIP, 7z and compressed
// streams, and never requires joining volumes into a temporary plaintext file.
type volumeSet struct {
	starts       []int64
	directoryAt  int64
	tail         []byte
	names        []string
	info         []os.FileInfo
	block, total int64
	mu           sync.Mutex
	index        int
	current      *os.File
}

func openVolumes(ctx context.Context, file string) (*volumeSet, error) {
	base, part := volumeNumber(file)
	if part == 0 {
		return openSpanned(ctx, file)
	}
	parts, err := scanParts(base)
	if err != nil {
		return nil, err
	}
	maxID := 0
	for i := range parts {
		maxID = max(maxID, i)
	}
	if maxID == 0 {
		return nil, os.ErrNotExist
	}
	v := &volumeSet{}
	for i := 1; i <= maxID; i++ {
		if x := ctx.Err(); x != nil {
			return nil, x
		}
		if parts[i] == "" {
			return nil, fmt.Errorf("缺少分卷 %s", filepath.Base(volumePath(base, i)))
		}
		fi, x := os.Lstat(parts[i])
		if x != nil {
			return nil, x
		}
		if i == 1 {
			v.block = fi.Size()
		}
		if !fi.Mode().IsRegular() || fi.Size() == 0 || fi.Size() > v.block || i < maxID && fi.Size() != v.block || fi.Size() > 1<<50-v.total || !os.SameFile(fi, fi) {
			return nil, fmt.Errorf("分卷大小或类型异常 %s", filepath.Base(parts[i]))
		}
		v.names = append(v.names, parts[i])
		v.info = append(v.info, fi)
		v.total += fi.Size()
	}
	return v, nil
}
func (v *volumeSet) Close() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.current == nil {
		return nil
	}
	err := v.current.Close()
	v.current = nil
	return err
}
func (v *volumeSet) ReadAt(p []byte, off int64) (n int, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for len(p) > 0 {
		if off < 0 || off >= v.total {
			return n, io.EOF
		}
		var i int
		var start int64
		if v.starts != nil {
			if v.tail != nil && off >= v.directoryAt {
				m := copy(p, v.tail[off-v.directoryAt:])
				n += m
				if m < len(p) {
					return n, io.EOF
				}
				return n, nil
			}
			i = sort.Search(len(v.starts), func(i int) bool { return v.starts[i] > off }) - 1
			start = off - v.starts[i]
		} else {
			i, start = int(off/v.block), off%v.block
		}
		if v.current == nil || v.index != i {
			if v.current != nil {
				_ = v.current.Close()
				v.current = nil
			}
			f, x := openArchiveFile(v.names[i])
			if x != nil {
				return n, x
			}
			fi, x := f.Stat()
			if x != nil || !sameVersion(fi, v.info[i]) {
				f.Close()
				return n, errors.New("分卷已更改，请重新打开")
			}
			v.current = f
			v.index = i
		}
		length := min(int64(len(p)), v.info[i].Size()-start)
		if v.tail != nil {
			length = min(length, v.directoryAt-off)
		}
		m, x := v.current.ReadAt(p[:length], start)
		n += m
		if x != nil {
			return n, x
		}
		off += int64(m)
		p = p[m:]
	}
	return n, nil
}
func (b *book) sourceAt() (io.ReaderAt, int64, error) {
	if b.section != nil {
		return b.section, b.section.Size(), nil
	}
	if b.parts != nil {
		return b.parts, b.parts.total, nil
	}
	if b.source != nil {
		return b.source, b.snapshot.Size(), nil
	}
	f, err := openArchiveFile(b.file)
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil || !sameVersion(info, b.snapshot) {
		f.Close()
		return nil, 0, errors.New("原压缩包已被替换或修改，请重新打开")
	}
	b.snapshot = info
	b.source = &zipSource{f}
	b.close = func() error { return b.source.Close() }
	return b.source, info.Size(), nil
}
func (b *book) streamSource() (io.ReadCloser, error) {
	if b.section != nil {
		return io.NopCloser(io.NewSectionReader(b.section, 0, b.section.Size())), nil
	}
	if b.parts != nil {
		return io.NopCloser(io.NewSectionReader(b.parts, 0, b.parts.total)), nil
	}
	return os.Open(b.file)
}
