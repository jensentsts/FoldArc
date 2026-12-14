package main

import (
	"archive/zip"
	"bytes"
	"context"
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
	must(t, d.zipDirectory(context.Background(), r, int64(buf.Len())))
	if d.Zip == nil || len(d.Zip.Rows) != 1 || d.Zip.Rows[0].Name != "large" || d.Zip.Rows[0].Icon != "dir" {
		t.Fatal(d.Zip)
	}
	a := newApp()
	defer a.shutdown()
	a.v.Screen = "list"
	a.peek.data = d
	a.navigateZip(command{Index: 1, Text: "0"})
	if d.Zip.Path != "/large" || len(d.Zip.Rows) != 1 || d.Zip.Rows[0].Name != "file.bin" {
		t.Fatal(d.Zip)
	}
	a.navigateZip(command{Index: 2, Text: "0"})
	if d.Zip.Picked != -1 {
		t.Fatal("stale selection")
	}
	a.navigateZip(command{Index: 2, Text: "1"})
	if d.Zip.Picked != 2 || d.Zip.Detail == "" {
		t.Fatal(d.Zip)
	}
	a.navigateZip(command{Index: -1, Text: "1"})
	if d.Zip.Dir != 0 || d.Zip.Picked != -1 {
		t.Fatal(d.Zip)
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
		if node.ID <= computerNode {
			t.Fatal(node)
		}
	}
}
func TestVirtualComputerHasNoFileEntries(t *testing.T) {
	b, e := readDirectory(context.Background(), pcPath)
	must(t, e)
	if len(b.items) != 0 || len(b.drives) != len(diskRoots()) {
		t.Fatal(b.drives)
	}
}
