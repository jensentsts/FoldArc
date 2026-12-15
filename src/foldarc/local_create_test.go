package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateInFolder(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("original"), 0600))
	wait := func() { waitView(t, a, func() bool { return !a.v.Busy }) }
	a.explore(dir, "", "start")
	wait()
	history := len(a.history.past)
	answer := func(name string) {
		t.Helper()
		if a.v.Dialog == nil || !a.v.Dialog.Input {
			t.Fatal("missing name prompt")
		}
		a.act(command{Op: "answer", Request: a.v.Dialog.ID, Index: 1, Text: name})
		wait()
	}
	a.act(command{Op: "newFile"})
	for _, bad := range []string{"", ".", "..", "../escape", "a/b", "a\\b", "keep.txt"} {
		answer(bad)
		if a.v.Dialog == nil || a.v.Dialog.Note == "" {
			t.Fatalf("accepted invalid or existing name %q", bad)
		}
	}
	answer("notes.md")
	original, err := os.ReadFile(filepath.Join(dir, "keep.txt"))
	must(t, err)
	if string(original) != "original" {
		t.Fatal("existing file overwritten")
	}
	for _, name := range []string{"notes.md", "工作目录"} {
		if name == "工作目录" {
			a.act(command{Op: "newFolder"})
			answer(name)
		}
		info, err := os.Stat(filepath.Join(dir, name))
		must(t, err)
		if info.IsDir() != (name == "工作目录") || a.v.Selected != 1 || len(a.history.past) != history {
			t.Fatalf("unexpected selection, history or item %s", name)
		}
		for id := range a.selection {
			if a.b.items[id].name != name {
				t.Fatal("wrong focus", a.b.items[id].name)
			}
		}
	}
	a.act(command{Op: "new"})
	if !a.v.Draft || a.sources == nil {
		t.Fatal("missing draft")
	}
	out := a.v.Options.Destination
	if filepath.Dir(out) != dir {
		t.Fatal("wrong output", out)
	}
	source := filepath.Join(t.TempDir(), "hello.txt")
	must(t, os.WriteFile(source, []byte("hello"), 0600))
	a.stage([]string{source})
	if a.v.Options.Destination != out {
		t.Fatal("draft moved to source location")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("wrote a draft before saving")
	}
	a.act(command{Op: "newFile"})
	answer("draft-only.md")
	if !a.v.Draft || len(a.files) != 2 || filepath.Base(a.files[1]) != "draft-only.md" {
		t.Fatal("expected a draft-only file")
	}
	if _, err := os.Stat(filepath.Join(dir, "draft-only.md")); !os.IsNotExist(err) {
		t.Fatal("draft file written to local folder")
	}
}

func TestWindowLayout(t *testing.T) {
	const src = `<style>.button{border-radius:9px;gap:2px}.header{border-radius:8px 8px 0 0}.wave{border-radius:50%}</style><svg rx="4"/>`
	if windowLayout(src, true) != src {
		t.Fatal("rounded layout changed")
	}
	square := windowLayout(src, false)
	for _, want := range []string{".button{border-radius:0px;gap:2px}", ".header{border-radius:0px}", ".wave{border-radius:50%}", `<svg rx="4"/>`} {
		if !strings.Contains(square, want) {
			t.Fatalf("missing %q in %s", want, square)
		}
	}
}
