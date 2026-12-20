package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestAddressAndFolderRoots(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "项目.zip")
	sub := filepath.Join(folder, "子目录")
	must(t, os.MkdirAll(sub, 0700))
	file := workspaceFixture(t, root, "项目 1.zip", "a/1.txt", "b/2.txt")
	a := newApp()
	defer a.shutdown()
	a.explore(root, "", "start")
	awaitOpen(t, a)
	jump := func(name string) {
		t.Helper()
		a.act(command{Op: "address", Text: name})
		awaitOpen(t, a)
		if a.v.Failed {
			t.Fatal(name, a.v.Status)
		}
	}
	jump(`"` + filepath.Base(file) + `"`)
	if !a.v.HasArchive || !a.v.ReadOnly || a.b.file != file {
		t.Fatal("archive path ignored")
	}
	id := a.v.TabID
	workspaceStep(t, a, "toggleLock", 0)
	a.stagePaste([]pastePart{{name: "待保存.txt", data: []byte("kept")}})
	awaitOpen(t, a)
	jump(folder)
	pin := a.v.FolderID
	if !a.v.Local || pin == 0 || a.v.TabID != 0 || a.v.Tree[0].TabID != id || !a.v.Tree[0].Dirty {
		t.Fatal("actual .zip folder misrouted", a.v.Tree)
	}
	enterNamed(t, a, "子目录")
	if a.v.FolderID != pin || len(a.folders) != 1 {
		t.Fatal("extra root")
	}
	jump(filepath.Join(file, "b"))
	if a.v.TabID != id || a.v.Address != file+"!/b" || !a.v.Dirty || member(t, a.b, "待保存.txt") != "kept" {
		t.Fatal("jump lost pending changes", a.v.Address)
	}
	if n := a.v.Tree[len(a.v.Tree)-1]; n.TabID != pin || n.Hint != folder || n.Icon != "folder" {
		t.Fatal("missing pinned folder", n)
	}
	workspaceStep(t, a, "switchRoot", pin)
	if a.b.file != sub || a.v.FolderID != pin {
		t.Fatal("lost current folder", a.v.Address)
	}
	workspaceStep(t, a, "switchRoot", id)
	workspaceStep(t, a, "folderHome", pin)
	if a.b.file != folder {
		t.Fatal("root menu restored subfolder instead of root")
	}
	workspaceStep(t, a, "switchRoot", id)
	workspaceStep(t, a, "removeFolderRoot", pin)
	if len(a.folders) != 0 || !a.v.Dirty {
		t.Fatal("failed detach")
	}
	if _, err := os.Stat(sub); err != nil {
		t.Fatal("detaching removed original", err)
	}
	jump(folder)
	jump(file + "!/a")
	if a.v.Address != file+"!/a" {
		t.Fatal(a.v.Address)
	}
	jump(folder)
	if len(a.folders) != 1 {
		t.Fatal("duplicate root")
	}
	workspaceStep(t, a, "backDir", 0)
	if a.v.TabID != id || !a.v.Dirty {
		t.Fatal("history lost editing archive")
	}
}

func TestExplorerStyleNestedAddress(t *testing.T) {
	root := t.TempDir()
	inner := workspaceFixture(t, root, "inner.zip", "inside/note.md")
	outer := filepath.Join(root, "outer.zip")
	must(t, packWithPassword(context.Background(), []string{inner}, outer, "normal", "", nil))
	a := newApp()
	defer a.shutdown()
	a.explore(root, "", "start")
	awaitOpen(t, a)
	a.act(command{Op: "address", Text: filepath.Join(outer, "inner.zip", "inside")})
	awaitOpen(t, a)
	if a.v.Address != outer+"!/inner.zip!/inside" || len(a.parents) != 1 {
		t.Fatal(a.v.Address, a.v.Status)
	}
	doc := workspaceFixture(t, root, "report.docx", "word/document.xml")
	a.act(command{Op: "address", Text: doc})
	awaitOpen(t, a)
	if !a.v.Local || a.v.Selected != 1 || a.b.file != root {
		t.Fatal("document opened as archive", a.v.Address)
	}
}

func TestArchiveRouteWithExplorerSeparators(t *testing.T) {
	root := t.TempDir()
	if filepath.Separator == '/' {
		root = filepath.Join(root, `本地\项目`)
		must(t, os.Mkdir(root, 0700))
	}
	outer := workspaceFixture(t, root, "outer.zip", "项目/a/doc.txt")
	for _, suffix := range []string{`\项目\a`, `!\项目/a`, `!/项目\a`} {
		in := archiveAncestor(outer + suffix)
		if in == nil || in.file != outer || in.inside != "项目/a" {
			t.Fatalf("archive route %q: %#v", suffix, in)
		}
	}
	if filepath.Separator == '/' {
		literal := outer + `\项目\a`
		must(t, os.Mkdir(literal, 0700))
		a := newApp()
		defer a.shutdown()
		a.explore(root, "", "start")
		awaitOpen(t, a)
		a.act(command{Op: "address", Text: literal})
		awaitOpen(t, a)
		if !a.v.Local || a.b.file != literal {
			t.Fatalf("expected literal directory, got %q", a.b.file)
		}
	}
}
