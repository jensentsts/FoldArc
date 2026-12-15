package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type readProbe func([]byte) (int, error)

func (f readProbe) Read(p []byte) (int, error) { return f(p) }

func TestSizedReadIntegrity(t *testing.T) {
	data := bytes.Repeat([]byte("z"), (1<<20)+3)
	ctx := context.Background()
	for _, size := range []int{0, 1, 65535, 65536, 65537, len(data)} {
		got, err := readSized(ctx, bytes.NewReader(data[:size]), int64(size))
		if err != nil || !bytes.Equal(got, data[:size]) {
			t.Fatal(size, err)
		}
	}
	for _, size := range []int64{-1, 0, 3, int64(len(data)) - 1, int64(len(data)) + 1, maxImage + 1} {
		if _, err := readSized(ctx, bytes.NewReader(data), size); err == nil {
			t.Fatal("size mismatch", size)
		}
	}
	bad := readProbe(func(p []byte) (int, error) { p[0] = 1; return 1, zip.ErrChecksum })
	if _, err := readSized(ctx, bad, 1); !errors.Is(err, zip.ErrChecksum) {
		t.Fatal("lost CRC", err)
	}
	late := io.MultiReader(bytes.NewReader(data), readProbe(func(p []byte) (int, error) { return 0, zip.ErrChecksum }))
	if _, err := readSized(ctx, late, int64(len(data))); !errors.Is(err, zip.ErrChecksum) {
		t.Fatal("lost trailing CRC", err)
	}
	stall := readProbe(func([]byte) (int, error) { return 0, nil })
	if _, err := readSized(ctx, stall, 1); !errors.Is(err, io.ErrNoProgress) {
		t.Fatal("stuck stream", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	partial := readProbe(func(p []byte) (int, error) { cancel(); return len(p), nil })
	if _, err := readSized(ctx, partial, maxImage); !errors.Is(err, context.Canceled) {
		t.Fatal("cancel", err)
	}
}

type closeProbe struct {
	io.Reader
	closed bool
}

func (r *closeProbe) Close() error { r.closed = true; return zip.ErrChecksum }

func TestPictureReaderFailureClosesStream(t *testing.T) {
	r := &closeProbe{Reader: bytes.NewReader([]byte{1})}
	b := &book{items: []entry{{name: "test.jpg", size: 1, open: func() (io.ReadCloser, error) { return r, nil }}}}
	if _, err := b.pictureBytes(context.Background(), 0); !errors.Is(err, zip.ErrChecksum) || !r.closed {
		t.Fatal("ignored close error", err)
	}
	r.closed = false
	r.Reader = readProbe(func([]byte) (int, error) { panic("bad decoder") })
	if _, err := b.pictureBytes(context.Background(), 0); err == nil || !r.closed {
		t.Fatal("stream not closed after failure", err)
	}
}

func TestPreviewSizeAndOwnership(t *testing.T) {
	src := image.NewRGBA(image.Rect(3, 2, 4099, 18))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+3] = 200, 255
	}
	f := previewImage(src)
	if f.w != previewEdge || f.h != 8 || len(f.pixels) != 4*previewEdge*8 {
		t.Fatal("preview dimensions", f.w, f.h)
	}
	channel := 0
	if useBGRA {
		channel = 2
	}
	if f.pixels[channel] != 200 || f.pixels[3] != 255 {
		t.Fatal("channel mismatch", f.pixels[:4])
	}
	canvas := image.NewRGBA(image.Rect(0, 0, 4, 4))
	canvas.SetRGBA(0, 0, color.RGBA{R: 200, A: 255})
	saved := previewImage(canvas)
	clear(canvas.Pix)
	if saved.pixels[channel] != 200 {
		t.Fatal("animated frame was overwritten")
	}
}

func TestBrokenJobAndStaleSelection(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	a.run("broken", func(context.Context, progress) (func(), error) { panic("codec failure") })
	select {
	case done := <-a.update:
		done()
	case <-time.After(3 * time.Second):
		t.Fatal("busy forever")
	}
	if a.v.Busy || !a.v.Failed || a.cancel != nil {
		t.Fatal("job did not fail cleanly")
	}
	completed := false
	a.run("next", func(context.Context, progress) (func(), error) { return func() { completed = true }, nil })
	waitView(t, a, func() bool { return completed && !a.v.Busy })
	b := &book{}
	if err := b.add(entry{name: "invalid\x00name.png"}); err == nil {
		t.Fatal("invalid filename accepted")
	}
	must(t, b.add(entry{name: "test.png", size: 1, open: func() (io.ReadCloser, error) { panic("read failure") }}))
	b.sortPhotos()
	a.b = b
	ctx := context.Background()
	if len(b.readTiles(ctx, []int{-1, 0, 1})) != 0 {
		t.Fatal("invalid tile")
	}
	for _, i := range []int{-1, 0, 1} {
		if _, err := b.readFrame(ctx, i); err == nil {
			t.Fatal(i)
		}
	}
	a.v.Screen = "list"
	a.selection = map[int]bool{7: true}
	if a.present().Current != nil {
		t.Fatal("stale selection")
	}
}

func TestViewSnapshotIsolation(t *testing.T) {
	a := newApp()
	a.lang = 1
	a.cfg.Table.Mode = 2
	a.v.Screen = "list"
	a.v.Draft = true
	a.v.Dir = rootID
	a.v.Rows = []row{{Name: "文件.md", ID: 4, Type: "目录"}}
	a.v.Title = "文件工作台-Archive.zip"
	a.v.Preview = preview{Title: a.v.Title, Kind: "summary"}
	a.v.Preview.pair("大小", "目录")
	a.tiles.items = map[int]tileImage{4: {key: "thumb.png"}}
	v := a.present()
	if v.Rows[0].Thumb != "thumb.png" || v.Rows[0].Type == "目录" || v.Preview.Lines[0].Text == "大小" {
		t.Fatal("missing decoration")
	}
	if v.Title != a.v.Title || v.Preview.Title != v.Title || v.Preview.Lines[0].Right != "目录" || v.Rows[0].Name != "文件.md" {
		t.Fatal("translated user data")
	}
	if a.v.Rows[0].Thumb != "" || a.v.Rows[0].Type != "目录" || a.v.Preview.Lines[0].Text != "大小" {
		t.Fatal("view mutated the model")
	}
	a.v.Rows = nil
	a.v.Draft = false
	a.lang = 0
	if len(a.present().Rows) != 0 {
		t.Fatal("empty list")
	}
}

func TestOversizedSettings(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FOLDARC_CONFIG_DIR", root)
	p := filepath.Join(root, "settings.json")
	must(t, os.WriteFile(p, []byte("{}"), 0600))
	must(t, os.Truncate(p, 1<<24))
	a := newApp()
	a.loadPreferences()
	if !a.settingsError || a.cfg != defaults() {
		t.Fatal("expected safe fallback")
	}
	if _, ok := storedProviderSettings(); ok {
		t.Fatal("accepted corrupt plugin settings")
	}
}

func BenchmarkPreview4K(b *testing.B) {
	src := image.NewRGBA(image.Rect(0, 0, 3840, 2160))
	b.ReportAllocs()
	for b.Loop() {
		if f := previewImage(src); f.w != previewEdge || f.h != 1152 {
			b.Fatal("size")
		}
	}
}
