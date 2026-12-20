package main

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGIFTimelineAndBudget(t *testing.T) {
	palette := color.Palette{color.Transparent, color.White, color.Black}
	a := image.NewPaletted(image.Rect(0, 0, 3, 2), palette)
	a.SetColorIndex(0, 0, 1)
	b := image.NewPaletted(image.Rect(1, 0, 2, 1), palette)
	b.SetColorIndex(1, 0, 2)
	c := image.NewPaletted(image.Rect(2, 0, 3, 1), palette)
	c.SetColorIndex(2, 0, 1)
	var buf bytes.Buffer
	must(t, gif.EncodeAll(&buf, &gif.GIF{Image: []*image.Paletted{a, b, c}, Delay: []int{10, 20, 30}, Disposal: []byte{1, 3, 2}}))
	g := buildAnimation(context.Background(), buf.Bytes())
	if g == nil || g.total != 600*time.Millisecond || g.frames[2].pixels[7] != 0 || g.frames[2].pixels[3] != 255 {
		t.Fatal("disposal")
	}
	now := time.Now()
	g.advance(now)
	if g.advance(now.Add(120*time.Millisecond)) != 1 {
		t.Fatal("timing")
	}
	g.control("playMedia", 0)
	g.control("seekMedia", 10000)
	if !g.paused || g.advance(now) != 2 {
		t.Fatal("seek")
	}
	raw := buf.Bytes()
	raw[6] = 255
	raw[7] = 255
	raw[8] = 255
	raw[9] = 255
	if gifBudget(raw) {
		t.Fatal("accepted huge canvas")
	}
}
func TestDirectoryPreviewReadsCentralDirectory(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, err := z.CreateHeader(&zip.FileHeader{Name: "large/file.bin", Method: zip.Store})
	must(t, err)
	_, err = w.Write(make([]byte, 1<<20))
	must(t, err)
	must(t, z.Close())
	d := &previewData{}
	r := &directoryReader{context.Background(), bytes.NewReader(buf.Bytes()), 100 << 10}
	must(t, d.archiveDirectory(context.Background(), r, int64(buf.Len()), "zip"))
	if d.Outline == nil || len(d.Outline.Rows) != 1 || d.Outline.Rows[0].Name != "large" || d.Outline.Rows[0].Icon != "dir" {
		t.Fatal(d.Outline)
	}
	a := newApp()
	defer a.shutdown()
	a.v.Screen = "list"
	a.peek.data = d
	a.navigateOutline(command{Index: 1, Text: "0"})
	if d.Outline.Path != "/large" || len(d.Outline.Rows) != 1 || d.Outline.Rows[0].Name != "file.bin" {
		t.Fatal(d.Outline)
	}
	a.navigateOutline(command{Index: 2, Text: "0"})
	if d.Outline.Picked != -1 {
		t.Fatal("stale selection")
	}
	a.navigateOutline(command{Index: 2, Text: "1"})
	if d.Outline.Picked != 2 || d.Outline.Detail == "" {
		t.Fatal(d.Outline)
	}
	a.navigateOutline(command{Index: -1, Text: "1"})
	if d.Outline.Dir != 0 || d.Outline.Picked != -1 {
		t.Fatal(d.Outline)
	}
}
func TestSourceRemovalKeepsOriginal(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	must(t, os.WriteFile(file, []byte("abc"), 0600))
	a := newApp()
	defer a.shutdown()
	a.stage([]string{file, dir})
	if len(a.v.Rows) != 2 || a.v.Rows[0].Origin != dir || a.v.Rows[0].Display != "sample.txt" || a.v.Rows[1].Icon != "dir" {
		t.Fatal(a.v.Rows)
	}
	a.act(command{Op: "remove", Index: 0})
	if len(a.files) != 1 {
		t.Fatal(a.files)
	}
	_, err := os.Stat(file)
	must(t, err)
}
func TestArchiveDoesNotExposeDiskPlaces(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	a.b = &book{file: "only.zip", kind: "zip"}
	must(t, a.b.add(entry{name: "nested/file.txt"}))
	a.list()
	for _, node := range a.present().Tree {
		if node.ID <= systemRootNode {
			t.Fatal(node)
		}
	}
}
func TestVirtualComputerHasNoFileEntries(t *testing.T) {
	b, e := readDirectory(context.Background(), systemRoot().address)
	must(t, e)
	if len(b.items) != 0 || len(b.drives) != len(diskRoots()) {
		t.Fatal(b.drives)
	}
}

func TestInteractiveArchiveOutlines(t *testing.T) {
	ctx := context.Background()
	dir := images(t)
	for _, format := range []string{"zip", "7z", "rar", "iso", "tar", "tar.gz", "tar.zst"} {
		t.Run(format, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "sample."+format)
			must(t, pack(ctx, []string{dir}, p, "fast", nil))
			b, err := readDirectory(ctx, filepath.Dir(p))
			must(t, err)
			defer b.Close()
			d := &previewData{ext: filepath.Ext(p)[1:]}
			must(t, d.load(ctx, b, 0))
			if d.Outline == nil || d.Outline.Count == 0 || len(d.catalog.nodes) < 3 {
				t.Fatalf("missing preview for %s: %v", format, d.Outline)
			}
			outer := filepath.Join(t.TempDir(), "outer.zip")
			must(t, pack(ctx, []string{p}, outer, "fast", nil))
			nested, err := openBook(ctx, outer, "")
			must(t, err)
			defer nested.Close()
			inner := &previewData{ext: d.ext}
			must(t, inner.load(ctx, nested, 0))
			if inner.Outline == nil || inner.Outline.Total != d.Outline.Total || inner.Outline.Count != d.Outline.Count {
				t.Fatalf("nested preview mismatch for %s: %v", format, inner.Outline)
			}
		})
	}
}

func TestOutlineUsageAndPagination(t *testing.T) {
	var data bytes.Buffer
	w := zip.NewWriter(&data)
	add := func(name string, n int) {
		f, err := w.Create(name)
		must(t, err)
		_, err = f.Write(make([]byte, n))
		must(t, err)
	}
	add("top.dat", 100)
	add("figures/set/one.png", 60)
	add("figures/extra.png", 40)
	add("empty/", 0)
	for i := 0; i < outlinePageSize; i++ {
		add(fmt.Sprintf("item%02d", i), 0)
	}
	must(t, w.Close())
	d := &previewData{}
	must(t, d.archiveDirectory(context.Background(), bytes.NewReader(data.Bytes()), int64(data.Len()), "zip"))
	a := newApp()
	defer a.shutdown()
	a.v.Screen = "list"
	a.peek.data = d
	click := func(id int) { a.navigateOutline(command{Index: id, Text: fmt.Sprint(d.Serial)}) }
	if d.Outline.Rows[0].Name != "empty" || d.Outline.Pages != 2 {
		t.Fatal(d.Outline)
	}
	click(-4)
	if d.Outline.Page != 2 {
		t.Fatal("next page")
	}
	click(-2)
	if d.Outline.Page != 1 || d.Outline.Dir != 0 {
		t.Fatal("root must return to its first page")
	}
	click(-4)
	click(-5)
	v := d.Outline
	if v.Page != 1 || !v.BySize || v.Total != "200 B" || v.Rows[0].Name != "figures" || v.Rows[1].Name != "top.dat" || v.Rows[0].Fraction != .5 || v.Rows[0].Size != "100 B" {
		t.Fatal(v)
	}
	click(v.Rows[0].ID)
	if !d.Outline.BySize || d.Outline.Total != "100 B" || d.Outline.Rows[0].Share != "60.0%" {
		t.Fatal(d.Outline)
	}
	click(-1)
	click(-5)
	if d.Outline.BySize || d.Outline.Rows[0].Name != "empty" {
		t.Fatal(d.Outline)
	}
	click(d.Outline.Rows[0].ID)
	click(-5)
	if len(d.Outline.Rows) != 0 || d.Outline.Total != "0 B" {
		t.Fatal(d.Outline)
	}
	click(-2)
	if d.Outline.Dir != 0 || !d.Outline.BySize {
		t.Fatal(d.Outline)
	}
}
