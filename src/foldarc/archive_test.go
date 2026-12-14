package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"

	"path/filepath"
	"testing"
	"time"
)

func images(t *testing.T) string {
	d := filepath.Join(t.TempDir(), "漫画")
	must(t, os.Mkdir(d, 0700))
	must(t, os.Mkdir(filepath.Join(d, "空目录"), 0700))
	for _, n := range []int{10, 2, 1} {
		p := filepath.Join(d, fmt.Sprintf("第%d张.png", n))
		f, e := os.Create(p)
		must(t, e)
		img := image.NewRGBA(image.Rect(0, 0, 64, 32))
		img.Set(0, 0, color.RGBA{uint8(n), 42, 80, 255})
		must(t, png.Encode(f, img))
		must(t, f.Close())
	}
	must(t, os.WriteFile(filepath.Join(d, "说明.txt"), []byte("你好"), 0600))
	return d
}
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func TestRoundTrip(t *testing.T) {
	ctx := context.Background()
	d := images(t)
	for _, ext := range []string{"zip", "cbz", "tar", "tar.gz", "tar.zst"} {
		t.Run(ext, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "相册."+ext)
			must(t, pack(ctx, []string{d}, out, "fast", nil))
			if pack(ctx, []string{d}, out, "fast", nil) == nil {
				t.Fatal("overwrote")
			}
			b, err := openBook(ctx, out, "")
			must(t, err)
			defer b.Close()
			if len(b.items) != 6 || len(b.photos) != 3 {
				t.Fatal(b)
			}
			for i, n := range []int{1, 2, 10} {
				f, err := b.readFrame(ctx, i)
				must(t, err)
				off := 0
				if useBGRA {
					off = 2
				}
				if int(f.pixels[off]) != n {
					t.Fatal("wrong frame", i)
				}
			}
			dir := filepath.Join(t.TempDir(), "展开")
			must(t, b.unpack(ctx, dir, nil, false, nil))
			a, e := os.ReadFile(filepath.Join(dir, "漫画", "说明.txt"))
			must(t, e)
			if string(a) != "你好" {
				t.Fatal(string(a))
			}
			if b.unpack(ctx, dir, nil, false, nil) == nil {
				t.Fatal("overwrote folder")
			}
			pics := filepath.Join(t.TempDir(), "图")
			must(t, b.unpack(ctx, pics, nil, true, nil))
			files, e := os.ReadDir(pics)
			must(t, e)
			if len(files) != 3 || files[1].Name() != "0000002_第2张.png" {
				t.Fatal(files)
			}
			one := filepath.Join(t.TempDir(), "单张")
			must(t, b.unpack(ctx, one, map[int]bool{b.photos[1]: true}, false, nil))
			files, e = os.ReadDir(filepath.Join(one, "漫画"))
			must(t, e)
			if len(files) != 1 {
				t.Fatal(files)
			}
		})
	}
}
func TestTraversal(t *testing.T) {
	for _, n := range []string{"../x", "A:/x", "/x", "..\\x", "a/../../x", "x:stream", "\\\\server\\p", "x/.. /y"} {
		if _, e := safeName(n); e == nil {
			t.Fatal(n)
		}
	}
	d := t.TempDir()
	p := filepath.Join(d, "bad.zip")
	f, e := os.Create(p)
	must(t, e)
	z := zip.NewWriter(f)
	for _, s := range []string{"ok", "../outside"} {
		r, x := z.Create(s)
		must(t, x)
		_, e = r.Write([]byte("unsafe"))
		must(t, e)
	}
	must(t, z.Close())
	must(t, f.Close())
	ctx := context.Background()
	b, e := openBook(ctx, p, "")
	if e != nil {
		return
	}
	defer b.Close()
	if b.unpack(ctx, filepath.Join(d, "out"), nil, false, nil) == nil {
		t.Fatal("accepted")
	}
	for _, s := range []string{"out", "outside"} {
		if _, e = os.Stat(filepath.Join(d, s)); !os.IsNotExist(e) {
			t.Fatal(s)
		}
	}
}
func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := images(t)
	p := filepath.Join(t.TempDir(), "out.zip")
	if e := pack(ctx, []string{d}, p, "normal", func(int64, int64, string) { cancel() }); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, e := os.Stat(p); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}
func TestOpenFolder(t *testing.T) {
	p := images(t)
	b, e := openBook(context.Background(), p, "")
	must(t, e)
	defer b.Close()
	if len(b.photos) != 3 {
		t.Fatal(b.photos)
	}
}
func TestSample(t *testing.T) {
	if p := os.Getenv("FOLDARC_SAMPLE"); p != "" {
		b, e := openBook(context.Background(), p, "")
		must(t, e)
		defer b.Close()
		t.Log(b.kind, len(b.items), b.total)
		must(t, b.unpack(context.Background(), "", nil, false, nil))
	}
}
func TestGenerate(t *testing.T) {
	if p := os.Getenv("FOLDARC_DEMO"); p != "" {
		must(t, pack(context.Background(), []string{images(t)}, p, "normal", nil))
	}
}
func TestLargeIndex(t *testing.T) {
	if testing.Short() {
		return
	}
	p := filepath.Join(t.TempDir(), "large.zip")
	f, err := os.Create(p)
	must(t, err)
	z := zip.NewWriter(f)
	for i := 0; i < 100000; i++ {
		_, err = z.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("book/%d.jpg", i), Method: zip.Store})
		must(t, err)
	}
	must(t, z.Close())
	must(t, f.Close())
	start := time.Now()
	b, err := openBook(context.Background(), p, "")
	must(t, err)
	defer b.Close()
	if len(b.photos) != 100000 {
		t.Fatal(len(b.photos))
	}
	t.Log("100k empty entries, index and natural ordering", time.Since(start))
}
