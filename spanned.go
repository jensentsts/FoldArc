package main

import (
	"archive/zip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Traditional split ZIP has per-disk offsets, variable-sized parts and a
// directory on the last disk. Only directory records need translating.
var zipLE = binary.LittleEndian

func zipPartNumber(name string) int {
	ext := strings.ToLower(filepath.Ext(name))
	if len(ext) < 4 || len(ext) > 7 || !strings.HasPrefix(ext, ".z") {
		return 0
	}
	n, e := strconv.Atoi(ext[2:])
	if e != nil || n < 1 || n >= 65535 || fmt.Sprintf(".z%02d", n) != ext {
		return 0
	}
	return n
}
func zipPartPath(file string, n int) string {
	return fmt.Sprintf("%s.z%02d", strings.TrimSuffix(file, filepath.Ext(file)), n)
}
func zipSiblings(file string) (map[int]string, error) {
	base := filepath.Base(file)
	prefix := strings.TrimSuffix(base, filepath.Ext(base))
	entries, err := os.ReadDir(filepath.Dir(file))
	if err != nil {
		return nil, err
	}
	files := map[int]string{}
	for _, e := range entries {
		name := e.Name()
		ext := filepath.Ext(name)
		if !strings.EqualFold(strings.TrimSuffix(name, ext), prefix) {
			continue
		}
		n := zipPartNumber(name)
		if n == 0 && !strings.EqualFold(ext, ".zip") {
			continue
		}
		if files[n] != "" {
			return nil, errors.New("重复的分卷编号")
		}
		files[n] = filepath.Join(filepath.Dir(file), name)
	}
	return files, nil
}

type zipEnd struct {
	disk, first, count int
	size, offset       int64
	comment            []byte
}

func readZipEnd(src io.ReaderAt, size int64) (z zipEnd, err error) {
	b := make([]byte, min(size, 65535+22))
	if _, err = src.ReadAt(b, size-int64(len(b))); err != nil {
		return
	}
	le := zipLE
	for i := len(b) - 22; i >= 0; i-- {
		p := b[i:]
		if le.Uint32(p) != 0x06054b50 || int(le.Uint16(p[20:])) != len(p)-22 {
			continue
		}
		z = zipEnd{int(le.Uint16(p[4:])), int(le.Uint16(p[6:])), int(le.Uint16(p[10:])), int64(le.Uint32(p[12:])), int64(le.Uint32(p[16:])), p[22:]}
		if z.count == 65535 || z.size == 0xffffffff || z.offset == 0xffffffff || z.disk == 65535 {
			var loc [20]byte
			pos := size - int64(len(p)) - 20
			if pos < 0 {
				return z, zip.ErrFormat
			}
			if _, err = src.ReadAt(loc[:], pos); err != nil {
				return
			}
			if le.Uint32(loc[:]) == 0x07064b50 {
				var big [56]byte
				off := int64(le.Uint64(loc[8:]))
				if off < 0 || off > pos-56 {
					return z, zip.ErrFormat
				}
				if _, err = src.ReadAt(big[:], off); err != nil {
					return
				}
				if le.Uint32(big[:]) != 0x06064b50 {
					return z, zip.ErrFormat
				}
				z.disk = int(le.Uint32(big[16:]))
				z.first = int(le.Uint32(big[20:]))
				z.count = int(le.Uint64(big[32:]))
				z.size = int64(le.Uint64(big[40:]))
				z.offset = int64(le.Uint64(big[48:]))
			}
		}
		if z.disk >= 65535 || z.first > z.disk || z.count < 0 || z.count > maxEntries || z.size < 46*int64(z.count) || z.size > 128<<20 || z.offset < 0 {
			return z, zip.ErrFormat
		}
		return z, nil
	}
	return z, zip.ErrFormat
}

// zipDirectory returns a normalized directory while keeping data bytes in
// their original files. For ZIP64 the local offset may reside in an extra.
func zipDirectory(ctx context.Context, src io.ReaderAt, start int64, z zipEnd, change func(int, int64) (int, int64, error)) ([]byte, error) {
	le := zipLE
	raw := make([]byte, z.size)
	if _, err := src.ReadAt(raw, start); err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(raw))
	for i := 0; i < z.count; i++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(raw) < 46 || le.Uint32(raw) != 0x02014b50 {
			return nil, zip.ErrFormat
		}
		head := 46 + int(le.Uint16(raw[28:]))
		extra := int(le.Uint16(raw[30:]))
		end := head + extra + int(le.Uint16(raw[32:]))
		if end > len(raw) {
			return nil, zip.ErrFormat
		}
		p := raw[:end]
		raw = raw[end:]
		disk := int(le.Uint16(p[34:]))
		off := int64(le.Uint32(p[42:]))
		var pos, field int
		if off == 0xffffffff || disk == 65535 {
			for j := head; j+4 <= head+extra; {
				next := j + 4 + int(le.Uint16(p[j+2:]))
				if next > head+extra {
					return nil, zip.ErrFormat
				}
				if le.Uint16(p[j:]) == 1 {
					field = j
					at := j + 4
					if le.Uint32(p[24:]) == 0xffffffff {
						at += 8
					}
					if le.Uint32(p[20:]) == 0xffffffff {
						at += 8
					}
					if off == 0xffffffff {
						if at+8 > next {
							return nil, zip.ErrFormat
						}
						pos = at
						off = int64(le.Uint64(p[at:]))
						at += 8
					}
					if disk == 65535 {
						if at+4 > next {
							return nil, zip.ErrFormat
						}
						disk = int(le.Uint32(p[at:]))
					}
					break
				}
				j = next
			}
			if field == 0 {
				return nil, zip.ErrFormat
			}
		}
		if off < 0 {
			return nil, zip.ErrFormat
		}
		disk, off, err := change(disk, off)
		if err != nil {
			return nil, err
		}
		if disk < 0 || disk >= 65535 {
			return nil, zip.ErrFormat
		}
		le.PutUint16(p[34:], uint16(disk))
		if pos != 0 {
			le.PutUint64(p[pos:], uint64(off))
		} else if off < 0xffffffff {
			le.PutUint32(p[42:], uint32(off))
		} else {
			// Expanding a relative 32-bit offset to a virtual ZIP64 offset.
			if extra > 65523 {
				return nil, zip.ErrFormat
			}
			le.PutUint16(p[6:], max(45, le.Uint16(p[6:])))
			le.PutUint32(p[42:], 0xffffffff)
			le.PutUint16(p[30:], uint16(extra+12))
			out = append(out, p[:head]...)
			out = le.AppendUint32(out, 0x00080001)
			out = le.AppendUint64(out, uint64(off))
			p = p[head:]
		}
		out = append(out, p...)
	}
	return out, nil
}

func (z zipEnd) trailer(here int, pos int64) []byte {
	le := zipLE
	var buf []byte
	if z.count >= 65535 || z.offset >= 0xffffffff || z.size >= 0xffffffff {
		buf = le.AppendUint32(buf, 0x06064b50)
		buf = le.AppendUint64(buf, 44)
		buf = le.AppendUint32(buf, 45<<16|45)
		buf = le.AppendUint32(buf, uint32(z.disk))
		buf = le.AppendUint32(buf, uint32(z.first))
		for _, v := range []int64{int64(here), int64(z.count), z.size, z.offset} {
			buf = le.AppendUint64(buf, uint64(v))
		}
		buf = le.AppendUint32(buf, 0x07064b50)
		buf = le.AppendUint32(buf, uint32(z.disk))
		buf = le.AppendUint64(buf, uint64(pos))
		buf = le.AppendUint32(buf, uint32(z.disk+1))
	}
	buf = le.AppendUint32(buf, 0x06054b50)
	for _, v := range []int{z.disk, z.first, here, z.count} {
		buf = le.AppendUint16(buf, uint16(min(v, 65535)))
	}
	buf = le.AppendUint32(buf, uint32(min(z.size, 0xffffffff)))
	buf = le.AppendUint32(buf, uint32(min(z.offset, 0xffffffff)))
	buf = le.AppendUint16(buf, uint16(len(z.comment)))
	return append(buf, z.comment...)
}

func openSpanned(ctx context.Context, file string) (*volumeSet, error) {
	final := strings.EqualFold(filepath.Ext(file), ".zip")
	if !final && zipPartNumber(file) == 0 {
		return nil, nil
	}
	if final {
		// Ordinary ZIP files never require listing their parent directory.
		f, err := openArchiveFile(file)
		if err != nil {
			return nil, err
		}
		info, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, err
		}
		end, err := readZipEnd(f, info.Size())
		f.Close()
		if err != nil || end.disk == 0 {
			return nil, nil
		}
	}
	parts, err := zipSiblings(file)
	if err != nil {
		return nil, err
	}
	if parts[0] == "" {
		return nil, errors.New("缺少分卷 .zip")
	}
	f, err := openArchiveFile(parts[0])
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	z, err := readZipEnd(f, fi.Size())
	if err != nil {
		return nil, err
	}
	if z.disk == 0 || zipPartNumber(file) > z.disk {
		return nil, zip.ErrFormat
	}
	v := &volumeSet{}
	for i := 0; i <= z.disk; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := parts[i+1]
		if i == z.disk {
			name = parts[0]
		}
		if name == "" {
			return nil, fmt.Errorf("缺少分卷 .z%02d", i+1)
		}
		info, err := os.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 1<<50-v.total || !os.SameFile(info, info) {
			return nil, zip.ErrFormat
		}
		v.names = append(v.names, name)
		v.info = append(v.info, info)
		v.starts = append(v.starts, v.total)
		v.total += info.Size()
	}
	if !sameVersion(fi, v.info[z.disk]) || z.offset > v.info[z.first].Size() {
		return nil, zip.ErrFormat
	}
	start := v.starts[z.first] + z.offset
	if start > v.total-z.size {
		return nil, zip.ErrFormat
	}
	dir, err := zipDirectory(ctx, v, start, z, func(d int, off int64) (int, int64, error) {
		if d > z.disk || off >= v.info[d].Size() || v.starts[d]+off >= start {
			return 0, 0, zip.ErrFormat
		}
		return 0, v.starts[d] + off, nil
	})
	if err != nil {
		v.Close()
		return nil, err
	}
	z.disk = 0
	z.first = 0
	z.offset = start
	z.size = int64(len(dir))
	v.directoryAt = start
	v.tail = append(dir, z.trailer(z.count, start+z.size)...)
	v.total = start + int64(len(v.tail))
	return v, nil
}
