//go:build !portable

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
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
