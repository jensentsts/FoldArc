package main

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func workspaceFixture(t *testing.T, dir, name string, members ...string) string {
	t.Helper()
	file := filepath.Join(dir, name)
	f, err := os.Create(file)
	must(t, err)
	w := zip.NewWriter(f)
	for _, n := range members {
		item, err := w.Create(n)
		must(t, err)
		_, err = item.Write([]byte(n))
		must(t, err)
	}
	must(t, w.Close())
	must(t, f.Close())
	return file
}
func workspaceStep(t *testing.T, a *app, op string, id int) {
	t.Helper()
	a.act(command{Op: op, Index: id})
	awaitOpen(t, a)
	if a.v.Failed || a.history.moving != nil {
		t.Fatalf("%s: %s", op, a.v.Status)
	}
}
func TestWorkspaceReadOnly(t *testing.T) {
	a := demoBook(t, "notes.txt", "second.txt")
	if !a.v.ReadOnly || a.v.Options != nil || a.v.TabID == 0 {
		t.Fatal("not locked")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	var temp string
	a.edit.launch = func(p string) error { temp = p; return nil }
	workspaceStep(t, a, "enter", 0)
	st, err := os.Stat(temp)
	must(t, err)
	if st.Mode().Perm()&0222 != 0 || len(a.edit.copies) != 0 {
		t.Fatal("writable temp or tracked editor", st.Mode())
	}
	for _, op := range []string{"delete", "rename", "insert", "save", "chooseOutput", "replace"} {
		a.act(command{Op: op})
		if !a.v.Failed || a.v.Dialog != nil || a.v.Busy {
			t.Fatal("blocked mutation", op)
		}
	}
	workspaceStep(t, a, "toggleLock", 0)
	if a.v.ReadOnly || a.v.Options == nil {
		t.Fatal("unlock")
	}
	workspaceStep(t, a, "new", 0)
	workspaceStep(t, a, "toggleLock", 0)
	a.drop([]string{temp})
	if len(a.files) != 0 || !a.v.Failed {
		t.Fatal("locked draft accepted drop")
	}
}
func TestWorkspaceDeferredEdits(t *testing.T) {
	a := demoBook(t, "one/a.txt", "two.txt")
	src := a.b.file
	before, err := os.ReadFile(src)
	must(t, err)
	root := a.v.TabID
	workspaceStep(t, a, "toggleLock", 0)
	a.menuFor(a.order[0])
	a.act(command{Op: "rename"})
	reply(t, a, 1, "renamed")
	reply(t, a, 1, "")
	if !a.v.Dirty || member(t, a.b, "renamed/a.txt") != "one/a.txt" {
		t.Fatal("not staged")
	}
	workspaceStep(t, a, "dir", a.order[0])
	p := filepath.Join(t.TempDir(), "extra.txt")
	must(t, os.WriteFile(p, []byte("new"), 0600))
	a.addToBook([]string{p})
	awaitOpen(t, a)
	if member(t, a.b, "renamed/extra.txt") != "new" {
		t.Fatal(a.v.Status)
	}
	workspaceStep(t, a, "new", 0)
	workspaceStep(t, a, "switchRoot", root)
	if a.nav.dir < 0 || len(a.order) != 2 || !a.v.Dirty || a.v.ReadOnly {
		t.Fatal("lost state", a.v.Status)
	}
	workspaceStep(t, a, "save", 0)
	if a.v.Dialog == nil || a.v.Dialog.Secondary == "" {
		t.Fatal("save confirmation")
	}
	reply(t, a, 0, "")
	disk, err := os.ReadFile(src)
	must(t, err)
	if !bytes.Equal(before, disk) {
		t.Fatal("wrote before explicit approval")
	}
	workspaceStep(t, a, "save", 0)
	reply(t, a, 1, "")
	if a.v.Dirty || a.v.Failed || a.v.TabID != root || member(t, a.b, "renamed/extra.txt") != "new" {
		t.Fatal(a.v.Status)
	}
	a.menuFor(a.order[0])
	workspaceStep(t, a, "delete", 0)
	reply(t, a, 1, "")
	workspaceStep(t, a, "save", 0)
	if a.v.Dirty || a.v.Dialog != nil || len(a.order) != 1 {
		t.Fatal("second save", a.v.Status)
	}
	workspaceStep(t, a, "toggleLock", 0)
	workspaceStep(t, a, "toggleLock", 0)
	a.menuFor(a.order[0])
	workspaceStep(t, a, "delete", 0)
	reply(t, a, 1, "")
	workspaceStep(t, a, "save", 0)
	if a.v.Dialog == nil {
		t.Fatal("relock did not reset confirmation")
	}
}
func TestWorkspaceBatchAndDrafts(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	dir := t.TempDir()
	p := workspaceFixture(t, dir, "A.zip", "v1/src/c/main.c", "v1/doc/a")
	q := workspaceFixture(t, dir, "B.zip", "raw/a", "output/b")
	r := workspaceFixture(t, dir, "C.zip", "v2/src/c/main.c", "v2/doc/a")
	a.drop([]string{p, q, r, q})
	if !a.v.Opening || a.v.Screen != "list" || a.v.Title != "A.zip" {
		t.Fatal("batch startup showed the home screen")
	}
	awaitOpen(t, a)
	if len(a.tabs) != 3 || a.tabs[0].file != p || a.tabs[1].file != r || a.tabs[2].file != q {
		t.Fatal("unexpected group", a.tabs)
	}
	workspaceStep(t, a, "new", 0)
	first := a.v.TabID
	a.stage([]string{p})
	workspaceStep(t, a, "renameRoot", first)
	reply(t, a, 1, "design")
	a.v.Options.VolumeSize = "145"
	workspaceStep(t, a, "new", 0)
	second := a.v.TabID
	a.stage([]string{q})
	workspaceStep(t, a, "switchRoot", first)
	if !slices.Equal(a.files, []string{p}) || filepath.Base(a.v.Options.Destination) != "design.zip" || a.v.Options.VolumeSize != "145" {
		t.Fatal("draft mixed")
	}
	for _, n := range a.v.Tree {
		if n.TabID == first && (n.Hint != "" || n.Name != "design.zip") {
			t.Fatal(n)
		}
		if n.TabID == a.tabs[0].id && n.Hint != p {
			t.Fatal(n)
		}
	}
	workspaceStep(t, a, "save", 0)
	if a.v.Draft || a.v.TabID != first || len(a.tabs) != 5 || a.v.Dirty {
		t.Fatal(a.v.Status)
	}
	workspaceStep(t, a, "switchRoot", second)
	if !slices.Equal(a.files, []string{q}) || a.v.Options.VolumeSize == "145" {
		t.Fatal("second draft")
	}
	workspaceStep(t, a, "closeRoot", second)
	reply(t, a, 0, "")
	if len(a.tabs) != 5 {
		t.Fatal("cancel closed draft")
	}
	workspaceStep(t, a, "closeRoot", second)
	reply(t, a, 1, "")
	if len(a.tabs) != 4 || a.tab(second) != nil {
		t.Fatal("stale root")
	}
}
func TestWorkspaceConversionAndConflict(t *testing.T) {
	a := demoBook(t, "source/a.md", "root.md")
	workspaceStep(t, a, "toggleLock", 0)
	orig := a.b.file
	before, err := os.ReadFile(orig)
	must(t, err)
	dest := filepath.Join(t.TempDir(), "copy.tar.gz")
	a.activeTab().form.changeFormat(2)
	a.v.Options.Destination = dest
	workspaceStep(t, a, "save", 0)
	if a.v.Dirty || a.b.file != dest || member(t, a.b, "source/a.md") != "source/a.md" {
		t.Fatal(a.v.Status)
	}
	after, err := os.ReadFile(orig)
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("changed source")
	}
	a.menuFor(a.order[0])
	workspaceStep(t, a, "delete", 0)
	reply(t, a, 1, "")
	workspaceStep(t, a, "save", 0)
	must(t, os.Rename(dest, dest+".old"))
	must(t, os.WriteFile(dest, []byte("external"), 0600))
	reply(t, a, 1, "")
	disk, err := os.ReadFile(dest)
	must(t, err)
	if !a.v.Failed || !a.v.Dirty || string(disk) != "external" {
		t.Fatal("source conflict", a.v.Status)
	}
}
func TestWorkspaceAddThroughBrowser(t *testing.T) {
	a := demoBook(t, "folder/readme.txt")
	workspaceStep(t, a, "toggleLock", 0)
	workspaceStep(t, a, "dir", a.order[0])
	p := filepath.Join(filepath.Dir(a.b.file), "local.txt")
	must(t, os.WriteFile(p, []byte("in folder"), 0600))
	workspaceStep(t, a, "browseSources", 0)
	if !a.v.Local || !a.v.HasDraft {
		t.Fatal("adding UI missing")
	}
	for i, e := range a.b.items {
		if e.name == "local.txt" {
			a.menuFor(i)
		}
	}
	workspaceStep(t, a, "joinDraft", 0)
	if !a.v.Dirty || member(t, a.b, "folder/local.txt") != "in folder" {
		t.Fatal("wrong destination")
	}
	a.act(command{Op: "quit"})
	if a.edit.exit || a.v.Dialog == nil {
		t.Fatal("silent discard")
	}
	reply(t, a, 0, "")
	if a.edit.exit {
		t.Fatal("cancel ignored")
	}
}
func TestWorkspacePasswordSaveAs(t *testing.T) {
	a := demoBook(t, "readme.txt")
	workspaceStep(t, a, "toggleLock", 0)
	out := filepath.Join(t.TempDir(), "secret.zip")
	a.v.Options.Destination = out
	a.act(a.v.Options.saveCommand("lock"))
	awaitOpen(t, a)
	if a.v.Failed || !a.v.ReadOnly {
		t.Fatal(a.v.Status)
	}
	b, err := openBook(context.Background(), out, "lock")
	must(t, err)
	defer b.Close()
	if !b.encrypted || member(t, b, "readme.txt") != "readme.txt" {
		t.Fatal("not encrypted")
	}
}

func TestWorkspaceCloseRestoresAndRevalidates(t *testing.T) {
	a := demoBook(t, "folder/x.txt")
	src, first := a.b.file, a.v.TabID
	workspaceStep(t, a, "toggleLock", 0)
	a.activeTab().confirmed = true
	workspaceStep(t, a, "dir", a.order[0])
	second := workspaceFixture(t, t.TempDir(), "other.zip", "a.txt")
	a.open(second, "")
	awaitOpen(t, a)
	workspaceStep(t, a, "closeRoot", a.v.TabID)
	if a.v.TabID != first || a.nav.dir < 0 || a.v.ReadOnly || !a.activeTab().confirmed {
		t.Fatal("lost active folder or consent", a.v.Status)
	}
	a.open(second, "")
	awaitOpen(t, a)
	must(t, os.Rename(src, src+".old"))
	workspaceFixture(t, filepath.Dir(src), filepath.Base(src), "changed.txt")
	workspaceStep(t, a, "switchRoot", first)
	if !a.v.ReadOnly || a.activeTab().confirmed || member(t, a.b, "changed.txt") != "changed.txt" {
		t.Fatal("old consent survived external replacement")
	}
}

func TestWorkspaceLockedDraftAndPaste(t *testing.T) {
	a := demoBook(t, "folder/a.md")
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	first := a.v.TabID
	src := filepath.Join(t.TempDir(), "source.txt")
	must(t, os.WriteFile(src, []byte("draft"), 0600))
	workspaceStep(t, a, "new", 0)
	a.stage([]string{src})
	workspaceStep(t, a, "toggleLock", 0)
	reply(t, a, 2, "")
	if !a.v.ReadOnly || !a.v.Dirty {
		t.Fatal("expected protected draft")
	}
	var opened string
	a.edit.launch = func(p string) error { opened = p; return nil }
	workspaceStep(t, a, "enter", 0)
	fi, err := os.Stat(opened)
	must(t, err)
	if opened == src || fi.Mode().Perm()&0222 != 0 {
		t.Fatal("draft opened writable source", opened)
	}
	workspaceStep(t, a, "switchRoot", first)
	workspaceStep(t, a, "toggleLock", 0)
	workspaceStep(t, a, "dir", a.order[0])
	a.stagePaste([]pastePart{{name: "text.txt", data: []byte("clip")}})
	awaitOpen(t, a)
	if !a.v.Dirty || member(t, a.b, "folder/text.txt") != "clip" {
		t.Fatal("paste not staged", a.v.Status)
	}
	tmp := a.activeTab().plan.add[0].file
	workspaceStep(t, a, "new", 0)
	workspaceStep(t, a, "switchRoot", first)
	workspaceStep(t, a, "save", 0)
	reply(t, a, 1, "")
	if member(t, a.b, "folder/text.txt") != "clip" {
		t.Fatal(a.v.Status)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("paste temp not retired")
	}
}
