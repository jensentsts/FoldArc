package main

import (
	"archive/tar"
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bodgit/sevenzip"
	"github.com/nwaples/rardecode/v2"
	securezip "github.com/yeka/zip"
	"golang.org/x/text/encoding/simplifiedchinese"
)

const maxEntries = 1000000
const maxImage = 128 << 20
const maxGallery = 8 << 30
const maxExpand = 64 << 30

type entry struct {
	name         string
	size, packed int64
	mod          time.Time
	dir, picture bool
	crc          uint32
	id           int
	open         func() (io.ReadCloser, error)
}
type visitor func(int, entry, io.Reader) error
type zipSource struct{ *os.File }
type book struct {
	mountOnly  bool
	mounted    disc
	parts      *volumeSet
	source     *zipSource
	snapshot   os.FileInfo
	rawZIP     *zip.Reader
	encrypted  bool
	tree       *directoryIndex
	file, kind string
	albumDir   string
	items      []entry
	photos     []int
	total      int64
	close      func() error
	stream     func(context.Context, visitor) error
}

func (b *book) Close() {
	if b != nil && b.parts != nil {
		b.parts.Close()
	}
	if b != nil && b.close != nil {
		b.close()
	}
}
func natural(a, b string) bool {
	for i, j := 0, 0; i < len(a) && j < len(b); {
		x, y := a[i], b[j]
		if x >= '0' && x <= '9' && y >= '0' && y <= '9' {
			l, r := i, j
			for i < len(a) && a[i] >= '0' && a[i] <= '9' {
				i++
			}
			for j < len(b) && b[j] >= '0' && b[j] <= '9' {
				j++
			}
			u, v := strings.TrimLeft(a[l:i], "0"), strings.TrimLeft(b[r:j], "0")
			if len(u) != len(v) {
				return len(u) < len(v)
			}
			if u != v {
				return u < v
			}
			if i-l != j-r {
				return i-l < j-r
			}
			continue
		}
		if x >= 'A' && x <= 'Z' {
			x += 32
		}
		if y >= 'A' && y <= 'Z' {
			y += 32
		}
		if x != y {
			return x < y
		}
		i++
		j++
	}
	if len(a) != len(b) {
		return len(a) < len(b)
	}
	return a < b
}
func (b *book) add(e entry) error {
	if len(b.items) >= maxEntries || e.size < 0 || e.size > 1<<62-b.total {
		return errors.New("条目数或展开大小超出限制")
	}
	e.name = strings.ReplaceAll(e.name, "\\", "/")
	if len(e.name) > 32768 || !utf8.ValidString(e.name) {
		return errors.New("无法解析文件名")
	}
	if strings.HasSuffix(e.name, "/") && e.size == 0 {
		e.dir = true
	}
	e.picture = !e.dir && picture(e.name)
	e.id = len(b.items)
	if !e.dir {
		b.total += e.size
	}
	b.items = append(b.items, e)
	return nil
}
func openBook(ctx context.Context, file, pw string) (*book, error) {
	file, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	b := &book{file: file, kind: formatOf(file), snapshot: fi}
	if fi.IsDir() || picture(file) {
		b.kind = "folder"
		if !fi.IsDir() {
			b.file = filepath.Dir(file)
		}
		files, err := os.ReadDir(b.file)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if !picture(f.Name()) || !f.Type().IsRegular() {
				continue
			}
			info, err := f.Info()
			if err != nil {
				continue
			}
			p := filepath.Join(b.file, f.Name())
			if err = b.add(entry{name: f.Name(), size: info.Size(), packed: -1, mod: info.ModTime(), open: func() (io.ReadCloser, error) { return os.Open(p) }}); err != nil {
				return nil, err
			}
		}
		if len(b.items) == 0 {
			return nil, errors.New("文件夹中没有支持的图片")
		}
	} else {
		if !fi.Mode().IsRegular() {
			return nil, errors.New("请选择普通文件")
		}
		parts, x := openVolumes(ctx, file)
		if x != nil {
			return nil, x
		}
		if parts != nil {
			b.parts = parts
			b.file = parts.names[0]
			b.snapshot = parts.info[0]
			base, _ := volumeNumber(b.file)
			b.kind = formatOf(base)
		}
		if b.kind == "" {
			b.kind = detectKind(b.file)
		}
		// Freeze Windows' lazy file ID before a path can be replaced.
		if !os.SameFile(fi, fi) {
			return nil, errors.New("无法检查原压缩包")
		}
		if err = b.index(ctx, pw); err != nil {
			b.Close()
			return nil, err
		}
	}
	for i, e := range b.items {
		if e.picture {
			b.photos = append(b.photos, i)
		}
	}
	sort.SliceStable(b.photos, func(i, j int) bool { return natural(b.items[b.photos[i]].name, b.items[b.photos[j]].name) })
	return b, nil
}
func (b *book) index(ctx context.Context, pw string) error {
	kind := archiveKinds[b.kind]
	switch kind {
	case "zip":
		src, length, err := b.sourceAt()
		if err != nil {
			return err
		}
		z, err := zip.NewReader(src, length)
		if err != nil {
			return err
		}
		b.rawZIP = z
		registerZIPReaders(z)
		var encrypted *securezip.Reader
		for i, f := range z.File {
			if err = ctx.Err(); err != nil {
				return err
			}
			name := f.Name
			if f.NonUTF8 && !utf8.ValidString(name) {
				if v, x := simplifiedchinese.GB18030.NewDecoder().String(name); x == nil {
					name = v
				}
			}
			open := f.Open
			if f.Flags&1 != 0 {
				b.encrypted = true
				if pw == "" {
					return errors.New("需要密码，请在「设置 → 密码与缓存」中打开")
				}
				if encrypted == nil {
					encrypted, err = securezip.NewReader(src, length)
					if err != nil {
						return err
					}

					if len(z.File) != len(encrypted.File) {
						return errors.New("ZIP 目录不一致")
					}
				}
				ef := encrypted.File[i]
				if ef.CompressedSize64 > 128<<20 || ef.CompressedSize64 != f.CompressedSize64 {
					return errors.New("加密 ZIP 条目异常或超过 128 MiB")
				}
				ef.SetPassword(pw)
				open = ef.Open
			}
			if f.Mode()&os.ModeSymlink != 0 {
				return errors.New("此版本不展开符号链接")
			}
			if err = b.add(entry{name: name, size: int64(f.UncompressedSize64), packed: int64(f.CompressedSize64), dir: f.FileInfo().IsDir(), mod: f.Modified, open: open}); err != nil {
				return err
			}
		}
	case "7z":
		src, length, err := b.sourceAt()
		if err != nil {
			return err
		}
		z, err := sevenzip.NewReaderWithPassword(src, length, pw)
		if err != nil {
			return err
		}

		for _, f := range z.File {
			if err = ctx.Err(); err != nil {
				return err
			}
			if f.Mode()&os.ModeSymlink != 0 {
				return errors.New("此版本不展开符号链接")
			}
			if err = b.add(entry{name: f.Name, size: int64(f.UncompressedSize), crc: f.CRC32, packed: -1, dir: f.FileInfo().IsDir(), mod: f.Modified, open: f.Open}); err != nil {
				return err
			}
		}
	case "ar", "cpio", "iso":
		return b.indexContainer(ctx, kind)
	case "rar":
		b.stream = func(ctx context.Context, v visitor) error {
			r, err := rardecode.OpenReader(b.file, rardecode.Password(pw))
			if err == nil {
				defer r.Close()
			}
			if err != nil {
				return err
			}
			for i := 0; ; i++ {
				h, err := r.Next()
				if err == io.EOF {
					return nil
				}
				if err != nil {
					return err
				}
				if h.LinkType != 0 || h.Mode()&os.ModeSymlink != 0 {
					return errors.New("不支持链接条目")
				}
				if err = v(i, entry{name: h.Name, size: h.UnPackedSize, packed: h.PackedSize, dir: h.IsDir, mod: h.ModificationTime}, r); err != nil {
					return err
				}
			}
		}
	case "":
		return errors.New("无法识别压缩格式")
	default:
		if kind == "tar" || strings.HasPrefix(kind, "tar.") {
			b.stream = b.tarStream
		} else {
			return b.indexSingle(ctx, kind)
		}
	}
	if b.stream != nil {
		return b.stream(ctx, func(_ int, e entry, _ io.Reader) error { return b.add(e) })
	}
	return nil
}

type cancelReader struct {
	ctx context.Context
	r   io.Reader
}

func (c cancelReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
func (b *book) tarStream(ctx context.Context, v visitor) error {
	return b.readTar(ctx, func(i int, e entry, r io.Reader, _ *tar.Header) error { return v(i, e, r) })
}
func (b *book) readTar(ctx context.Context, v func(int, entry, io.Reader, *tar.Header) error) error {
	f, err := b.streamSource()
	if err != nil {
		return err
	}
	defer f.Close()
	codec := strings.TrimPrefix(archiveKinds[b.kind], "tar.")
	decoded, err := streamReader(cancelReader{ctx, f}, codec)
	if err != nil {
		return err
	}
	defer decoded.Close()
	// Bound even the discarded entries and the padding after TAR end markers.
	src := &io.LimitedReader{R: cancelReader{ctx, decoded}, N: maxExpand + (2 << 30) + 1}
	t := tar.NewReader(src)
	for i := 0; ; i++ {
		h, err := t.Next()
		if err == io.EOF {
			_, err = io.Copy(io.Discard, src)
			if src.N == 0 {
				return errors.New("TAR 数据流超过安全上限")
			}
			return err
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeDir && h.Typeflag != tar.TypeReg {
			return fmt.Errorf("不支持特殊条目 %q", h.Name)
		}
		if err = v(i, entry{name: h.Name, size: h.Size, packed: -1, dir: h.FileInfo().IsDir(), mod: h.ModTime}, t, h); err != nil {
			return err
		}
	}
}

// A sequential archive is traversed once per batch, even for a sparse selection.
func (b *book) each(ctx context.Context, ids map[int]bool, v visitor) error {
	if b.stream != nil {
		count := 0
		err := b.stream(ctx, func(i int, e entry, r io.Reader) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if i >= len(b.items) || b.items[i].dir != (e.dir || e.size == 0 && strings.HasSuffix(e.name, "\\")) || !b.items[i].dir && b.items[i].size != e.size || b.items[i].name != strings.ReplaceAll(e.name, "\\", "/") {
				return errors.New("压缩包已更改，请重新打开")
			}
			count++
			if ids == nil || ids[i] {
				return v(i, b.items[i], r)
			}
			return nil
		})
		want := len(b.items)
		if b.tree != nil {
			want = b.tree.raw
		}
		if err == nil && count != want {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	first, last := 0, len(b.items)
	if len(ids) == 1 {
		for id := range ids {
			first, last = id, id+1
		}
	}
	for i := first; i < last; i++ {
		e := b.items[i]
		if err := ctx.Err(); err != nil {
			return err
		}
		if ids != nil && !ids[i] {
			continue
		}
		if e.dir {
			if err := v(i, e, nil); err != nil {
				return err
			}
			continue
		}
		r, err := e.open()
		if err != nil {
			return err
		}
		if e.crc != 0 {
			h := crc32.NewIEEE()
			err = v(i, e, io.TeeReader(r, h))
			if (err == nil || errors.Is(err, errFrameDone)) && h.Sum32() != e.crc {
				err = errors.New("7Z CRC 校验失败，请检查密码或压缩包")
			}
		} else {
			err = v(i, e, r)
		}
		closeErr := r.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}
