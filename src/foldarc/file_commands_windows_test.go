//go:build !portable

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func menuFixture(t *testing.T) *app {
	t.Helper()
	t.Setenv("FOLDARC_CONFIG_DIR", t.TempDir())
	a := newApp()
	t.Cleanup(a.shutdown)
	a.cfg.HideTree = true
	a.b = &book{file: t.TempDir(), kind: "folder", local: true}
	for _, name := range []string{"note.txt", "link.lnk", "folder", "archive.zip", "word.docx", "app.exe", "img.png"} {
		must(t, a.b.add(entry{name: name, dir: name == "folder"}))
	}
	a.list()
	return a
}

func TestTargetMenus(t *testing.T) {
	a := menuFixture(t)
	m := &listMouse{a: a}
	check := func(kind string, want, ban []string) {
		t.Helper()
		ops := map[string]bool{}
		for _, it := range contextActions(kind, false) {
			ops[it.Op] = true
		}
		for _, op := range want {
			if !ops[op] {
				t.Errorf("%s missing %s", kind, op)
			}
		}
		for _, op := range ban {
			if ops[op] {
				t.Errorf("%s offers %s", kind, op)
			}
		}
	}
	for i, kind := range []string{"localFileMenu", "diskLinkMenu", "diskFolderMenu", "diskArchiveMenu", "localPackageMenu", "diskProgramMenu", "localPhotoMenu"} {
		if got := m.desktopMenu(a.menuFor(i)); got != kind {
			t.Errorf("menu for %s: %s", a.b.items[i].name, got)
		}
		check(kind, []string{"properties", "copyFiles", "deleteLocal", "moreShell"}, []string{"shelfDelete", "delete", "binEmpty"})
	}
	check("diskLinkMenu", []string{"linkLocation"}, []string{"archiveSmart", "pasteInto"})
	check("diskFolderMenu", []string{"pasteInto", "folderTab", "windowTarget"}, []string{"linkLocation"})
	check("diskArchiveMenu", []string{"archiveSmart", "archiveTest", "archiveQuick"}, nil)
	check("localPackageMenu", []string{"openAsArchive"}, []string{"archiveSmart"})
	a.selectEntries(command{Op: "batch", IDs: []int{2, 0}})
	kind := m.desktopMenu(a.menuFor(2))
	if kind != "mixedFilesMenu" || len(a.deleteTargets()) != 2 {
		t.Fatal(kind, a.selection)
	}
	check(kind, []string{"deleteLocal", "rename", "packEach"}, []string{"toFolder", "moveFolder", "folderTab", "enter", "pasteInto"})
	kind = m.desktopMenu(a.menuFor(-1))
	if kind != "localEmptyMenu" || len(a.selection) != 0 || len(a.deleteTargets()) != 0 {
		t.Fatal(kind, a.selection)
	}
	check(kind, []string{"contextNew", "contextView", "paste", "undoBin", "properties"}, []string{"deleteLocal", "deleteForever", "cutFiles", "rename"})
	for _, name := range []string{"rootBackgroundMenu", "driveMenu", "parentMenu", "binMenu", "clipItemMenu", "stationItemMenu", "shelfChildMenu", "sourcesMenu", "sourceEmptyMenu", "memberMenu", "filesMenu", "batchMenu", "emptyMenu"} {
		check(name, nil, []string{"deleteLocal", "deleteForever", "moveFolder"})
	}
	check("tabMenu", []string{"tabNew", "tabDuplicate", "tabCopyPath", "tabClose"}, nil)
	check("binMenu", []string{"binProperties", "binOpen", "undoBin", "deletePrefs"}, nil)
	check("filesMenu", []string{"delete", "toggleLock", "properties"}, nil)
}

func TestLocalDeleteGuards(t *testing.T) {
	for _, p := range []string{`C:\`, `C:\x\..\y`, `\\host\share\`, `\\?\C:\folder`, `\\.\PhysicalDrive0`, `C:\$RECYCLE.BIN\other\item`, systemRoot().address, recyclePath, ".."} {
		if removablePath(p) {
			t.Errorf("unsafe delete path %q", p)
		}
	}
	a := menuFixture(t)
	var op string
	m := listMouse{a: a, enabled: func() bool { return true }, enqueue: func(c command) { op = c.Op }}
	key := func(k uintptr, ctrl, shift bool, want string) {
		t.Helper()
		op = ""
		m.shortcut(k, ctrl, shift, false)
		if op != want {
			t.Errorf("got %q want %q", op, want)
		}
	}
	key(46, false, false, "")
	a.menuFor(1)
	if targets := a.deleteTargets(); len(targets) != 1 || filepath.Base(targets[0].file) != "link.lnk" {
		t.Fatal(targets)
	}
	key(46, false, false, "deleteLocal")
	key(46, false, true, "deleteForever")
	key('Z', true, false, "")
	m.undoBin = []binReceipt{{}}
	key('Z', true, false, "undoBin")
	m.typing = true
	key(46, false, true, "")
	key('Z', true, false, "")
	m.typing = false
	a.cfg.DisableDeleteKeys = true
	key(46, false, false, "")
	key(46, false, true, "")
	m.askDelete(false)
	if d := a.v.Dialog; d == nil || d.Primary != "移入回收站" || d.Secondary != "永久删除…" || d.Permanent {
		t.Fatalf("missing explicit recycle decision: %+v", d)
	}
	a.answer(command{Request: a.v.Dialog.ID, Index: 2})
	if d := a.v.Dialog; d == nil || !d.Permanent || a.v.Busy {
		t.Fatal("missing second confirmation", d)
	}
	a.answer(command{Request: a.v.Dialog.ID})
	a.cfg.QuickDelete = true
	a.cfg.DeleteMode = deleteRecycle
	a.configure("quickDelete", 0)
	if !a.cfg.QuickDelete {
		t.Fatal("disabled setting was toggled")
	}
	m.askDelete(false)
	if d := a.v.Dialog; d == nil || d.Primary != "移入回收站" || d.Secondary != "" || a.v.Busy {
		t.Fatalf("quick preference bypassed recycle-only mode: %+v", d)
	}
	a.answer(command{Request: a.v.Dialog.ID})
	for _, mode := range []int{deleteSystem, deleteRecycle, deletePermanent} {
		a.cfg.DeleteMode = mode
		m.askDelete(mode != deletePermanent)
		d := a.v.Dialog
		if d == nil || !d.Permanent || d.Detail != "link.lnk" {
			t.Fatalf("no permanent warning %+v", d)
		}
		a.answer(command{Op: "answer", Request: d.ID, Index: 0})
		if a.v.Busy || a.v.Dialog != nil {
			t.Fatal("cancel started a job")
		}
	}
	must(t, savePreferences(a.cfg))
	b := newApp()
	defer b.shutdown()
	b.loadPreferences()
	if b.cfg.DeleteMode != deletePermanent || !b.cfg.QuickDelete || !b.cfg.DisableDeleteKeys {
		t.Fatal("deletion settings lost")
	}
	a.v.Shelf = clipID
	if a.deleteTargets() != nil {
		t.Fatal("clipboard entry is not a local delete target")
	}
	a.v.Shelf = 0
	a.selection[299] = true
	if a.deleteTargets() != nil {
		t.Fatal("invalid partial selection")
	}
	s := &binSink{mode: deleteRecycle, ctx: context.Background()}
	if binPreDelete(s, 0, nil) != abortOperation || !s.refused.Load() {
		t.Fatal("silent permanent fallback")
	}
}

func TestLocalDeleteStaleBatch(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "keep.txt")
	must(t, os.WriteFile(f, []byte("keep"), 0600))
	files := []deleteItem{{file: f, size: 4}, {file: filepath.Join(dir, "missing")}}
	if _, err := removeWithShell(context.Background(), 0, files, deleteRecycle); err != errDeleteTarget {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(f); err != nil || string(data) != "keep" {
		t.Fatal("partially removed invalid batch")
	}
	files[0].size = 3
	if files[0].valid() {
		t.Fatal("stale file")
	}
}
