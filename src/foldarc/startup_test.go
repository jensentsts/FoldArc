package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestInitialArchiveFrame(t *testing.T) {
	for _, shell := range []bool{false, true} {
		a := newApp()
		file := filepath.Join(t.TempDir(), "资料.zip")
		must(t, os.WriteFile(file, previewZip(t, map[string]string{"hello.txt": "demo"}), 0600))
		if shell {
			a.shellAction("open", []string{file})
		} else {
			a.drop([]string{file})
		}
		first := a.present()
		if first.Screen != "list" || first.Title != "资料.zip" || !first.Busy || !first.Opening || len(first.Rows) > 0 {
			t.Fatal("unexpected initial frame", first)
		}
		awaitOpen(t, a)
		if a.v.Screen != "list" || a.v.Opening || len(a.v.Rows) != 1 {
			t.Fatal("archive failed to replace loading state")
		}
		a.shutdown()
	}
	a := newApp()
	if a.v.Screen != "home" {
		t.Fatal("ordinary startup")
	}
	a.open(filepath.Join(t.TempDir(), "missing.zip"), "")
	defer a.shutdown()
	deadline := time.After(5 * time.Second)
	for a.v.Busy {
		select {
		case update := <-a.update:
			update()
		case <-deadline:
			t.Fatal("failed open timed out")
		}
	}
	if !a.v.Failed || a.v.Opening || !a.v.Vacant || a.v.Screen != "list" {
		t.Fatal("cannot recover after failed open", a.v)
	}
}

func TestInitialPasswordCancel(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	dir := t.TempDir()
	f := filepath.Join(dir, "report.md")
	z := filepath.Join(dir, "report.zip")
	must(t, os.WriteFile(f, []byte("test"), 0600))
	must(t, packWithPassword(context.Background(), []string{f}, z, "normal", "test123", nil))
	a.drop([]string{z})
	awaitOpen(t, a)
	if a.v.Screen != "list" || !a.v.Opening || a.v.Dialog == nil || !a.v.Dialog.Secret {
		t.Fatal("password prompt lost archive context")
	}
	a.act(command{Op: "answer", Request: a.v.Dialog.ID, Index: 0})
	if a.v.Screen != "list" || !a.v.Vacant || a.v.Opening || a.v.Dialog != nil || a.pending != nil {
		t.Fatal("password cancellation lost the workbench")
	}
}

// Do not drain the entire queue before asserting. A bad intermediate state
// is enough for a visible flash, even if the last callback fixes it.
func waitForListFrames(t *testing.T, a *app) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		v := a.present()
		if v.Screen != "list" || v.Settings != 0 {
			t.Fatalf("unexpected frame: %q settings=%d busy=%v", v.Screen, v.Settings, v.Busy)
		}
		if !v.Busy {
			return
		}
		select {
		case update := <-a.update:
			update()
		case <-deadline:
			t.Fatal("listing did not settle")
		}
	}
}

func TestListFramesOnClose(t *testing.T) {
	for _, missing := range []bool{false, true} {
		a := newShelfTest(t)
		dir := t.TempDir()
		first := workspaceFixture(t, dir, "first.zip", "first")
		next := workspaceFixture(t, dir, "next.zip", "next")
		a.history.launching = true
		a.openMany([]string{first, next}, "")
		waitForListFrames(t, a)
		if a.b.file != first || len(a.history.past) != 0 {
			t.Fatal("unexpected launch state")
		}
		if missing {
			must(t, os.Remove(next))
		}
		a.act(command{Op: "closeRoot", Index: a.activeTab().id})
		if a.v.Busy && a.b != nil && a.b.kind == "workspace" && (!a.v.Opening || a.v.Title != "next.zip" || len(a.v.Tree) == 0) {
			t.Fatal("wrong loading state for adjacent tab")
		}
		waitForListFrames(t, a)
		if a.history.moving != nil || len(a.history.past) != 0 || len(a.history.future) != 0 {
			t.Fatal("temporary state got into history")
		}
		if missing {
			if !a.v.Failed || !a.v.Vacant || len(a.tabs) != 1 {
				t.Fatal("missing neighbor lost workspace")
			}
		} else {
			if a.v.Failed || a.b.file != next {
				t.Fatal("failed to resume", a.v.Status)
			}
			a.act(command{Op: "closeRoot", Index: a.activeTab().id})
			waitForListFrames(t, a)
			if !a.v.Vacant || len(a.tabs) != 0 {
				t.Fatal("last tab did not return to workbench")
			}
		}
	}
}
func TestListFramesOnFailure(t *testing.T) {
	a := newShelfTest(t)
	dir := t.TempDir()
	a.history.launching = true
	a.explore(dir, "", "start")
	if !a.v.Opening || !a.v.Local || a.v.HasArchive {
		t.Fatal("cold directory did not get a local list frame")
	}
	waitForListFrames(t, a)
	old := a.b
	missing := filepath.Join(dir, "missing.zip")
	a.open(missing, "")
	waitForListFrames(t, a)
	if !a.v.Failed || a.b != old {
		t.Fatal("failed open discarded previous folder")
	}
	a.act(command{Op: "settings"})
	a.act(command{Op: "tab", Index: 5})
	a.open(missing, "")
	if a.v.Settings != 6 {
		t.Fatal("hid settings while waiting")
	}
	for a.v.Busy {
		select {
		case update := <-a.update:
			update()
		case <-time.After(5 * time.Second):
			t.Fatal("timeout")
		}
		if a.present().Settings != 6 {
			t.Fatal("uncovered a page behind settings")
		}
	}
	if !a.v.Failed || a.b != old {
		t.Fatal("lost settings after failed open")
	}
	a.act(command{Op: "settings"})
	waitForListFrames(t, a)
	a.act(command{Op: "home"})
	if a.present().Screen != "home" {
		t.Fatal("explicit home navigation blocked")
	}
	a.act(command{Op: "backDir"})
	waitForListFrames(t, a)
	if a.b != old {
		t.Fatal("back did not preserve folder")
	}
	local := newShelfTest(t)
	local.history.launching = true
	local.explore(filepath.Join(dir, "missing-dir"), "", "start")
	waitForListFrames(t, local)
	if !local.v.Failed || !local.v.Local || !local.v.Collection || local.v.Vacant || local.v.Opening {
		t.Fatal("folder failure left the manager")
	}
	fresh := newShelfTest(t)
	fresh.history.launching = true
	fresh.openMany([]string{missing, filepath.Join(dir, "lost.zip")}, "")
	waitForListFrames(t, fresh)
	if !fresh.v.Vacant || !fresh.v.Failed || fresh.v.Opening {
		t.Fatal("failed batch left loading state")
	}
}

func TestListFramesOpenFromSettings(t *testing.T) {
	a := newShelfTest(t)
	dir := t.TempDir()
	first := workspaceFixture(t, dir, "first.zip", "one")
	next := workspaceFixture(t, dir, "next.zip", "two")
	a.open(first, "")
	waitForListFrames(t, a)
	a.act(command{Op: "settings"})
	a.act(command{Op: "tab", Index: 3})
	a.drop([]string{next})
	if a.v.Settings != 4 || a.b.file != first {
		t.Fatal("settings vanished before open completed")
	}
	awaitOpen(t, a)
	if a.v.Settings != 0 || a.b.file != next || a.v.Draft {
		t.Fatal("failed to open from settings")
	}
	for _, step := range []struct {
		op   string
		tab  int
		file string
	}{
		{"backDir", 4, next}, {"backDir", 0, first}, {"forwardDir", 4, first}, {"forwardDir", 0, next},
	} {
		a.act(command{Op: step.op})
		awaitOpen(t, a)
		if a.v.Settings != step.tab || a.b.file != step.file || a.v.Screen != "list" {
			t.Fatal("wrong page after", step.op, a.v.Settings, a.b.file)
		}
	}
}
