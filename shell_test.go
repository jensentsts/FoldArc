package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestShellRequests(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "docs & files")
	must(t, os.Mkdir(dir, 0700))
	first, second := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")
	must(t, os.WriteFile(first, []byte("alpha"), 0600))
	must(t, os.WriteFile(second, []byte("beta"), 0600))
	a := newApp()
	defer a.shutdown()
	idle := func() { waitView(t, a, func() bool { return !a.v.Busy }) }
	a.shellAction("create", []string{dir})
	if a.v.Screen != "create" || len(a.files) != 1 {
		t.Fatal(a.v)
	}
	a.home()
	a.shellAction("7z", []string{first, second})
	idle()
	file := a.v.Result
	if filepath.Base(file) != "docs & files.7z" {
		t.Fatal(file)
	}
	a.home()
	a.shellAction("test", []string{file})
	idle()
	if a.v.Status != "全部条目读取通过" {
		t.Fatal(a.v.Status)
	}
	a.shellAction("separate", []string{first, second})
	idle()
	for _, name := range []string{"a.zip", "b.zip"} {
		b, err := openBook(context.Background(), filepath.Join(dir, name), "")
		must(t, err)
		if b.total == 0 || len(b.items) != 1 {
			t.Fatal(name)
		}
		b.Close()
	}
	a.shellAction("zip", []string{first})
	idle()
	if filepath.Base(a.v.Result) != "a (2).zip" {
		t.Fatal("overwritten")
	}
	archive := filepath.Join(base, "password.zip")
	must(t, packWithPassword(context.Background(), []string{first}, archive, "normal", "test", nil))
	a.shellAction("quick", []string{archive})
	idle()
	if a.v.Dialog == nil || !a.v.Dialog.Secret {
		t.Fatal("password prompt")
	}
	a.act(command{Op: "answer", Request: a.v.Dialog.ID, Index: 1, Text: "test"})
	idle()
	checkBytes(t, filepath.Join(a.v.Result, "a.txt"), []byte("alpha"))
}

func TestJoinSplitImage(t *testing.T) {
	d := t.TempDir()
	source := filepath.Join(d, "readme.txt")
	must(t, os.WriteFile(source, make([]byte, 103321), 0600))
	iso := filepath.Join(d, "demo.iso")
	ctx := context.Background()
	must(t, packVolumes(ctx, []string{source}, iso, "normal", "", 65536, nil))
	b, err := openBook(ctx, iso+".002", "")
	must(t, err)
	defer b.Close()
	a := newApp()
	a.b = b
	a.list()
	defer a.shutdown()
	if !a.v.IsISO {
		t.Fatal("split image not mountable")
	}
	cache, err := joinISO(ctx, b.parts, nil)
	must(t, err)
	joined, err := openBook(ctx, cache.cache, "")
	must(t, err)
	if joined.total != b.total {
		t.Fatal("size")
	}
	joined.Close()
	cache.releaseCache()
	if _, err = os.Stat(cache.cache); !os.IsNotExist(err) {
		t.Fatal("cache")
	}
}
