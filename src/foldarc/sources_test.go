package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSourcesBrowser(t *testing.T) {
	a := demoBook(t, "before.txt")
	before := a.b
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.txt")
	must(t, os.WriteFile(file, []byte("ok"), 0600))
	a.stage([]string{dir, file})
	if len(a.b.items) != 2 || !a.v.CanAdd {
		t.Fatal(a.v)
	}
	a.act(command{Op: "enter", Index: 0})
	waitView(t, a, func() bool { return !a.v.Busy })
	if len(a.v.Rows) != 1 || a.v.Rows[0].Name != file || !a.v.CanUp {
		t.Fatal(a.v.Rows)
	}
	a.act(command{Op: "all"})
	a.act(command{Op: "removeSources"})
	if len(a.files) != 2 {
		t.Fatal(a.files)
	}
	a.act(command{Op: "up"})
	a.act(command{Op: "marquee", Index: 0, End: 2})
	if a.v.Selected != 2 {
		t.Fatal(a.v.Selected)
	}
	a.act(command{Op: "removeSources"})
	if len(a.files) > 0 || a.v.CanAdd {
		t.Fatal("not cleared")
	}
	_, err := os.Stat(file)
	must(t, err)
	a.act(command{Op: "list"})
	if a.b != before || a.v.Rows[0].Name != "before.txt" {
		t.Fatal("lost previous list")
	}
}
func TestWindowsHomeOpensComputer(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip()
	}
	a := newApp()
	defer a.shutdown()
	a.disk.last = t.TempDir()
	a.act(command{Op: "explore"})
	waitView(t, a, func() bool { return !a.v.Busy })
	if !a.v.Collection || a.b.file != systemRoot().address {
		t.Fatal("not computer")
	}
}
func BenchmarkSourceScroll(b *testing.B) {
	a := newApp()
	defer a.shutdown()
	a.stage(nil)
	for i := 0; i < 100000; i++ {
		name := fmt.Sprintf("file-%06d.jpg", i)
		a.sources.paths = append(a.sources.paths, name)
		a.b.appendSource(rootID, entry{name: name, size: 1024})
	}
	a.reorder()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a.nav.offset = (i * 999) % 99000
		a.renderRows(true)
	}
}
