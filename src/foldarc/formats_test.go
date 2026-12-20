package main

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"image/color"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ulikunitz/xz/lzma"
)

func TestExtendedArchives(t *testing.T) {
	ctx := context.Background()
	folder := images(t)
	for _, ext := range []string{"tar.xz", "tar.lz4", "tar.br", "tar.lzma", "tar.zlib", "tar.bz2", "tar.sz", "txz", "tlz4", "tzst", "cbt"} {
		t.Run(ext, func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "图片包."+ext)
			must(t, pack(ctx, []string{folder}, dst, "fast", nil))
			b, err := openBook(ctx, dst, "")
			must(t, err)
			defer b.Close()
			if len(b.photos) != 3 || len(b.items) != 6 || stem(dst) != "图片包" {
				t.Fatal(len(b.items), len(b.photos), stem(dst))
			}
			must(t, b.unpack(ctx, "", nil, false, nil))
			_, err = b.readFrame(ctx, 2)
			must(t, err)
			dir := filepath.Join(t.TempDir(), "output")
			must(t, b.unpack(ctx, dir, nil, false, nil))
			checkBytes(t, filepath.Join(dir, "漫画", "说明.txt"), []byte("你好"))
		})
	}
}
func checkBytes(t *testing.T, file string, want []byte) {
	t.Helper()
	data, err := os.ReadFile(file)
	must(t, err)
	if !bytes.Equal(data, want) {
		t.Fatalf("content mismatch: %d vs %d bytes", len(data), len(want))
	}
}
func TestSingleStreams(t *testing.T) {
	ctx := context.Background()
	for _, ext := range []string{"gz", "xz", "zst", "br", "lz4", "sz", "lzma", "bz2", "zlib"} {
		t.Run(ext, func(t *testing.T) {
			base := t.TempDir()
			file := filepath.Join(base, "压缩测试.txt")
			dst := file + "." + ext
			if pack(ctx, []string{base}, dst, "fast", nil) == nil {
				t.Fatal("packed directory into a stream")
			}
			if pack(ctx, []string{file, file}, dst, "fast", nil) == nil {
				t.Fatal("packed multiple files into a stream")
			}
			for i, mode := range []string{"fast", "normal", "max"} {
				want := bytes.Repeat([]byte("FoldArc/压缩"), i*3000)
				must(t, os.WriteFile(file, want, 0600))
				dst := filepath.Join(t.TempDir(), filepath.Base(dst))
				must(t, pack(ctx, []string{file}, dst, mode, nil))
				b, err := openBook(ctx, dst, "")
				must(t, err)
				defer b.Close()
				if len(b.items) != 1 || b.total != int64(len(want)) {
					t.Fatal("bad stream size", b.total)
				}
				must(t, b.unpack(ctx, "", nil, false, nil))
				out := filepath.Join(t.TempDir(), "unpack")
				must(t, b.unpack(ctx, out, nil, false, nil))
				checkBytes(t, filepath.Join(out, filepath.Base(file)), want)
			}
		})
	}
}
func TestSingleReadOnlyCodecs(t *testing.T) {
	ctx := context.Background()
	for _, ext := range []string{"bz2", "lzma", "zlib"} {
		var buf bytes.Buffer
		switch ext {
		case "bz2":
			data, err := hex.DecodeString("425a6839314159265359648cbb73000000010038002000219819846177245385090648cbb730")
			must(t, err)
			buf.Write(data)
		case "lzma":
			w, err := lzma.NewWriter(&buf)
			must(t, err)
			_, err = w.Write([]byte("abc"))
			must(t, err)
			must(t, w.Close())
		case "zlib":
			w := zlib.NewWriter(&buf)
			_, err := w.Write([]byte("abc"))
			must(t, err)
			must(t, w.Close())
		}
		file := filepath.Join(t.TempDir(), "test."+ext)
		must(t, os.WriteFile(file, buf.Bytes(), 0600))
		b, err := openBook(ctx, file, "")
		must(t, err)
		defer b.Close()
		out := filepath.Join(t.TempDir(), "out")
		must(t, b.unpack(ctx, out, nil, false, nil))
		checkBytes(t, filepath.Join(out, "test"), []byte("abc"))
	}
}
func TestDocumentContainersAndZIPCodecs(t *testing.T) {
	ctx := context.Background()
	var z bytes.Buffer
	w := zip.NewWriter(&z)
	for method, kind := range map[uint16]string{20: "zst", 93: "zst", 95: "xz"} {
		var buf bytes.Buffer
		c, err := streamWriter(&buf, kind, "fast")
		must(t, err)
		data := []byte("test")
		_, err = c.Write(data)
		must(t, err)
		must(t, c.Close())
		f, err := w.CreateRaw(&zip.FileHeader{Name: kind + strconv.Itoa(int(method)), Method: method, CRC32: crc32.ChecksumIEEE(data), UncompressedSize64: uint64(len(data)), CompressedSize64: uint64(buf.Len())})
		must(t, err)
		_, err = f.Write(buf.Bytes())
		must(t, err)
	}
	must(t, w.Close())
	for _, ext := range []string{"docx", "epub", "apk", "jar", "bin"} {
		file := filepath.Join(t.TempDir(), "test."+ext)
		if pack(ctx, []string{images(t)}, file, "normal", nil) == nil {
			t.Fatal("write to read-only extension", ext)
		}
		must(t, os.WriteFile(file, z.Bytes(), 0600))
		b, err := openBook(ctx, file, "")
		must(t, err)
		defer b.Close()
		if b.total != 12 {
			t.Fatal(b.total)
		}
		must(t, b.unpack(ctx, "", nil, false, nil))
	}
}
func TestPhotoCodecs(t *testing.T) {
	raw, err := os.ReadFile("../ui/assets/foldarc.ico")
	must(t, err)
	im, err := decodePhoto(raw)
	must(t, err)
	if im.Bounds().Dx() <= 0 {
		t.Fatal("icon")
	}
	raw[2] = 2
	_, err = decodePhoto(raw)
	must(t, err)
	qoi := []byte("qoif\x00\x00\x00\x03\x00\x00\x00\x01\x04\x00\xff\x01\x02\x03\x04\xc1\x00\x00\x00\x00\x00\x00\x00\x01")
	im, err = decodePhoto(qoi)
	must(t, err)
	if im.At(2, 0) != (color.NRGBA{1, 2, 3, 4}) {
		t.Fatal("run")
	}
	binary.BigEndian.PutUint32(qoi[4:], 40000001)
	if _, err := decodePhoto(qoi); err == nil {
		t.Fatal("oversized image")
	}
}
func TestArchiveExtensionRegistry(t *testing.T) {
	filters := archiveFilters()
	for ext := range archiveKinds {
		name := "示例." + strings.ToUpper(ext)
		if formatOf(name) != ext || stem(name) != "示例" || !strings.Contains(filters, "*"+filepath.Ext("x."+ext)) {
			t.Fatal("unknown extension", name)
		}
	}
	t.Log(len(archiveKinds), "extensions", len(pictureExts), "image extensions")
}

func TestStreamCancelAndCorruption(t *testing.T) {
	source := filepath.Join(t.TempDir(), "raw")
	must(t, os.WriteFile(source, bytes.Repeat([]byte("source"), 100000), 0600))
	for _, kind := range []string{"zst", "tar.br", "gz", "tar.lz4", "xz"} {
		dst := source + "." + kind
		ctx, cancel := context.WithCancel(context.Background())
		err := pack(ctx, []string{source}, dst, "fast", func(_, _ int64, _ string) { cancel() })
		cancel()
		if err == nil {
			t.Fatal("ignored cancellation", kind)
		}
		if _, err = os.Stat(dst); !os.IsNotExist(err) {
			t.Fatal("incomplete output left on disk", kind)
		}
	}
	must(t, os.WriteFile(source+".gz", []byte("invalid"), 0600))
	if b, err := openBook(context.Background(), source+".gz", ""); err == nil {
		b.Close()
		t.Fatal("accepted invalid stream")
	}
}

func TestDistributionContainers(t *testing.T) {
	ctx := context.Background()
	for ext, base := range map[string]string{"crate": "tar.gz", "gem": "tar", "ova": "tar", "conda": "zip", "wgt": "zip"} {
		dir := t.TempDir()
		file := filepath.Join(dir, "manifest.txt")
		must(t, os.WriteFile(file, []byte("test"), 0600))
		original := filepath.Join(dir, "app."+base)
		must(t, pack(ctx, []string{file}, original, "fast", nil))
		dst := filepath.Join(dir, "app."+strings.ToUpper(ext))
		must(t, os.Rename(original, dst))
		b, err := openBook(ctx, dst, "")
		must(t, err)
		if len(b.items) != 1 || b.items[0].name != "manifest.txt" {
			t.Fatal(ext, b.items)
		}
		must(t, b.unpack(ctx, "", nil, false, nil))
		b.Close()
	}
}

func TestContainerIdentityWinsOverWrongSuffix(t *testing.T) {
	for _, tc := range []struct{ header, kind string }{
		{"Rar!\x1a\x07\x00", "rar"},
		{"Rar!\x1a\x07\x01\x00", "rar"},
		{"Rar!\x1a\x07", "zip"},
		{"Rar!\x1a\x07\x02", "zip"},
		{"7z\xbc\xaf\x27\x1c", "7z"},
		{"MZ", "zip"},
	} {
		if got := actualContainer("zip", strings.NewReader(tc.header)); got != tc.kind {
			t.Errorf("header %x returned %s", tc.header, got)
		}
	}
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	w, e := z.Create("entry.txt")
	must(t, e)
	_, e = w.Write([]byte("text"))
	must(t, e)
	must(t, z.Close())
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "mislabelled.rar")
	must(t, os.WriteFile(path, data.Bytes(), 0600))
	var d previewData
	must(t, d.archiveDirectory(ctx, bytes.NewReader(data.Bytes()), int64(data.Len()), "rar"))
	b, e := openBook(ctx, path, "")
	must(t, e)
	defer b.Close()
	if b.kind != "zip" || b.formatForUpdate() != "" || len(b.items) != 1 || d.Kind != "archive" {
		t.Fatal("mismatched archive was misread or writable")
	}
}
