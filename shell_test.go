package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestShellRequests(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "docs & files")
	must(t, os.Mkdir(dir, 0700))
	first, second := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")
	must(t, os.WriteFile(first, []byte("alpha"), 0600))
	must(t, os.WriteFile(second, []byte("beta"), 0600))
	launch := func(op string, paths ...string) *app {
		t.Helper()
		a := newApp()
		t.Cleanup(a.shutdown)
		a.shellAction(op, paths)
		waitView(t, a, func() bool { return !a.v.Busy })
		quick := op == "zip" || op == "7z" || op == "separate"
		if a.v.Failed || a.present().Exit != quick {
			t.Fatalf("%s: exit=%v status=%s", op, a.present().Exit, a.v.Status)
		}
		return a
	}
	a := launch("create", first, second)
	if a.v.Screen != "create" || !slices.Equal(a.files, []string{first, second}) || a.v.Result != "" {
		t.Fatal(a.v)
	}
	entries, err := os.ReadDir(dir)
	must(t, err)
	if len(entries) != 2 {
		t.Fatal("more options must not create any files")
	}
	a = launch("7z", first, second)
	file := a.v.Result
	if filepath.Base(file) != "docs & files.7z" {
		t.Fatal(file)
	}
	a = launch("test", file)
	if a.v.Status != "全部条目读取通过" {
		t.Fatal(a.v.Status)
	}
	launch("separate", first, second)
	for _, name := range []string{"a.zip", "b.zip"} {
		b, err := openBook(context.Background(), filepath.Join(dir, name), "")
		must(t, err)
		if b.total == 0 || len(b.items) != 1 {
			t.Fatal(name)
		}
		b.Close()
	}
	a = launch("zip", first)
	if filepath.Base(a.v.Result) != "a (2).zip" {
		t.Fatal("overwritten")
	}
	archive := filepath.Join(base, "password.zip")
	must(t, packWithPassword(context.Background(), []string{first}, archive, "normal", "test", nil))
	a = launch("quick", archive)
	if a.v.Dialog == nil || !a.v.Dialog.Secret {
		t.Fatal("password prompt")
	}
	a.act(command{Op: "answer", Request: a.v.Dialog.ID, Index: 1, Text: "test"})
	waitView(t, a, func() bool { return !a.v.Busy })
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

func TestShellFailureAndCancelKeepWindow(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "文件 1.txt")
	must(t, os.WriteFile(file, []byte("text"), 0600))
	a := newApp()
	defer a.shutdown()
	a.shellAction("separate", []string{file, filepath.Join(dir, "missing.txt")})
	for a.v.Busy {
		(<-a.update)()
	}
	if !a.v.Failed || a.present().Exit || len(a.files) != 2 {
		t.Fatalf("partial failure: %+v", a.v)
	}
	// Simulate a slow worker, then cancel from the progress UI.
	a.worker.Lock()
	a.shellAction("7z", []string{file})
	busy := a.v.Busy
	a.act(command{Op: "cancel"})
	a.worker.Unlock()
	waitView(t, a, func() bool { return !a.v.Busy })
	if !busy || a.v.Status != "已取消" || a.present().Exit {
		t.Fatalf("cancel: %+v", a.v)
	}
}
