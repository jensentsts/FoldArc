package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestLockDiscardRestoresSavedArchive(t *testing.T) {
	a := demoBook(t, "原件.txt")
	original := a.b.file
	before, err := os.ReadFile(original)
	must(t, err)
	workspaceStep(t, a, "toggleLock", 0)
	tab := a.activeTab()
	a.stagePaste([]pastePart{{name: "临时.txt", data: []byte("work")}})
	awaitOpen(t, a)
	temp := tab.plan.add[0].file
	tab.form.options.Destination = filepath.Join(t.TempDir(), "other.zip")
	tab.form.options.Level = 2
	tab.hasSecret = true
	workspaceStep(t, a, "toggleLock", 0)
	if a.v.Dialog == nil || a.v.Dialog.Secondary != "放弃修改" || tab.locked {
		t.Fatal("expected decision before locking")
	}
	reply(t, a, 0, "")
	if tab.locked || !a.v.Dirty || member(t, a.b, "临时.txt") != "work" {
		t.Fatal("cancel lost pending content")
	}
	workspaceStep(t, a, "toggleLock", 0)
	reply(t, a, 2, "")
	if !a.v.ReadOnly || a.v.Dirty || a.v.Options != nil || tab.pending != nil || tab.base != nil || tab.hasSecret || tab.form.options != tab.initial || len(a.order) != 1 {
		t.Fatalf("discard failed: %s", a.v.Status)
	}
	if _, err := os.Stat(temp); !os.IsNotExist(err) {
		t.Fatalf("staging file retained: %v", err)
	}
	after, err := os.ReadFile(original)
	must(t, err)
	if !bytes.Equal(before, after) || member(t, a.b, "原件.txt") != "原件.txt" {
		t.Fatal("discard wrote to disk")
	}
	workspaceStep(t, a, "toggleLock", 0)
	if a.v.Dirty || a.v.Options.Destination != original {
		t.Fatal("stale options after unlock")
	}
}

func TestLockOnlyAfterSuccessfulSave(t *testing.T) {
	a := demoBook(t, "原件.txt")
	workspaceStep(t, a, "toggleLock", 0)
	a.stagePaste([]pastePart{{name: "新文件.txt", data: []byte("ok")}})
	awaitOpen(t, a)
	tab := a.activeTab()
	original := tab.file
	workspaceStep(t, a, "toggleLock", 0)
	reply(t, a, 1, "")
	if a.v.ReadOnly || a.v.Dialog == nil || a.v.Dialog.Secondary != "另存为…" {
		t.Fatal("bypassed overwrite confirmation")
	}
	reply(t, a, 0, "")
	if tab.locked || !a.v.Dirty {
		t.Fatal("cancelled overwrite locked changes")
	}
	// A cancelled lock intent must not affect a later Ctrl+S.
	workspaceStep(t, a, "save", 0)
	reply(t, a, 1, "")
	if tab.locked || a.v.Dirty || !tab.confirmed {
		t.Fatal("regular save incorrectly locked")
	}
	existing := workspaceFixture(t, t.TempDir(), "taken.zip", "other")
	tab.form.options.Destination = existing
	a.treeRows()
	workspaceStep(t, a, "toggleLock", 0)
	reply(t, a, 1, "")
	if !a.v.Failed || tab.locked || !tab.unsaved() || a.v.Options.Destination != existing {
		t.Fatal("failed save lost edits", a.v.Status)
	}
	a.status("就绪", false)
	dest := filepath.Join(t.TempDir(), "saved.zip")
	tab.form.options.Destination = dest
	a.treeRows()
	workspaceStep(t, a, "toggleLock", 0)
	reply(t, a, 1, "")
	if tab.file != dest || !a.v.ReadOnly || tab.confirmed || a.v.Dirty || member(t, a.b, "新文件.txt") != "ok" {
		t.Fatal("save as + lock", a.v.Status)
	}
	if _, err := os.Stat(original); err != nil {
		t.Fatal(err)
	}
}

func TestLockDraftSaveWithPassword(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	workspaceStep(t, a, "new", 0)
	a.stagePaste([]pastePart{{name: "private.txt", data: []byte("data")}})
	awaitOpen(t, a)
	tab := a.activeTab()
	tab.form.options.Destination = filepath.Join(t.TempDir(), "protected.zip")
	tab.hasSecret = true
	a.act(command{Op: "toggleLock", Password: "foldarc-test"})
	reply(t, a, 1, "")
	if !a.v.ReadOnly || a.v.Draft || a.v.Dirty || !a.b.encrypted || tab.hasSecret || tab.confirmed {
		t.Fatal("password or lock lost", a.v.Status)
	}
}

func TestLockReviewsExternalEditsFirst(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	a := demoBook(t, "edit.txt")
	workspaceStep(t, a, "toggleLock", 0)
	var temp string
	a.edit.launch = func(p string) error { temp = p; return nil }
	workspaceStep(t, a, "enter", a.order[0])
	must(t, os.WriteFile(temp, []byte("changed"), 0600))
	workspaceStep(t, a, "toggleLock", 0)
	if a.v.Dialog == nil || a.v.Dialog.Primary != "应用更改" || a.v.ReadOnly {
		t.Fatal("external changes skipped", a.v.Status)
	}
	reply(t, a, 1, "")
	if a.v.Dialog == nil || a.v.Dialog.Primary != "保存后只读" || a.v.ReadOnly || member(t, a.b, "edit.txt") != "changed" {
		t.Fatal("lost external changes", a.v.Status)
	}
	reply(t, a, 1, "")
	reply(t, a, 1, "")
	if !a.v.ReadOnly || a.v.Dirty || member(t, a.b, "edit.txt") != "changed" {
		t.Fatal("external save-and-lock failed", a.v.Status)
	}
}

func TestLockPreservesNamedEmptyDraft(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	workspaceStep(t, a, "new", 0)
	tab := a.activeTab()
	if tab.unsaved() {
		t.Fatal("generated name alone marked as user change")
	}
	workspaceStep(t, a, "renameRoot", tab.id)
	reply(t, a, 1, "待补充")
	workspaceStep(t, a, "toggleLock", 0)
	if a.v.Dialog == nil || a.v.Dialog.Secondary != "保留草稿并锁定" {
		t.Fatal("name change missing")
	}
	reply(t, a, 2, "")
	workspaceStep(t, a, "toggleLock", 0)
	if a.v.ReadOnly || tab.title() != "待补充.zip" || !a.v.Dirty {
		t.Fatal("draft name or state lost")
	}
}
