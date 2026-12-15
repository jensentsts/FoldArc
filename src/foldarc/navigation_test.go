package main

import (
	"archive/zip"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func demoBook(t *testing.T, names ...string) *app {
	t.Helper()
	root := t.TempDir()
	t.Setenv("FOLDARC_CONFIG_DIR", root)
	file := filepath.Join(root, "展览.zip")
	f, err := os.Create(file)
	must(t, err)
	z := zip.NewWriter(f)
	for _, n := range names {
		w, err := z.Create(n)
		must(t, err)
		if !strings.HasSuffix(n, "/") {
			_, err = w.Write([]byte(n))
			must(t, err)
		}
	}
	must(t, z.Close())
	must(t, f.Close())
	a := newApp()
	t.Cleanup(a.shutdown)
	a.open(file, "")
	waitView(t, a, func() bool { return !a.v.Busy })
	return a
}
func TestDirectoryNavigation(t *testing.T) {
	a := demoBook(t, "纸张/a/1.md", "纸张/a/2.md", "纸张/b/b.json", "空目录/", "a.txt")
	if len(a.v.Rows) != 3 || a.b.tree.raw != 5 {
		t.Fatal(a.v.Rows)
	}
	for _, r := range a.v.Rows {
		if strings.Contains(r.Name, "/") {
			t.Fatal(r)
		}
		if r.Name == "纸张" {
			a.act(command{Op: "enter", Index: r.ID})
		}
	}
	if a.v.MatchCount != 2 || !a.v.CanUp || !a.v.CanBack {
		t.Fatal(a.v)
	}
	sub := a.v.Rows[0].ID
	a.act(command{Op: "dir", Index: sub})
	if a.v.Rows[0].Name != "1.md" || len(a.v.Crumbs) != 3 {
		t.Fatal(a.v)
	}
	a.act(command{Op: "up"})
	a.act(command{Op: "backDir"})
	if a.v.Dir != sub {
		t.Fatal("back")
	}
	a.act(command{Op: "forwardDir"})
	a.act(command{Op: "search", Text: ".md"})
	if len(a.v.Rows) != 2 || !strings.HasPrefix(a.v.Rows[0].Name, "纸张/a/") {
		t.Fatal(a.v.Rows)
	}
	a.act(command{Op: "up"})
	if len(a.v.Rows) != 2 || a.v.Query != "" {
		t.Fatal("clear search")
	}
	a.act(command{Op: "all"})
	if a.selectedSize() != a.b.total-5 || len(a.selectedIDs()) != 3 || !strings.Contains(a.v.Estimate, "已选") {
		t.Fatal(a.v.Estimate)
	}
	a.act(command{Op: "pref", Text: "preview"})
	if !a.cfg.HidePreview || a.v.Preview.Kind != "" {
		t.Fatal("hide")
	}
	a.act(command{Op: "pref", Text: "preview"})
	if a.v.Preview.Kind != "summary" {
		t.Fatal("restore")
	}
}
func TestParentTakesFocusWithoutBecomingAFile(t *testing.T) {
	a := demoBook(t, "empty/", "note.txt")
	a.act(command{Op: "all"})
	a.act(command{Op: "focusParent"})
	if !a.v.ParentFocus || a.v.Selected != 0 || len(a.selection) != 0 || a.anchor != -1 || a.nav.dir != rootID {
		t.Fatal("parent entry changed location or left files selected")
	}
	a.act(command{Op: "select", Index: a.v.Rows[0].ID})
	if a.v.ParentFocus || a.v.Selected != 1 {
		t.Fatal("a file selection must release parent focus")
	}
	a.act(command{Op: "enter", Index: a.v.Rows[0].ID})
	inside := a.nav.dir
	if inside == rootID || !a.v.CanUp || len(a.v.Rows) != 0 {
		t.Fatal("empty folder fixture")
	}
	a.act(command{Op: "focusParent"})
	if a.nav.dir != inside || !a.v.ParentFocus || a.v.Selected != 0 {
		t.Fatal("single click must only focus the parent")
	}
	a.act(command{Op: "none"})
	if a.v.ParentFocus {
		t.Fatal("Escape must release focus")
	}
	a.act(command{Op: "focusParent"})
	a.act(command{Op: "enter", Index: -1})
	if a.nav.dir != rootID || a.v.ParentFocus {
		t.Fatal("Enter must follow a focused parent once")
	}
}

func TestSmartLayout(t *testing.T) {
	for _, c := range []struct {
		names       []string
		out, inside string
	}{
		{[]string{"顶层/", "顶层/目录/文件.txt"}, "顶层", "目录/文件.txt"},
		{[]string{"顶层/目录/文件.txt"}, "顶层", "目录/文件.txt"},
		{[]string{"单文件.txt"}, "单文件.txt", ""},
		{[]string{"a.txt", "b/b.txt"}, "展览", "b/b.txt"},
		{[]string{"留空/"}, "留空", "."},
	} {
		a := demoBook(t, c.names...)
		d := t.TempDir()
		out, err := a.b.smartUnpack(context.Background(), d, nil, nil)
		must(t, err)
		if filepath.Base(out) != c.out {
			t.Fatal(c, out)
		}
		_, err = os.Stat(filepath.Join(out, c.inside))
		must(t, err)
		other, err := a.b.smartUnpack(context.Background(), d, nil, nil)
		must(t, err)
		if other == out {
			t.Fatal("overwrote a previous result")
		}
	}
	a := demoBook(t, "ok/../outside")
	if _, x := a.b.smartUnpack(context.Background(), t.TempDir(), nil, nil); x == nil {
		t.Fatal("unsafe path")
	}
}
func TestStreamFolderSizes(t *testing.T) {
	d := t.TempDir()
	dir := filepath.Join(d, "folder")
	must(t, os.Mkdir(dir, 0700))
	must(t, os.WriteFile(filepath.Join(dir, "sample"), []byte("123"), 0600))
	file := filepath.Join(d, "data.tar.gz")
	ctx := context.Background()
	must(t, pack(ctx, []string{dir}, file, "normal", nil))
	b, x := openBook(ctx, file, "")
	must(t, x)
	defer b.Close()
	must(t, b.buildTree(ctx))
	must(t, b.unpack(ctx, "", nil, false, nil))
	out, x := b.smartUnpack(ctx, t.TempDir(), nil, nil)
	must(t, x)
	data, x := os.ReadFile(filepath.Join(out, "sample"))
	must(t, x)
	if string(data) != "123" {
		t.Fatal(string(data))
	}
}
func TestUpLinkAcrossVirtualTileWindows(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	a.b = &book{file: "tiles.zip", kind: "zip"}
	for i := 0; i < 401; i++ {
		must(t, a.b.add(entry{name: fmt.Sprintf("item-%d", i)}))
	}
	a.cfg.Table.Mode = 2
	a.list()
	for cols := 1; cols <= 12; cols++ {
		for i := 0; i < len(a.order); i += 5 {
			a.act(command{Op: "scroll", Index: i, Request: cols})
			v := a.v
			if v.firstSlot()%cols != 0 || v.Offset > i || i >= v.Offset+len(v.Rows) || v.Rows[i-v.Offset].ID != a.order[i] {
				t.Fatal("shifted row", cols, i, v.Offset, len(v.Rows))
			}
			if (v.Offset == 0) != (v.mountedLead() == 1) {
				t.Fatal("up link outside first page", v.Offset)
			}
		}
		a.act(command{Op: "scroll", Index: 0, Request: cols})
		if a.v.firstSlot() != 0 || a.v.mountedLead() != 1 {
			t.Fatal("lost up link", cols)
		}
	}
	a.act(command{Op: "marquee", Index: 0, End: 5, Request: 3, IDs: []int{1, 2}})
	if len(a.selection) != 2 || !a.selection[a.order[0]] || !a.selection[a.order[3]] {
		t.Fatal(a.selection)
	}
	a.act(command{Op: "all"})
	if a.v.Selected != 401 || a.v.MatchCount != 401 {
		t.Fatal("up link counted")
	}
}

func TestWindowContinuity(t *testing.T) {
	a := newApp()
	a.b = &book{file: "many.zip", kind: "zip"}
	for i := 0; i < 400; i++ {
		must(t, a.b.add(entry{name: fmt.Sprintf("页-%d", i)}))
	}
	a.list()
	defer a.shutdown()
	for i := 0; i < 400; i += 17 {
		a.act(command{Op: "scroll", Index: i})
		if a.v.Rows[i-a.v.Offset].ID != i {
			t.Fatal(i)
		}
	}
	a.act(command{Op: "all"})
	if a.v.Selected != 400 {
		t.Fatal(a.v.Selected)
	}
}

// Optional local integration test. Check the tree and raw directory independently
// without extracting the sample, printing its file list or copying it into Git.
func TestArchiveTreeCoverage(t *testing.T) {
	dir := os.Getenv("FOLDARC_SAMPLE_DIR")
	if dir == "" {
		t.Skip("no sample directory")
	}
	names, err := filepath.Glob(filepath.Join(dir, "*.zip"))
	must(t, err)
	if len(names) == 0 {
		t.Fatal("no samples")
	}
	for _, file := range names {
		start := time.Now()
		z, x := zip.OpenReader(file)
		must(t, x)
		var sum int64
		files := 0
		for _, f := range z.File {
			if !f.FileInfo().IsDir() && !strings.HasSuffix(f.Name, "\\") {
				files++
				sum += int64(f.UncompressedSize64)
			}
		}
		must(t, z.Close())
		a := newApp()
		a.open(file, "")
		waitView(t, a, func() bool { return !a.v.Busy })
		root := a.b.tree.dirs[rootID]
		if root.files != files || a.b.total != sum || root.bytes != sum || len(z.File) != a.b.tree.raw {
			t.Fatal(sum, root.bytes, len(z.File), a.b.tree.raw)
		}
		t.Logf("raw %d, root %d, files %d, directories %d, %d bytes, indexed in %s", len(z.File), len(a.order), root.files, root.folders, sum, time.Since(start))
		seen := make(map[int]bool)
		plan, err := a.b.plan(t.TempDir(), nil)
		must(t, err)
		t.Logf("smart layout: wrapped=%v, direct=%v", plan.strip != "", plan.single >= 0)
		if os.Getenv("FOLDARC_VERIFY_SAMPLE") != "" {
			must(t, a.b.unpack(context.Background(), "", nil, false, nil))
		}
		a.cfg.HidePreview = true
		a.cfg.HideTree = true
		for id := range a.b.tree.dirs {
			a.browse(id, false)
			for next := 0; next < len(a.order); next += pageSize {
				a.act(command{Op: "scroll", Index: next})
				for _, r := range a.v.Rows {
					if a.b.tree.parents[r.ID] != id || path.Base(r.Name) != r.Name {
						t.Fatal("misplaced", id, r.ID)
					}
					seen[r.ID] = true
				}
			}
		}
		for i := range z.File {
			if !seen[i] {
				t.Fatal("missing", i)
			}
		}
		a.shutdown()
	}
}

func TestRootHeaders(t *testing.T) {
	a := demoBook(t, "/", "./", "相册/", "相册/", "相册/封面.txt")
	if len(a.v.Rows) != 1 || a.v.Rows[0].Name != "相册" || a.b.tree.raw != 5 {
		t.Fatal(a.v.Rows)
	}
	if a.b.tree.dirs[rootID].files != 1 || a.b.tree.dirs[rootID].folders != 1 {
		t.Fatal("directory metadata counted as independent content")
	}
	dir := t.TempDir()
	out, err := a.b.smartUnpack(context.Background(), dir, nil, nil)
	must(t, err)
	if out != filepath.Join(dir, "相册") {
		t.Fatal(out)
	}
	data, err := os.ReadFile(filepath.Join(out, "封面.txt"))
	must(t, err)
	if string(data) != "相册/封面.txt" {
		t.Fatal("missing file")
	}
	must(t, a.b.unpack(context.Background(), filepath.Join(dir, "normal"), nil, false, nil))
	if _, err = safeName("/absolute.txt"); err == nil {
		t.Fatal("rooted file allowed")
	}
}

func TestTreeBatches(t *testing.T) {
	names := make([]string, 254)
	for i := range names {
		names[i] = fmt.Sprintf("dir%03d/", i)
	}
	a := demoBook(t, names...)
	if !a.v.MoreDirs || len(a.v.Tree) != 120 || len(a.v.Rows) != pageSize {
		t.Fatal("first batch")
	}
	a.act(command{Op: "moreDirs"})
	if !a.v.MoreDirs || len(a.v.Tree) != 240 {
		t.Fatal("second batch")
	}
	a.act(command{Op: "moreDirs"})
	if a.v.MoreDirs || len(a.v.Tree) != 255 || a.v.Tree[254].Name != "dir253" {
		t.Fatal("last batch")
	}
}

func TestFocusPastFirstTreeBatch(t *testing.T) {
	names := make([]string, 360)
	for i := range names {
		names[i] = fmt.Sprintf("dir%03d/", i)
	}
	a := demoBook(t, names...)
	a.browse(275, true)
	assertFocus := func(tree []nodeView) {
		t.Helper()
		for i, node := range tree {
			if node.Active && node.Name == "dir275" {
				if i < 16 || len(tree)-i < 16 || !a.v.MoreDirs {
					t.Fatalf("missing context for row %d/%d", i, len(tree))
				}
				return
			}
		}
		t.Fatal("missing active directory")
	}
	assertFocus(a.v.Tree)
	a.act(command{Op: "expand", Index: rootID})
	if len(a.v.Tree) != 1 {
		t.Fatal("explicit collapse ignored")
	}
	root := t.TempDir()
	current := filepath.Join(root, "dir275")
	a.disk.remember(&book{file: current, tree: &directoryIndex{dirs: map[int]*branch{rootID: {}}}})
	a.disk.folder(root).children = nil
	for _, name := range names {
		n := a.disk.folder(root)
		n.children = append(n.children, path.Base(name))
	}
	a.v.MoreDirs = false
	assertFocus(a.folderRows(current))
}
