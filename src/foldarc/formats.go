package main

import (
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"github.com/MrOzean/go-zip-ppmd/ppmd"
	bz "github.com/dsnet/compress/bzip2"
	"github.com/klauspost/compress/snappy"
	"github.com/saranrapjs/deflate64"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
	"github.com/pierrec/lz4/v4"
	"github.com/ulikunitz/xz"
	"github.com/ulikunitz/xz/lzma"
)

// Indices are persisted. Append new formats without reordering.
var createFormats = []string{"zip", "tar.zst", "tar.gz", "tar", "cbz", "tar.xz", "tar.lz4", "tar.br", "gz", "xz", "zst", "lz4", "br", "tar.bz2", "bz2", "tar.lzma", "lzma", "tar.zlib", "zlib", "tar.sz", "sz", "7z", "rar", "iso"}

// UI order is independent of the IDs stored in settings.json.
var formatOrder = func() []int {
	result := []int{0, 21, 22, 23, 4}
	for i := range createFormats {
		if !slices.Contains(result, i) {
			result = append(result, i)
		}
	}
	return result
}()

func formatPosition(id int) int { return max(0, slices.Index(formatOrder, id)) }

func singleFormat(kind string) bool {
	return kind != "rar" && kind != "7z" && kind != "iso" && kind != "zip" && kind != "cbz" && kind != "tar" && !strings.HasPrefix(kind, "tar.")
}

// Preserve the actual extension in the list, including compound suffixes.
// The value determines the parser; ZIP-based document packages are read only.
var archiveKinds = map[string]string{
	// Distribution containers. Preserve their original suffix on open.
	"crate": "tar.gz", "gem": "tar", "ova": "tar", "conda": "zip", "wgt": "zip",
	"iso": "iso", "ar": "ar", "a": "ar", "lib": "ar", "deb": "ar", "udeb": "ar", "ipk": "ar", "cpio": "cpio",
	"tar.zlib": "tar.zlib", "tar.sz": "tar.sz", "sz": "sz", "snappy": "sz", "tar.snappy": "tar.sz",
	"tbr": "tar.br", "tlzma": "tar.lzma", "tzstd": "tar.zst", "bz": "bz2", "tar.bz": "tar.bz2",
	"zip": "zip", "cbz": "zip", "zipx": "zip",
	"jar": "zip", "war": "zip", "ear": "zip", "apk": "zip", "aab": "zip", "apks": "zip", "xapk": "zip", "ipa": "zip",
	"epub": "zip", "xpi": "zip", "vsix": "zip", "nupkg": "zip", "whl": "zip", "kmz": "zip", "3mf": "zip",
	"docx": "zip", "pptx": "zip", "xlsx": "zip", "docm": "zip", "pptm": "zip", "xlsm": "zip",
	"odt": "zip", "ods": "zip", "odp": "zip", "odg": "zip", "ora": "zip", "kra": "zip", "sketch": "zip",
	"7z": "7z", "cb7": "7z", "rar": "rar", "cbr": "rar",
	"tar": "tar", "cbt": "tar",
	"tar.gz": "tar.gz", "tgz": "tar.gz", "tar.gzip": "tar.gz",
	"tar.xz": "tar.xz", "txz": "tar.xz", "tar.lzma": "tar.lzma", "tlz": "tar.lzma",
	"tar.zst": "tar.zst", "tzst": "tar.zst", "tar.zstd": "tar.zst",
	"tar.bz2": "tar.bz2", "tbz": "tar.bz2", "tbz2": "tar.bz2", "tar.bzip2": "tar.bz2",
	"tar.lz4": "tar.lz4", "tlz4": "tar.lz4", "tar.br": "tar.br",
	"gz": "gz", "gzip": "gz", "bz2": "bz2", "bzip2": "bz2", "xz": "xz", "lzma": "lzma",
	"lz4": "lz4", "br": "br", "zst": "zst", "zstd": "zst", "zlib": "zlib", "zz": "zlib",
}

func init() {
	// Packages with a standard ZIP central directory, never rewritten in place.
	for _, ext := range strings.Fields("aar apkm appx appxbundle msix msixbundle xap oxt snupkg egg pyz pyzw jmod omnijar hwt mtz mcpack mcaddon mcworld xmind dorico musx mscz sb2 sb3 oxps xps dwfx idml hwpx dotx dotm xltx xltm xlam xlsb potx potm ppsx ppsm ppam sldx sldm thmx vsdx vsdm vstx vstm vssx vssm odf odb odm otg otp ots ott oth odc pages numbers key pk3 pk4 usdz zxp ggb") {
		archiveKinds[ext] = "zip"
	}
}

var pictureExts = []string{"jpg", "jpeg", "jpe", "jif", "jfif", "jfi", "jifp", "png", "apng", "gif", "bmp", "webp", "tiff", "tif", "ico", "cur", "qoi", "svg", "svgz"}

func archivePath(name string) bool {
	base, n := volumeNumber(name)
	return formatOf(base) != "" || n == 1 || zipPartNumber(name) > 0
}
func picture(name string) bool {
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
	for _, known := range pictureExts {
		if ext == known {
			return true
		}
	}
	return false
}
func formatOf(name string) string {
	ext := filepath.Ext(name)
	if ext == "" {
		return ""
	}
	single := strings.ToLower(ext[1:])
	if strings.EqualFold(filepath.Ext(name[:len(name)-len(ext)]), ".tar") && archiveKinds["tar."+single] != "" {
		return "tar." + single
	}
	if archiveKinds[single] != "" {
		return single
	}
	return ""
}
func archiveFilters() string {
	var exts []string
	for ext := range archiveKinds {
		if !strings.Contains(ext, ".") {
			exts = append(exts, ext)
		}
	}
	sort.Strings(exts)
	packages := "*.001;*.z01;*.z02;*." + strings.Join(exts, ";*.")
	photos := "*." + strings.Join(pictureExts, ";*.")
	return "压缩包和图片|" + packages + ";" + photos + "|压缩包和文档包|" + packages + "|图片|" + photos + "|"
}

// Recognize common signatures when opening a renamed archive. Never use
// the sniffed value when choosing an output encoder.
// Only unambiguous container signatures override a filename. An SFX stub,
// a split-volume header, or a short read retains the named decoder.
func containerHeader(h string) string {
	switch {
	case strings.HasPrefix(h, "PK\x03\x04"), strings.HasPrefix(h, "PK\x05\x06"):
		return "zip"
	case strings.HasPrefix(h, "7z\xbc\xaf\x27\x1c"):
		return "7z"
	case strings.HasPrefix(h, "Rar!\x1a\x07\x00"), strings.HasPrefix(h, "Rar!\x1a\x07\x01\x00"):
		return "rar"
	}
	return ""
}

func actualContainer(kind string, r io.ReaderAt) string {
	if kind == "zip" || kind == "rar" || kind == "7z" {
		var head [8]byte
		n, _ := r.ReadAt(head[:], 0)
		if k := containerHeader(string(head[:n])); k != "" {
			return k
		}
	}
	return kind
}

func detectKind(file string) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	var header [512]byte
	n, _ := io.ReadFull(f, header[:])
	h := string(header[:n])
	if kind := containerHeader(h); kind != "" {
		return kind
	}
	switch {
	case strings.HasPrefix(h, "!<arch>\n"):
		return "ar"
	case strings.HasPrefix(h, "070701"), strings.HasPrefix(h, "070702"):
		return "cpio"
	case strings.HasPrefix(h, "\x1f\x8b\x08"):
		return "gz"
	case strings.HasPrefix(h, "BZh"):
		return "bz2"
	case strings.HasPrefix(h, "\xfd7zXZ\x00"):
		return "xz"
	case strings.HasPrefix(h, "\x28\xb5\x2f\xfd"):
		return "zst"
	case strings.HasPrefix(h, "\x04\x22\x4d\x18"):
		return "lz4"
	case len(h) >= 262 && h[257:262] == "ustar":
		return "tar"
	}
	return ""
}

// A stream can wrap one file or a tar archive. Both paths share exactly
// the same decoder limits, cancellation behavior and checksum handling.
func streamReader(src io.Reader, kind string) (io.ReadCloser, error) {
	switch kind {
	case "tar":
		return io.NopCloser(src), nil
	case "gz":
		return gzip.NewReader(src)
	case "sz":
		return io.NopCloser(snappy.NewReader(src)), nil
	case "bz2":
		return io.NopCloser(bzip2.NewReader(src)), nil
	case "lz4":
		return io.NopCloser(lz4.NewReader(src)), nil
	case "br":
		return io.NopCloser(brotli.NewReader(src)), nil
	case "zlib":
		return zlib.NewReader(src)
	case "xz":
		r, err := xz.NewReader(src)
		if err != nil {
			return nil, err
		}
		return io.NopCloser(r), nil
	case "lzma":
		r, err := (lzma.ReaderConfig{DictCap: 128 << 20}).NewReader(src)
		if err != nil {
			return nil, err
		}
		return io.NopCloser(r), nil
	case "zst":
		r, err := zstd.NewReader(src, zstd.WithDecoderMaxMemory(256<<20), zstd.WithDecoderConcurrency(1))
		if err != nil {
			return nil, err
		}
		return r.IOReadCloser(), nil
	}
	return nil, fmt.Errorf("不支持的压缩算法 %q", kind)
}

// Some ZIP producers use codecs other than DEFLATE. Keep the archive/zip
// envelope so the file size and CRC are verified in exactly the same way.
func registerZIPReaders(z interface {
	RegisterDecompressor(uint16, zip.Decompressor)
}) {
	z.RegisterDecompressor(9, deflate64.NewReader)
	for id, codec := range map[uint16]string{12: "bz2", 20: "zst", 93: "zst", 95: "xz"} {
		z.RegisterDecompressor(id, func(src io.Reader) io.ReadCloser {
			r, err := streamReader(src, codec)
			if err != nil {
				return io.NopCloser(decoderError{err})
			}
			return r
		})
	}
}

type decoderError struct{ err error }

func (d decoderError) Read([]byte) (int, error) { return 0, d.err }

func (b *book) indexSingle(ctx context.Context, kind string) error {
	f, length, err := b.sourceAt()
	if err != nil {
		return err
	}
	if length == 0 {
		return io.ErrUnexpectedEOF
	}
	open := func() (io.ReadCloser, error) { return streamReader(io.NewSectionReader(f, 0, length), kind) }
	r, err := open()
	if err != nil {
		return err
	}
	defer r.Close()
	// Sizes in stream headers are optional and gzip only stores 32 low bits.
	// Count with bounded memory, never trust names supplied by a gzip header.
	n, err := io.Copy(io.Discard, io.LimitReader(cancelReader{ctx, r}, maxExpand+1))
	if err != nil {
		return err
	}
	if n > maxExpand {
		return errors.New("文件超过 64 GiB 展开上限")
	}
	name := stem(b.file)
	if base, _ := volumeNumber(b.file); formatOf(base) == "" {
		name += ".out"
	}
	e := entry{name: name, size: n, packed: length, open: open}
	if b.snapshot != nil {
		e.mod = b.snapshot.ModTime()
	}
	return b.add(e)
}

func streamWriter(dst io.Writer, kind, mode string) (io.WriteCloser, error) {
	switch kind {
	case "tar":
		return nil, nil
	case "gz":
		return gzip.NewWriterLevel(dst, zipLevel(mode))
	case "sz":
		return snappy.NewBufferedWriter(dst), nil
	case "zlib":
		return zlib.NewWriterLevel(dst, zipLevel(mode))
	case "lzma":
		return lzma.NewWriter(dst)
	case "bz2":
		lvl := 5
		if mode == "fast" {
			lvl = 1
		} else if mode == "max" {
			lvl = 9
		}
		return bz.NewWriter(dst, &bz.WriterConfig{Level: lvl})
	case "zst":
		level := zstd.SpeedDefault
		if mode == "fast" {
			level = zstd.SpeedFastest
		} else if mode == "max" {
			level = zstd.SpeedBetterCompression
		}
		return zstd.NewWriter(dst, zstd.WithEncoderLevel(level), zstd.WithEncoderConcurrency(2), zstd.WithZeroFrames(true))
	case "xz":
		dict := 4 << 20
		if mode == "fast" {
			dict = 1 << 20
		} else if mode == "max" {
			dict = 8 << 20
		}
		return (xz.WriterConfig{DictCap: dict}).NewWriter(dst)
	case "lz4":
		w := lz4.NewWriter(dst)
		level := lz4.Fast
		if mode == "max" {
			level = lz4.Level5
		} else if mode == "normal" {
			level = lz4.Level1
		}
		if err := w.Apply(lz4.CompressionLevelOption(level), lz4.BlockSizeOption(lz4.Block1Mb)); err != nil {
			return nil, err
		}
		return w, nil
	case "br":
		level := 5
		if mode == "fast" {
			level = 1
		} else if mode == "max" {
			level = 9
		}
		return brotli.NewWriterLevel(dst, level), nil
	}
	return nil, errors.New("无法创建此压缩格式")
}

func readZipLZMA(src io.Reader, size uint64) io.ReadCloser {
	// APPNOTE method 14 carries SDK version, property length and properties.
	var header [9]byte
	if _, e := io.ReadFull(src, header[:]); e != nil || binary.LittleEndian.Uint16(header[2:]) != 5 || binary.LittleEndian.Uint32(header[5:]) > 128<<20 {
		return io.NopCloser(decoderError{zip.ErrFormat})
	}
	h := binary.LittleEndian.AppendUint64(header[4:], size)
	r, e := (lzma.ReaderConfig{DictCap: 128 << 20}).NewReader(io.MultiReader(bytes.NewReader(h), src))
	if e != nil {
		return io.NopCloser(decoderError{e})
	}
	return io.NopCloser(r)
}
func readPPMd(src io.Reader, size uint64) io.ReadCloser {
	var header [2]byte
	if _, e := io.ReadFull(src, header[:]); e != nil {
		return io.NopCloser(decoderError{e})
	}
	bits := binary.LittleEndian.Uint16(header[:])
	mem := uint32((bits>>4)&255) + 1
	if mem > 128 || bits>>12 > 1 || bits&15 == 0 {
		return io.NopCloser(decoderError{zip.ErrFormat})
	}
	r, e := ppmd.NewDecoder(src, int(bits&15)+1, mem<<20, int(bits>>12))
	if e != nil {
		return io.NopCloser(decoderError{e})
	}
	return io.NopCloser(io.LimitReader(r, int64(size)))
}
