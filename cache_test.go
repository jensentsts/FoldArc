package main

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPackSkipsOnlyAlbumCaches(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "photos")
	for _, name := range []string{".FoldArc-cache", ".archive-cache/gallery-452/images", ".other-cache"} {
		d := filepath.Join(src, name)
		must(t, os.MkdirAll(d, 0700))
		must(t, os.WriteFile(filepath.Join(d, "note.txt"), []byte("local"), 0600))
	}
	out := filepath.Join(dir, "test.zip")
	must(t, pack(context.Background(), []string{src}, out, "normal", nil))
	z, err := zip.OpenReader(out)
	must(t, err)
	defer z.Close()
	count := 0
	for _, f := range z.File {
		if !f.FileInfo().IsDir() {
			count++
			if f.Name != "photos/.other-cache/note.txt" {
				t.Fatalf("unexpected item %s", f.Name)
			}
		}
	}
	if count != 1 {
		t.Fatal("unrelated cache contents lost")
	}
}
