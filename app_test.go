package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func waitView(t *testing.T, a *app, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		a.drain()
		if a.v.Failed {
			t.Fatal(a.v.Status)
		}
		if ready() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("timeout", a.v)
}
func TestAppWorkflow(t *testing.T) {
	base := t.TempDir()
	file := filepath.Join(base, "相册.cbz")
	must(t, pack(context.Background(), []string{images(t)}, file, "normal", nil))
	a := newApp()
	defer a.shutdown()
	a.drop([]string{file})
	idle := func() bool { return !a.v.Busy }
	waitView(t, a, idle)
	a.act(command{Op: "search", Text: ".png"})
	if len(a.v.Rows) != 3 {
		t.Fatal(a.v)
	}
	a.act(command{Op: "sort", Text: "name"})
	r := a.v.Rows[1]
	if r.Name != "漫画/第2张.png" {
		t.Fatal(a.v)
	}
	a.act(command{Op: "select", Index: r.ID})
	a.act(command{Op: "photo", Index: -1})
	loaded := func() bool { return a.current != nil && a.current.pos == a.pos && a.v.Dimensions != "" }
	waitView(t, a, loaded)
	if a.pos != 1 {
		t.Fatal(a.pos)
	}
	for i := 0; i < 26; i++ {
		a.act(command{Op: "step", Index: 1})
	}
	waitView(t, a, loaded)
	if a.pos != 0 {
		t.Fatal(a.pos)
	}
	a.act(command{Op: "list"})
	a.act(command{Op: "quick"})
	waitView(t, a, idle)
	files, e := os.ReadDir(filepath.Join(a.v.Result, "漫画"))
	must(t, e)
	if len(files) != 1 || files[0].Name() != "第2张.png" {
		t.Fatal(files)
	}
	a.act(command{Op: "test"})
	waitView(t, a, idle)
}
func TestInvalidArchive(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.zip")
	must(t, os.WriteFile(p, []byte("bad input"), 0600))
	if b, e := openBook(context.Background(), p, ""); e == nil {
		b.Close()
		t.Fatal("invalid archive accepted")
	}
}
func TestUnsafeNames(t *testing.T) {
	if _, e := safeName("a/b/c"); e != nil {
		t.Fatal(e)
	}
	if _, e := safeName("a/../redirect"); e == nil {
		t.Fatal("path traversal")
	}
}
func TestLargePage(t *testing.T) {
	b := &book{kind: "zip", file: "book.zip"}
	for i := 0; i < 5000; i++ {
		must(t, b.add(entry{name: "x"}))
	}
	a := newApp()
	a.b = b
	a.list()
	if len(a.v.Rows) != pageSize || !a.v.Next {
		t.Fatal("first page")
	}
	a.act(command{Op: "page", Index: 1000})
	if a.v.Next || !a.v.Prev || a.v.Rows[len(a.v.Rows)-1].ID != 4999 {
		t.Fatal("last page")
	}
}
