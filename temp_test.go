package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCustomTempRoot(t *testing.T) {
	a := demoBook(t, "inner.zip", "message.txt", "photo.png")
	a.changeTempRoot(t.TempDir())
	root := a.cfg.TempRoot
	if root == "" {
		t.Fatal(a.v.Status)
	}
	saved := newApp()
	saved.loadPreferences()
	if saved.cfg.TempRoot != root {
		t.Fatal(saved.cfg)
	}
	ctx := root.context(context.Background())
	inCategory := func(path, kind string) {
		t.Helper()
		rel, err := filepath.Rel(filepath.Join(string(root), workFolder, kind), path)
		if err != nil || !filepath.IsLocal(rel) {
			t.Fatal("bad path", path, err)
		}
	}
	s := &archiveInput{member: 0}
	must(t, s.prepare(ctx, a.b, 1<<20, nil))
	defer s.discard()
	inCategory(s.file, "nested")
	checkBytes(t, s.file, []byte("inner.zip"))
	item, err := a.b.workingCopy(ctx, 1, nil)
	must(t, err)
	inCategory(item.file, "edits")
	a.selection = map[int]bool{1: true}
	files, err := a.prepareTransfer(ctx, nil)
	must(t, err)
	inCategory(files.paths[0], "transfers")
	image, err := a.b.album(ctx, 0, nil)
	must(t, err)
	inCategory(image, "albums")
	a.changeTempRoot(t.TempDir())
	if a.cfg.TempRoot == root {
		t.Fatal("root unchanged")
	}
	f, err := jobRoot(ctx).newFile("media", "*.wav")
	must(t, err)
	must(t, f.Close())
	inCategory(f.Name(), "media")
	updated, err := a.b.album(a.cfg.TempRoot.context(context.Background()), 0, nil)
	must(t, err)
	if updated == image {
		t.Fatal("cache reused across roots")
	}
	foreign := filepath.Join(string(root), workFolder, "albums", "gallery-123", "my-data")
	must(t, os.MkdirAll(filepath.Dir(foreign), 0700))
	must(t, os.WriteFile(foreign, []byte("keep"), 0600))
	must(t, root.clean(a.b.file))
	for _, name := range []string{image, files.paths[0]} {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Fatal("cache left", name, err)
		}
	}
	for _, name := range []string{item.file, s.file, updated, f.Name(), foreign} {
		if _, err := os.Stat(name); err != nil {
			t.Fatal("unrelated file removed", err)
		}
	}
	a.act(command{Op: "resetTemp"})
	saved.loadPreferences()
	if a.cfg.TempRoot != "" || saved.cfg.TempRoot != "" {
		t.Fatal("reset failed")
	}
}

func TestTempRootRejectsForeignAndMissingPaths(t *testing.T) {
	a := demoBook(t, "a.txt")
	r := t.TempDir()
	other := filepath.Join(r, workFolder, "personal.txt")
	must(t, os.Mkdir(filepath.Dir(other), 0700))
	must(t, os.WriteFile(other, []byte("keep"), 0600))
	for _, bad := range []string{"relative", r, other, filepath.Join(r, "missing")} {
		a.changeTempRoot(bad)
		if !a.v.Failed || a.cfg.TempRoot != "" {
			t.Fatal(bad, a.cfg, a.v.Status)
		}
	}
	checkBytes(t, other, []byte("keep"))
	r = t.TempDir()
	a.changeTempRoot(r)
	previous := a.cfg.TempRoot
	a.changeTempRoot(filepath.Join(r, workFolder))
	if previous == "" || previous != a.cfg.TempRoot {
		t.Fatal("nested temp directory")
	}
	dir, err := previous.dir("edits")
	must(t, err)
	a.changeTempRoot(dir)
	if !a.v.Failed || previous != a.cfg.TempRoot {
		t.Fatal("accepted internal directory")
	}
	gone := tempRoot(filepath.Join(r, "unmounted"))
	if _, err := gone.newDir("nested", "tmp-*"); err == nil {
		t.Fatal("silent fallback")
	}
}

func TestResponsivePreview(t *testing.T) {
	tree, peek := panelWidths(1180, defaults(), "")
	if tree != 212 || peek != 424 {
		t.Fatal(tree, peek)
	}
	p := defaults()
	p.PreviewWidth = 1400
	if !p.valid() {
		t.Fatal("wide desktop")
	}
	if _, peek = panelWidths(2300, p, ""); peek != 1400 {
		t.Fatal(peek)
	}
	if _, peek = panelWidths(960, p, ""); peek >= 1400 {
		t.Fatal("narrow window")
	}
	if _, peek = panelWidths(2300, p, ""); peek != 1400 {
		t.Fatal("width not restored")
	}
}
