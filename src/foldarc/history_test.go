package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func stepHistory(t *testing.T, a *app, op, screen string) {
	t.Helper()
	a.act(command{Op: op})
	awaitOpen(t, a)
	if screen == "create" {
		if !a.v.Draft {
			t.Fatalf("%s: expected a draft in the shared list", op)
		}
		screen = "list"
	} else if screen == "list" && a.v.Draft {
		t.Fatalf("%s: unexpected active draft", op)
	}
	if a.v.Screen != screen || a.v.Failed || a.history.moving != nil {
		t.Fatalf("%s: want %s, got %s at %s: %s", op, screen, a.v.Screen, a.v.Address, a.v.Status)
	}
}

func TestHistoryAcrossScreens(t *testing.T) {
	dir := images(t)
	a := newApp()
	defer a.shutdown()
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	a.act(command{Op: "search", Text: "png"})
	first := a.v.Rows[0].ID
	a.act(command{Op: "select", Index: first})
	a.act(command{Op: "photo", Index: first})
	a.act(command{Op: "step", Index: 1})
	image := a.v.Caption
	stepHistory(t, a, "settings", "gallery")
	a.act(command{Op: "tab", Index: 4})
	stepHistory(t, a, "backDir", "gallery")
	if a.v.Settings != 0 || a.v.Caption != image {
		t.Fatal("settings exit")
	}
	stepHistory(t, a, "forwardDir", "gallery")
	if a.v.Settings != 5 {
		t.Fatal("settings tab")
	}
	stepHistory(t, a, "settings", "gallery")
	stepHistory(t, a, "backDir", "list")
	if a.v.Query != "png" || a.v.Selected != 1 || !a.selection[first] {
		t.Fatal("selection or filter lost")
	}
	stepHistory(t, a, "backDir", "home")
	if a.v.CanBack || !a.v.CanForward {
		t.Fatal("home history")
	}
	stepHistory(t, a, "forwardDir", "list")
	stepHistory(t, a, "forwardDir", "gallery")
	if a.v.Caption != image {
		t.Fatal("lost photo")
	}
	stepHistory(t, a, "backDir", "list")
	stepHistory(t, a, "packSelection", "create")
	if a.v.CanForward || len(a.files) != 1 {
		t.Fatal("new branch")
	}
	file := a.files[0]
	stepHistory(t, a, "home", "home")
	stepHistory(t, a, "backDir", "create")
	if len(a.files) != 1 || a.files[0] != file {
		t.Fatal("lost sources")
	}
	stepHistory(t, a, "backDir", "list")
	if a.v.Selected != 1 || a.v.Query != "png" {
		t.Fatal("lost underlying list")
	}
	stepHistory(t, a, "forwardDir", "create")
	stepHistory(t, a, "forwardDir", "home")
}

func TestHistorySourceFolder(t *testing.T) {
	dir := images(t)
	a := newApp()
	defer a.shutdown()
	a.stage([]string{dir})
	a.act(command{Op: "enter", Index: 0})
	awaitOpen(t, a)
	a.act(command{Op: "select", Index: a.v.Rows[0].ID})
	target := a.v.Rows[0].Name
	stepHistory(t, a, "home", "home")
	stepHistory(t, a, "backDir", "create")
	if a.v.Dir != 0 || a.v.Selected != 1 || a.v.Rows[0].Name != target {
		t.Fatal("draft folder")
	}
	stepHistory(t, a, "backDir", "create")
	if a.v.Dir != rootID {
		t.Fatal("draft root")
	}
	stepHistory(t, a, "backDir", "home")
	stepHistory(t, a, "forwardDir", "create")
	stepHistory(t, a, "forwardDir", "create")
	if a.v.Dir != 0 || a.v.Selected != 1 {
		t.Fatal("draft forward")
	}
}

func TestHistoryReopenNested(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	must(t, os.Mkdir(sub, 0700))
	must(t, os.WriteFile(filepath.Join(sub, "note.txt"), []byte("ok"), 0600))
	inner, outer := filepath.Join(dir, "inner.zip"), filepath.Join(dir, "outer.zip")
	must(t, pack(context.Background(), []string{sub}, inner, "normal", nil))
	must(t, pack(context.Background(), []string{inner}, outer, "normal", nil))
	a := newApp()
	defer a.shutdown()
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	enterNamed(t, a, "outer.zip")
	enterNamed(t, a, "inner.zip")
	enterNamed(t, a, "sub")
	where := a.v.Address
	stepHistory(t, a, "home", "home")
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	stepHistory(t, a, "backDir", "home")
	stepHistory(t, a, "backDir", "list")
	if a.v.Address != where || a.v.Depth != 1 || a.v.Rows[0].Name != "note.txt" {
		t.Fatal(a.v.Address)
	}
	stepHistory(t, a, "backDir", "list")
	stepHistory(t, a, "backDir", "list")
	if a.v.Depth != 0 || a.b.file != outer {
		t.Fatal(a.v.Address)
	}
	stepHistory(t, a, "backDir", "list")
	if !a.v.Local || a.selectedPaths() != outer {
		t.Fatal(a.v.Address, a.selectedPaths())
	}
	for range 3 {
		stepHistory(t, a, "forwardDir", "list")
	}
	if a.v.Address != where {
		t.Fatal(a.v.Address)
	}
}

func TestHistoryBoundAndPosition(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	dir := t.TempDir()
	for range 135 {
		f, err := os.CreateTemp(dir, "item")
		must(t, err)
		must(t, f.Close())
	}
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	a.nav.top = 80
	stepHistory(t, a, "new", "create")
	stepHistory(t, a, "backDir", "list")
	if a.v.ScrollRow != 80 || a.v.Offset > 80 || a.v.Offset+len(a.v.Rows) <= 80 {
		t.Fatal("top", a.v.ScrollRow, a.v.Offset)
	}
	for range 80 {
		stepHistory(t, a, "home", "home")
		stepHistory(t, a, "list", "list")
	}
	if len(a.history.past) > 128 {
		t.Fatal("unbounded history")
	}
}

func TestHistoryDraftRoundTrip(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	f := filepath.Join(first, "one.txt")
	z := filepath.Join(second, "two.zip")
	must(t, os.WriteFile(f, []byte("abc"), 0600))
	must(t, pack(context.Background(), []string{f}, z, "normal", nil))
	a := newApp()
	defer a.shutdown()
	a.explore(first, "", "start")
	awaitOpen(t, a)
	a.act(command{Op: "all"})
	stepHistory(t, a, "packSelection", "create")
	original := a.sources.draft
	a.v.Options.Volume = 6
	a.v.Options.VolumeSize = "129"
	a.v.Options.ZipStyle = 1
	stepHistory(t, a, "browseSources", "list")
	if !a.v.HasDraft || a.v.Selected != 1 || a.b.file != first {
		t.Fatal("lost origin")
	}
	stepHistory(t, a, "joinDraft", "create")
	if len(a.files) != 1 {
		t.Fatal("duplicate")
	}
	stepHistory(t, a, "browseSources", "list")
	a.explore(second, "", "dir")
	awaitOpen(t, a)
	a.act(command{Op: "all"})
	stepHistory(t, a, "joinDraft", "create")
	verify := func() {
		t.Helper()
		if a.sources.draft != original || !slices.Equal(a.files, []string{f, z}) || a.v.Options.VolumeSize != "129" || a.v.Options.ZipStyle != 1 {
			t.Fatal("draft changed", a.files, a.v.Options)
		}
	}
	verify()
	a.act(command{Op: "select", Index: 1})
	a.act(command{Op: "enter", Index: 1})
	awaitOpen(t, a)
	if a.v.Screen != "list" || a.b.file != z || !a.v.HasArchive {
		t.Fatal("did not open staged zip", a.v.Status)
	}
	stepHistory(t, a, "backDir", "create")
	verify()
	if a.v.Selected != 1 || !a.selection[1] {
		t.Fatal("lost selected source")
	}
	stepHistory(t, a, "backDir", "list")
	if a.b.file != second || a.v.Selected != 1 {
		t.Fatal("lost folder B")
	}
	stepHistory(t, a, "forwardDir", "create")
	verify()
	stepHistory(t, a, "new", "create")
	if len(a.files) != 0 || a.v.Options.Volume != 0 || a.sources.draft == original {
		t.Fatal("new draft reuses previous options")
	}
	stepHistory(t, a, "backDir", "create")
	verify()
	stepHistory(t, a, "forwardDir", "create")
	if len(a.files) != 0 || a.v.Options.Volume != 0 {
		t.Fatal("draft state leaked")
	}
}

func TestHistoryLostDirectory(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	removed, kept := t.TempDir(), t.TempDir()
	a.explore(removed, "", "start")
	awaitOpen(t, a)
	a.explore(kept, "", "dir")
	awaitOpen(t, a)
	must(t, os.Remove(removed))
	a.act(command{Op: "backDir"})
	for a.v.Busy {
		(<-a.update)()
	}
	if !a.v.Failed || a.b.file != kept || a.history.moving != nil {
		t.Fatal("failed visit", a.v.Status)
	}
	stepHistory(t, a, "backDir", "home")
	stepHistory(t, a, "forwardDir", "list")
	if a.b.file != kept {
		t.Fatal("lost next entry")
	}
}

func TestHistoryDirectOpen(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	dir := t.TempDir()
	f, z := filepath.Join(dir, "one"), filepath.Join(dir, "a.zip")
	must(t, os.WriteFile(f, []byte("a"), 0600))
	must(t, pack(context.Background(), []string{f}, z, "normal", nil))
	a.history.launching = true
	a.open(z, "")
	awaitOpen(t, a)
	stepHistory(t, a, "backDir", "list")
	if !a.v.Local || a.v.CanBack || !a.v.CanForward {
		t.Fatal("archive back loop")
	}
	stepHistory(t, a, "forwardDir", "list")
	if a.v.Local || !a.v.CanBack || a.v.CanForward {
		t.Fatal("archive forward loop")
	}
}
