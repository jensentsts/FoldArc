//go:build !portable

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLocalDropNeverOpensPackages(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	in, out := t.TempDir(), t.TempDir()
	doc := workspaceFixture(t, in, "报告.docx", "word/document.xml")
	z := workspaceFixture(t, in, "附件.zip", "folder/a")
	original, err := os.ReadFile(doc)
	must(t, err)
	wait := func() { t.Helper(); waitView(t, a, func() bool { return !a.v.Busy }) }
	a.explore(out, "", "start")
	wait()
	for _, paths := range [][]string{{doc}, {z}, {doc, z}, {z, workspaceFixture(t, in, "另一个.zip")}} {
		a.drop(paths)
		d := a.v.Dialog
		if d == nil || d.Primary != "复制" || d.Secondary != "移动" || d.Other != "" || a.v.Busy {
			t.Fatal("unexpected drop action", d)
		}
		a.act(command{Op: "answer", Index: 0, Request: d.ID})
	}
	a.drop([]string{doc})
	a.act(command{Op: "answer", Index: 1, Request: a.v.Dialog.ID})
	wait()
	if !a.v.Local || len(a.tabs) != 0 || len(a.b.items) != 1 || a.menuFor(0) != "localPackageMenu" {
		t.Fatal("document drop did not stay in folder", a.v.Status)
	}
	dest := filepath.Join(out, filepath.Base(doc))
	for _, p := range []string{doc, dest} {
		b, err := os.ReadFile(p)
		must(t, err)
		if !bytes.Equal(b, original) {
			t.Fatal("docx contents changed")
		}
	}
	a.dropWithKeys([]string{z}, true, false)
	wait()
	_, err = os.Stat(z)
	must(t, err)
	a.dropWithKeys([]string{doc}, false, true)
	wait()
	if _, err = os.Stat(doc); !os.IsNotExist(err) {
		t.Fatal("expected a move", err)
	}
	if len(a.b.items) != 3 || !a.v.Local {
		t.Fatal("collision lost a file", len(a.b.items))
	}
	for i, e := range a.b.items {
		if e.name == "报告.docx" {
			a.menuFor(i)
		}
	}
	a.act(command{Op: "openAsArchive", Index: -1})
	wait()
	if !a.v.HasArchive || a.v.Local || !a.v.ReadOnly {
		t.Fatal("explicit document open failed")
	}
}

func TestShellFolderTransfer(t *testing.T) {
	in, out := t.TempDir(), t.TempDir()
	dir := filepath.Join(in, "目录")
	must(t, os.Mkdir(dir, 0700))
	must(t, os.WriteFile(filepath.Join(dir, "文件.txt"), []byte("data"), 0600))
	ctx := context.Background()
	if err := shellTransfer(ctx, 0, dir, []string{in}, false); err == nil {
		t.Fatal("recursive copy")
	}
	for _, move := range []bool{false, true} {
		must(t, shellTransfer(ctx, 0, out, []string{dir, dir}, move))
		if move {
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatal("original folder remained")
			}
		}
	}
	dirs, err := os.ReadDir(out)
	must(t, err)
	if len(dirs) != 2 {
		t.Fatal("directory collision", dirs)
	}
	for _, d := range dirs {
		b, err := os.ReadFile(filepath.Join(out, d.Name(), "文件.txt"))
		must(t, err)
		if string(b) != "data" {
			t.Fatal("lost contents")
		}
	}
}

func TestClipboardCutOnlyExplicit(t *testing.T) {
	for _, b := range [][]byte{nil, {2}, {1, 0, 0, 0}, {3, 0, 0, 0}, {2, 1, 0, 0}, {5, 0, 0, 0}} {
		if clipboardCut(b) {
			t.Fatal("unexpected move", b)
		}
	}
	if !clipboardCut([]byte{2, 0, 0, 0}) {
		t.Fatal("cut was ignored")
	}
}

// Exercise native clipboard serialization and decoding without touching the
// interactive user's clipboard. Use a real Shell operation for the last step.
func TestPasteLocalDocument(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	in := t.TempDir()
	file := workspaceFixture(t, in, "工作簿.xlsx", "xl/workbook.xml")
	data, err := os.ReadFile(file)
	must(t, err)
	payload, err := dragPayload([]string{file})
	must(t, err)
	filesBlock, err := clipboardBlock(payload)
	must(t, err)
	defer dragFree.Call(filesBlock)
	paths, err := dropFilePaths(filesBlock)
	must(t, err)
	if len(paths) != 1 || paths[0] != file {
		t.Fatal("invalid DROPFILES")
	}
	for _, effect := range []uint16{dropCopy, dropMove} {
		out := t.TempDir()
		a.explore(out, "", "dir")
		awaitOpen(t, a)
		m := &listMouse{a: a, enabled: func() bool { return true }}
		var action string
		m.enqueue = func(c command) { action = c.Op }
		for key, op := range map[uintptr]string{'C': "copyFiles", 'X': "cutFiles", 'V': "paste"} {
			if !m.shortcut(key, true, false, false) || action != op {
				t.Fatal("missed shortcut", op, action)
			}
		}
		m.typing = true
		if m.shortcut('V', true, false, false) {
			t.Fatal("hijacked text paste")
		}
		block, err := clipboardBlock([]uint16{effect, 0})
		must(t, err)
		raw, err := globalBytes(block)
		dragFree.Call(block)
		must(t, err)
		a.putLocalFiles(paths, clipboardCut(raw), 0)
		awaitOpen(t, a)
		dest, err := os.ReadFile(filepath.Join(out, filepath.Base(file)))
		must(t, err)
		if !bytes.Equal(data, dest) || !a.v.Local || a.v.Dialog != nil {
			t.Fatal("incorrect paste")
		}
		_, err = os.Stat(file)
		if os.IsNotExist(err) != (effect == dropMove) {
			t.Fatal("copy/move mismatch", err)
		}
	}
}

func TestManagerDropInPlace(t *testing.T) {
	a := newShelfTest(t)
	dir := t.TempDir()
	file, folder := filepath.Join(dir, "notes.txt"), filepath.Join(dir, "photos")
	must(t, os.WriteFile(file, []byte("original"), 0600))
	must(t, os.Mkdir(folder, 0700))
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	a.act(command{Op: "all"})
	before, visit, rev := a.b, a.v.Visit, a.revision
	for _, keys := range [][2]bool{{}, {true, false}, {false, true}, {true, true}} {
		ctrl, shift := keys[0], keys[1]
		a.dropWithKeys([]string{file}, ctrl, shift)
		a.dropWithKeys([]string{file, folder}, ctrl, shift)
		a.dropFolder([]string{file}, dir+`\.`, ctrl, shift)
		a.dropFolder([]string{folder}, folder, ctrl, shift)
		a.dropFolder([]string{file, folder}, filepath.Join(dir, "PHOTOS"), ctrl, shift)
		if a.v.Dialog != nil || a.v.Busy || a.v.Failed || a.b != before || a.v.Visit != visit || a.revision != rev || len(a.selection) != 2 {
			t.Fatalf("in-place drop changed selection, status or view (ctrl=%v shift=%v): %v %v", ctrl, shift, a.v.Status, a.v.Dialog)
		}
	}
	items, err := os.ReadDir(dir)
	must(t, err)
	if len(items) != 2 {
		t.Fatal("in-place drag created a copy")
	}
	// Explicit paste in the same directory still creates a separate copy.
	a.putLocalFiles([]string{file}, false, 0)
	awaitOpen(t, a)
	items, err = os.ReadDir(dir)
	must(t, err)
	if len(items) != 3 {
		t.Fatal("same-directory paste blocked", a.v.Status)
	}
}

func TestManagerDropHoverAfterSwitch(t *testing.T) {
	dir := t.TempDir()
	a := &app{b: &book{local: true, file: dir, items: []entry{{dir: true, name: "Selected"}, {dir: true, name: "Other"}}},
		selection: map[int]bool{0: true}}
	a.v = view{Screen: "list", Local: true}
	m := &listMouse{a: a, dragOrigin: a.dragSource()}
	if !m.sameDragTarget("") || m.sameDragTarget(filepath.Join(dir, "Other")) {
		t.Fatal("background and child folder have different targets")
	}
	// Switching views can replace both the book and the live selection.
	a.b = &book{local: true, file: dir}
	a.selection = map[int]bool{1: true}
	if !m.sameDragTarget("") || !m.sameDragTarget(dir) || !m.sameDragTarget(filepath.Join(dir, "SELECTED")) || m.sameDragTarget(filepath.Join(dir, "Other")) {
		t.Fatal("lost source location or selection across navigation")
	}
	a.b.file = t.TempDir()
	if m.sameDragTarget("") || m.sameDragTarget(filepath.Join(a.b.file, "Selected")) {
		t.Fatal("unrelated directory rejected")
	}
	m.dragOrigin = nil
	if m.sameDragTarget(dir) {
		t.Fatal("previous drag leaked into an external drag")
	}
}

func TestManagerDropInvalidTarget(t *testing.T) {
	a := newShelfTest(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "sample.docx")
	must(t, os.WriteFile(file, []byte("data"), 0600))
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	for _, dest := range []string{"", systemRoot().address, recyclePath} {
		a.dropFolder([]string{file}, dest, true, false)
		if a.v.Busy || a.v.Dialog != nil || a.v.inWorkspace() {
			t.Fatal("unexpected drop", dest)
		}
	}
	a.dropFolder([]string{file}, filepath.Join(t.TempDir(), "missing"), true, false)
	deadline := time.Now().Add(3 * time.Second)
	for a.v.Busy && time.Now().Before(deadline) {
		a.drain()
		time.Sleep(time.Millisecond)
	}
	if a.v.Busy || !a.v.Failed || a.b.file != dir || a.v.Dialog != nil || a.v.inWorkspace() {
		t.Fatal("invalid folder redirected drop", a.v.Status)
	}
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != 1 {
		t.Fatal("failed drop modified source directory", e)
	}
}

func TestManagerDropOverFolder(t *testing.T) {
	a := newShelfTest(t)
	src, target := t.TempDir(), t.TempDir()
	file := workspaceFixture(t, src, "资料.zip", "test.docx")
	other := filepath.Join(src, "example.txt")
	must(t, os.WriteFile(other, []byte("test"), 0600))
	must(t, os.WriteFile(filepath.Join(target, "visible.txt"), []byte("in destination"), 0600))
	a.explore(src, "", "start")
	awaitOpen(t, a)
	a.act(command{Op: "all"})
	v, e := folderSnapshot(t.Context(), target, a.cfg, 1, a.lang)
	must(t, e)
	if len(v.Rows) != 1 || v.Rows[0].Display != "visible.txt" || v.Address != target || a.b.file != src {
		t.Fatal("incorrect hover listing", v.Rows, v.Address)
	}
	a.dropOnTree([]string{file})
	if a.v.inWorkspace() || len(a.tabs) > 0 || a.v.Busy {
		t.Fatal("manager started a draft")
	}
	a.pinFolder(target)
	a.dropFolder([]string{file, other}, target, false, false)
	awaitOpen(t, a)
	d := a.v.Dialog
	if d == nil || d.Note != target || a.b.file != target || d.Primary != "复制" || d.Secondary != "移动" {
		t.Fatal("incorrect target", d, a.b.file)
	}
	a.act(command{Op: "answer", Index: 1, Request: d.ID})
	awaitOpen(t, a)
	for _, p := range []string{file, other} {
		want, err := os.ReadFile(p)
		must(t, err)
		got, err := os.ReadFile(filepath.Join(target, filepath.Base(p)))
		must(t, err)
		if !bytes.Equal(want, got) {
			t.Fatal("content changed")
		}
	}
	if a.v.inWorkspace() || len(a.tabs) > 0 {
		t.Fatal("opened archive")
	}
	a.dropFolder([]string{src}, filepath.Join(src, "inside"), true, false)
	if a.v.Busy || !a.v.Failed {
		t.Fatal("recursive drop accepted")
	}
}

func TestManagerPeerDropPreservesSource(t *testing.T) {
	a := newShelfTest(t)
	root := t.TempDir()
	folder := filepath.Join(root, "child")
	file := filepath.Join(root, "sample.txt")
	must(t, os.Mkdir(folder, 0700))
	must(t, os.WriteFile(file, []byte("peer transfer"), 0600))
	a.explore(root, "", "start")
	awaitOpen(t, a)
	a.act(command{Op: "paneSplit"})
	a.dropIntoPeer([]string{file}, folder, true, false)
	awaitOpen(t, a)
	if a.b.file != folder || !a.panes.peerFirst() || a.panes.peerTab() == nil || a.panes.peerTab().at.file != root {
		t.Fatalf("incorrect pane after drop: %q %v %s", a.b.file, a.paneModel(), a.v.Status)
	}
	for _, p := range []string{file, filepath.Join(folder, "sample.txt")} {
		got, err := os.ReadFile(p)
		must(t, err)
		if string(got) != "peer transfer" {
			t.Fatal("unexpected copy content")
		}
	}
}
