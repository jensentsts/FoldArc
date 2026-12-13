package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestEncryptedZip(t *testing.T) {
	d := images(t)
	p := filepath.Join(t.TempDir(), "密文.zip")
	ctx := context.Background()
	must(t, packWithPassword(ctx, []string{d}, p, "normal", "example", nil))
	if b, e := openBook(ctx, p, ""); e == nil {
		b.Close()
		t.Fatal("expected password prompt")
	}
	wrong, e := openBook(ctx, p, "wrong")
	if e == nil {
		defer wrong.Close()
		if wrong.unpack(ctx, "", nil, false, nil) == nil {
			t.Fatal("accepted wrong password")
		}
	}
	b, e := openBook(ctx, p, "example")
	must(t, e)
	defer b.Close()
	must(t, b.unpack(ctx, "", nil, false, nil))
	_, e = b.readFrame(ctx, 1)
	must(t, e)
	out := filepath.Join(t.TempDir(), "解压")
	must(t, b.unpack(ctx, out, nil, false, nil))
	if data, e := os.ReadFile(filepath.Join(out, "漫画", "说明.txt")); e != nil || string(data) != "你好" {
		t.Fatal(string(data), e)
	}
}
func TestAlbumPaths(t *testing.T) {
	d := images(t)
	ctx := context.Background()
	p := filepath.Join(t.TempDir(), "书.zip")
	must(t, pack(ctx, []string{d}, p, "fast", nil))
	b, e := openBook(ctx, p, "")
	must(t, e)
	defer b.Close()
	selected, e := b.album(ctx, 1, nil)
	must(t, e)
	pics, e := os.ReadDir(filepath.Dir(selected))
	must(t, e)
	if len(pics) != 3 || filepath.Base(selected) != pics[1].Name() {
		t.Fatal(selected)
	}
	reused, e := b.album(ctx, 2, nil)
	must(t, e)
	if filepath.Dir(selected) != filepath.Dir(reused) {
		t.Fatal("expected reuse")
	}
	must(t, cleanAlbums(p, true))
	if _, e = os.Stat(selected); !os.IsNotExist(e) {
		t.Fatal("album still present")
	}
}
