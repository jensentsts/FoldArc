package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

func (b *book) indexContainer(ctx context.Context, kind string) error {
	src, size, err := b.sourceAt()
	if err != nil {
		return err
	}
	c := containerReader{ctx, b, src, size}
	switch kind {
	case "iso":
		return c.iso()
	case "cpio":
		return c.cpio()
	default:
		return c.ar()
	}
}

type containerReader struct {
	ctx  context.Context
	b    *book
	r    io.ReaderAt
	size int64
}

func (c containerReader) read(at, n int64) ([]byte, error) {
	if err := c.ctx.Err(); err != nil {
		return nil, err
	}
	if at < 0 || at > c.size || n < 0 || n > c.size-at || n > 8<<20 {
		return nil, io.ErrUnexpectedEOF
	}
	p := make([]byte, n)
	_, err := c.r.ReadAt(p, at)
	return p, err
}
func (c containerReader) add(name string, offset, n int64, dir bool, mod time.Time, checksum *uint32) error {
	if offset < 0 || n < 0 || n > c.size-offset {
		return io.ErrUnexpectedEOF
	}
	if _, err := canonicalName(name); err != nil {
		return err
	}
	return c.b.add(entry{name: name, size: n, packed: n, dir: dir, mod: mod, open: func() (io.ReadCloser, error) {
		var r io.Reader = io.NewSectionReader(c.r, offset, n)
		if checksum != nil {
			r = &sumReader{src: r, want: *checksum}
		}
		return io.NopCloser(r), nil
	}})
}

type sumReader struct {
	src       io.Reader
	sum, want uint32
}

func (r *sumReader) Read(p []byte) (int, error) {
	n, err := r.src.Read(p)
	for _, v := range p[:n] {
		r.sum += uint32(v)
	}
	if err == io.EOF && r.sum != r.want {
		err = errors.New("CPIO 校验失败")
	}
	return n, err
}
func (c containerReader) ar() error {
	sig, err := c.read(0, 8)
	if err != nil || string(sig) != "!<arch>\n" {
		return errors.New("无效的 AR 文件")
	}
	var names string
	for pos := int64(8); pos < c.size; {
		hdr, e := c.read(pos, 60)
		if e != nil {
			return e
		}
		if string(hdr[58:]) != "`\n" {
			return errors.New("AR 文件头损坏")
		}
		length, e := strconv.ParseInt(strings.TrimSpace(string(hdr[48:58])), 10, 64)
		at := pos + 60
		if e != nil || length < 0 || length > c.size-at {
			return io.ErrUnexpectedEOF
		}
		pos = at + length + length%2
		name := strings.TrimSpace(string(hdr[:16]))
		switch {
		case name == "/" || name == "/SYM64/" || strings.HasPrefix(name, "__.SYMDEF"):
			continue
		case name == "//":
			buf, x := c.read(at, length)
			if x != nil {
				return x
			}
			names = string(buf)
			continue
		case strings.HasPrefix(name, "/"):
			i, x := strconv.Atoi(name[1:])
			if x != nil || i < 0 || i >= len(names) {
				return errors.New("AR 文件名索引无效")
			}
			name = names[i:]
			if end := strings.IndexAny(name, "\x00\n"); end >= 0 {
				name = name[:end]
			}
		case strings.HasPrefix(name, "#1/"):
			n, x := strconv.ParseInt(name[3:], 10, 32)
			if x != nil || n > length || n <= 0 || n > 32768 {
				return io.ErrUnexpectedEOF
			}
			p, x := c.read(at, n)
			if x != nil {
				return x
			}
			name = strings.TrimRight(string(p), "\x00")
			at += n
			length -= n
		}
		stamp, _ := strconv.ParseInt(strings.TrimSpace(string(hdr[16:28])), 10, 64)
		if err = c.add(strings.TrimSuffix(name, "/"), at, length, false, time.Unix(stamp, 0), nil); err != nil {
			return err
		}
	}
	return nil
}
func (c containerReader) cpio() error {
	for pos := int64(0); ; {
		h, e := c.read(pos, 110)
		if e != nil {
			return e
		}
		magic := string(h[:6])
		if magic != "070701" && magic != "070702" {
			return errors.New("仅支持 CPIO newc 和 crc")
		}
		var fields [13]int64
		for i := range fields {
			v, err := strconv.ParseUint(string(h[6+i*8:14+i*8]), 16, 32)
			if err != nil {
				return err
			}
			fields[i] = int64(v)
		}
		mode, stamp, n, nlen := fields[1]&0170000, fields[5], fields[6], fields[11]
		if nlen < 2 || nlen > 32768 {
			return errors.New("CPIO 文件名无效")
		}
		p, x := c.read(pos+110, nlen)
		if x != nil || p[nlen-1] != 0 {
			return io.ErrUnexpectedEOF
		}
		name := strings.TrimPrefix(string(p[:nlen-1]), "./")
		if name == "TRAILER!!!" {
			return nil
		}
		at := (pos + 110 + nlen + 3) &^ 3
		pos = (at + n + 3) &^ 3
		if mode == 0040000 && (name == "." || name == "") {
			continue
		}
		if mode != 0100000 && mode != 0040000 || mode == 0100000 && fields[4] > 1 {
			return errors.New("不支持链接条目")
		}
		var checksum *uint32
		if magic == "070702" {
			v := uint32(fields[12])
			checksum = &v
		}
		if err := c.add(name, at, n, mode == 0040000, time.Unix(stamp, 0), checksum); err != nil {
			return err
		}
	}
}

// Read ISO 9660 extents in place. Joliet has precedence over the 8.3 tree.
// UDF-only discs stay mountable even when they have no ISO 9660 directory.
func (c containerReader) iso() error {
	const block = 2048
	var primary, joliet []byte
	udf := false
	for i := int64(16); i < 128 && i*block < c.size; i++ {
		p, err := c.read(i*block, block)
		if err != nil {
			return err
		}
		tag := string(p[1:6])
		if tag == "NSR02" || tag == "NSR03" {
			udf = true
		}
		if tag != "CD001" {
			continue
		}
		if p[0] == 1 {
			primary = p
		}
		if p[0] == 2 && oneOf(string(p[88:91]), "%/@ %/C %/E") {
			joliet = p
		}
		if p[0] == 255 && primary != nil {
			break
		}
	}
	desc := primary
	if joliet != nil {
		desc = joliet
	}
	if desc == nil {
		if udf {
			c.b.mountOnly = true
			return nil
		}
		return errors.New("无法识别 ISO 镜像")
	}
	if binary.LittleEndian.Uint16(desc[128:]) != block || desc[156] < 34 {
		return errors.New("ISO 目录格式不受支持")
	}
	type extent struct{ start, n int64 }
	extentOf := func(p []byte) extent {
		return extent{(int64(binary.LittleEndian.Uint32(p[2:])) + int64(p[1])) * block, int64(binary.LittleEndian.Uint32(p[10:]))}
	}
	seen := map[int64]bool{}
	var scan func(string, extent, int) error
	var total int64
	scan = func(prefix string, dir extent, depth int) error {
		total += dir.n
		if seen[dir.start] || dir.n > 64<<20 || total > 512<<20 || depth > 128 || dir.start > c.size-dir.n {
			return errors.New("ISO 目录异常")
		}
		seen[dir.start] = true
		var spans []extent
		var pending string
		for off := int64(0); off < dir.n; off += block {
			data, err := c.read(dir.start+off, min(int64(block), dir.n-off))
			if err != nil {
				return err
			}
			for len(data) > 0 && data[0] != 0 {
				size := int(data[0])
				if size < 34 || size > len(data) {
					return io.ErrUnexpectedEOF
				}
				rec := data[:size]
				data = data[size:]
				idlen := int(rec[32])
				if idlen == 0 || idlen > size-33 {
					return io.ErrUnexpectedEOF
				}
				id := rec[33 : 33+idlen]
				if idlen == 1 && (id[0] == 0 || id[0] == 1) {
					continue
				}
				name := string(id)
				if joliet != nil {
					if idlen%2 != 0 {
						return errors.New("Joliet 文件名无效")
					}
					chars := make([]uint16, idlen/2)
					for i := range chars {
						chars[i] = binary.BigEndian.Uint16(id[i*2:])
					}
					name = string(utf16.Decode(chars))
				}
				if k := strings.LastIndexByte(name, ';'); k > 0 {
					if _, x := strconv.ParseUint(name[k+1:], 10, 32); x == nil {
						name = name[:k]
					}
				}
				name = strings.TrimSuffix(name, ".")
				if joliet == nil {
					// Rock Ridge: accept ordinary NM names, never follow SL symlinks.
					for at := (34 + idlen) &^ 1; at+4 <= size; {
						n := int(rec[at+2])
						if n < 4 || n > size-at {
							break
						}
						if string(rec[at:at+2]) == "SL" {
							return errors.New("不支持链接条目")
						}
						if string(rec[at:at+2]) == "NM" && n >= 6 && rec[at+4] == 0 {
							name = string(rec[at+5 : at+n])
						}
						at += n
					}
				}
				if name == "." || name == ".." || name == "" || strings.ContainsAny(name, "/\\\x00") {
					return fmt.Errorf("ISO 文件名无效 %q", name)
				}
				name = prefix + name
				if _, e := canonicalName(name); e != nil {
					return e
				}
				x := extentOf(rec)
				if x.start > c.size-x.n || rec[26] != 0 || rec[27] != 0 {
					return errors.New("ISO 文件范围异常")
				}
				if pending != "" && name != pending {
					return errors.New("ISO 多段文件不完整")
				}
				dt := time.Date(1900+int(rec[18]), time.Month(rec[19]), int(rec[20]), int(rec[21]), int(rec[22]), int(rec[23]), 0, time.FixedZone("", int(int8(rec[24]))*900))
				if rec[25]&2 != 0 {
					if pending != "" {
						return io.ErrUnexpectedEOF
					}
					if e := c.add(name, 0, 0, true, dt, nil); e != nil {
						return e
					}
					if e := scan(name+"/", x, depth+1); e != nil {
						return e
					}
					continue
				}
				if rec[25]&128 != 0 {
					if len(spans) > 65535 {
						return errors.New("ISO 文件分段过多")
					}
					spans = append(spans, x)
					pending = name
					continue
				}
				if pending == "" {
					if e := c.add(name, x.start, x.n, false, dt, nil); e != nil {
						return e
					}
					continue
				}
				parts := append(spans, x)
				spans = nil
				pending = ""
				var length int64
				for _, p := range parts {
					length += p.n
				}
				if e := c.b.add(entry{name: name, size: length, packed: length, mod: dt, open: func() (io.ReadCloser, error) {
					sources := make([]io.Reader, 0, len(parts))
					for _, p := range parts {
						sources = append(sources, io.NewSectionReader(c.r, p.start, p.n))
					}
					return io.NopCloser(io.MultiReader(sources...)), nil
				}}); e != nil {
					return e
				}
			}
		}
		if pending != "" {
			return io.ErrUnexpectedEOF
		}
		return nil
	}
	return scan("", extentOf(desc[156:]), 0)
}
