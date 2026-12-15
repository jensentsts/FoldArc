package main

import (
	"archive/tar"
	"archive/zip"
	"cmp"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"slices"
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
	shelf                        *shelfListing
	tab                          *archiveTab
	projection                   *projection
	drives                       []driveView
	local, nested, sources       bool
	outerFile, tempDir, password string
	tempBytes                    int64
	section                      *io.SectionReader
	mountOnly                    bool
	mounted                      disc
	parts                        *volumeSet
	source                       *zipSource
	snapshot                     os.FileInfo
	rawZIP                       *zip.Reader
	encrypted                    bool
	tree                         *directoryIndex
	file, kind                   string
	albumDir                     string
	albumRoot                    tempRoot
	items                        []entry
	photos                       []int
	total                        int64
	close                        func() error
	stream                       func(context.Context, visitor) error
}

func (b *book) Close() {
	if b != nil && b.parts != nil {
		b.parts.Close()
	}
	if b != nil && b.close != nil {
		b.close()
		b.close = nil
	}
	if b != nil {
		b.password = ""
		if b.tempDir != "" {
			_ = os.RemoveAll(b.tempDir)
			b.tempDir = ""
		}
	}
}
func natural(a, b string) bool { return naturalCompare(a, b) < 0 }

func naturalCompare(a, b string) int {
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
			u, v := l, r
			for u < i && a[u] == '0' {
				u++
			}
			for v < j && b[v] == '0' {
				v++
			}
			if i-u != j-v {
				return (i - u) - (j - v)
			}
			if d := strings.Compare(a[u:i], b[v:j]); d != 0 {
				return d
			}
			if i-l != j-r {
				return (i - l) - (j - r)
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
			return int(x) - int(y)
		}
		i++
		j++
	}
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	return strings.Compare(a, b)
}
func (b *book) add(e entry) error {
	if len(b.items) >= maxEntries || e.size < 0 || e.size > 1<<62-b.total {
		return errors.New("条目数或展开大小超出限制")
	}
	if !b.local {
		e.name = strings.ReplaceAll(e.name, "\\", "/")
	}
	if len(e.name) > 32768 || !utf8.ValidString(e.name) || strings.IndexByte(e.name, 0) >= 0 {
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
	return openSource(ctx, file, pw, nil)
}
func openSource(ctx context.Context, file, pw string, section *io.SectionReader) (*book, error) {
	if section != nil {
		b := &book{file: file, kind: formatOf(file), section: section}
		return b.finishIndex(ctx, pw)
	}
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
			if parts.starts != nil {
				last := len(parts.names) - 1
				b.file = parts.names[last]
				b.snapshot = parts.info[last]
				b.kind = "zip"
			}
		}
		if b.kind == "" {
			b.kind = detectKind(b.file)
		}
		// Freeze Windows' lazy file ID before a path can be replaced.
		if !os.SameFile(fi, fi) {
			return nil, errors.New("无法检查原压缩包")
		}
		return b.finishIndex(ctx, pw)
	}
	b.sortPhotos()
	return b, nil
}
func (b *book) finishIndex(ctx context.Context, pw string) (result *book, err error) {
	defer func() {
		if result == nil {
			b.Close()
		}
	}()
	if err := b.index(ctx, pw); err != nil {
		return nil, err
	}
	if b.encrypted {
		b.password = pw
	}
	b.sortPhotos()
	return b, nil
}
func (b *book) sortPhotos() {
	count := 0
	for i := range b.items {
		if b.items[i].picture {
			count++
		}
	}
	b.photos = make([]int, 0, count)
	for i := range b.items {
		if b.items[i].picture {
			b.photos = append(b.photos, i)
		}
	}
	slices.SortFunc(b.photos, func(i, j int) int {
		if d := naturalCompare(b.items[i].name, b.items[j].name); d != 0 {
			return d
		}
		return cmp.Compare(i, j)
	})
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
		if len(z.File) > maxEntries {
			return errors.New("条目数或展开大小超出限制")
		}
		// Leave room for implicit folders without another full entry-slice copy.
		b.items = make([]entry, 0, min(maxEntries, len(z.File)+len(z.File)/32))
		b.rawZIP = z
		registerZIPReaders(z)
		var encrypted *securezip.Reader
		verified := false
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
			if (f.Method == 98 || f.Method == 14) && f.Flags&1 == 0 {
				open = func() (io.ReadCloser, error) {
					raw, err := f.OpenRaw()
					if err != nil {
						return nil, err
					}
					return checkedMethod(f, raw)
				}
			}
			if f.Flags&1 != 0 {
				b.encrypted = true
				if pw == "" {
					return errPassword
				}
				if f.CompressedSize64 > uint64(length) || f.CompressedSize64 > maxExpand {
					return zip.ErrFormat
				}
				if f.Method != 99 {
					open = func() (io.ReadCloser, error) { return openLegacy(f, pw) }
				} else {
					n := aesKeyBytes(f)
					if n == 0 || f.CompressedSize64 < uint64(n/2+12) {
						return zip.ErrFormat
					}
					if encrypted == nil {
						encrypted, err = securezip.NewReader(src, length)
						if err != nil {
							return err
						}
						if len(encrypted.File) != len(z.File) {
							return errors.New("ZIP 目录不一致")
						}
					}
					ef := encrypted.File[i]
					if ef.CompressedSize64 != f.CompressedSize64 || ef.UncompressedSize64 != f.UncompressedSize64 {
						return zip.ErrFormat
					}
					ef.SetPassword(pw)
					ef.DeferAuth = f.CompressedSize64 > bufferedAES
					open = ef.Open
				}
				if !verified && !f.FileInfo().IsDir() {
					r, err := open()
					if err != nil {
						return err
					}
					if err = r.Close(); err != nil {
						return err
					}
					verified = true
				}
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

		if err = probe7z(ctx, z.File); err != nil {
			return err
		}
		b.encrypted = pw != ""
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
			var options []rardecode.Option
			if pw != "" {
				options = append(options, rardecode.Password(pw))
			}
			var r *rardecode.Reader
			if b.parts != nil || b.section != nil {
				src, err := b.streamSource()
				if err != nil {
					return err
				}
				defer src.Close()
				r, err = rardecode.NewReader(src, options...)
				if err != nil {
					return err
				}
			} else {
				rc, err := rardecode.OpenReader(b.file, options...)
				if err != nil {
					return err
				}
				defer rc.Close()
				r = &rc.Reader
			}
			for i := 0; ; i++ {
				h, err := r.Next()
				if err == io.EOF {
					return nil
				}
				if err != nil {
					return err
				}
				if (h.Encrypted || h.HeaderEncrypted) && !b.encrypted {
					if pw == "" {
						return errPassword
					}
					if h.Encrypted && !h.IsDir {
						if _, x := io.Copy(io.Discard, io.LimitReader(cancelReader{ctx, r}, 64<<10)); x != nil {
							if ctx.Err() != nil {
								return ctx.Err()
							}
							return errPassword
						}
					}
					b.encrypted = true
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
	if b.projection != nil {
		return b.projection.each(ctx, b, ids, v)
	}
	if b.stream != nil {
		count := 0
		err := b.stream(ctx, func(i int, e entry, r io.Reader) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if i < 0 || i >= len(b.items) || b.items[i].dir != (e.dir || e.size == 0 && strings.HasSuffix(e.name, "\\")) || !b.items[i].dir && b.items[i].size != e.size || b.items[i].name != strings.ReplaceAll(e.name, "\\", "/") {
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
			if id < 0 || id >= len(b.items) {
				return errors.New("压缩包已更改，请重新打开")
			}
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
		if b.encrypted && b.rawZIP != nil {
			if i >= len(b.rawZIP.File) {
				return errors.New("压缩包已更改，请重新打开")
			}
			f := b.rawZIP.File[i]
			if f.Flags&1 != 0 && f.Method == 99 && f.CompressedSize64 > bufferedAES {
				if err := authenticateAES(ctx, f, b.password); err != nil {
					return err
				}
			}
		}
		if err := visitMember(i, e, v); err != nil {
			return err
		}
	}
	return nil
}

// Close the stream on cancellation and during decoder error unwinding.
// A successful early stop still needs to surface close-time integrity errors.
func visitMember(i int, e entry, v visitor) (err error) {
	if e.open == nil {
		return errors.New("压缩包已更改，请重新打开")
	}
	r, err := e.open()
	if err != nil {
		return err
	}
	if r == nil {
		return io.ErrUnexpectedEOF
	}
	defer func() {
		if closeErr := r.Close(); closeErr != nil && (err == nil || err == errFrameDone) {
			err = closeErr
		}
	}()
	if e.crc == 0 {
		return v(i, e, r)
	}
	h := crc32.NewIEEE()
	err = v(i, e, io.TeeReader(r, h))
	if (err == nil || errors.Is(err, errFrameDone)) && h.Sum32() != e.crc {
		return errors.New("7Z CRC 校验失败，请检查密码或压缩包")
	}
	return err
}
