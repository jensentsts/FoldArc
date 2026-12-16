package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func expectShelfFile(t *testing.T, a *app, original string) {
	t.Helper()
	s, err := a.cfg.store(stationID)
	must(t, err)
	want, err := os.ReadFile(original)
	must(t, err)
	got, err := os.ReadFile(filepath.Join(s.files, filepath.Base(original)))
	must(t, err)
	if !bytes.Equal(want, got) {
		t.Fatal("shelf did not receive the original archive bytes")
	}
}

func TestShelfArchiveTargets(t *testing.T) {
	a := newShelfTest(t)
	a.cfg.Station.State = activated
	a.cfg.Station.Storage = stationCopy
	dir := t.TempDir()
	first := workspaceFixture(t, dir, "甲.zip", "a.txt")
	second := workspaceFixture(t, dir, "乙.zip", "b.txt")
	a.openMany([]string{first, second}, "")
	awaitOpen(t, a)
	b := a.b
	if b.file != first || !a.v.ReadOnly || !a.present().SendArchive || !a.present().CanStoreFiles {
		t.Fatal("missing whole-archive action")
	}
	a.act(command{Op: "sendStation"})
	awaitOpen(t, a)
	expectShelfFile(t, a, first)
	other := a.tabAt(second)
	previous := slices.Clone(a.tabs)
	a.act(command{Op: "dropRoot", Index: other.id, End: shelfBase + stationID})
	awaitOpen(t, a)
	expectShelfFile(t, a, second)
	if a.b != b || !slices.Equal(previous, a.tabs) || !a.v.ReadOnly || a.v.Dirty {
		t.Fatal("a drop changed tabs or modified the source")
	}
	a.act(command{Op: "select", Index: a.order[0]})
	if a.present().SendArchive {
		t.Fatal("member selection must take precedence")
	}
	a.act(command{Op: "sendStation"})
	awaitOpen(t, a)
	s, _ := a.cfg.store(stationID)
	data, err := os.ReadFile(filepath.Join(s.files, "a.txt"))
	must(t, err)
	if string(data) != "a.txt" {
		t.Fatal("wrong archive member")
	}
	a.openShelf(stationID)
	awaitOpen(t, a)
	third := workspaceFixture(t, dir, "丙.zip", "c.txt")
	a.drop([]string{third})
	awaitOpen(t, a)
	if a.v.Shelf != stationID || len(a.tabs) != 2 || len(a.order) != 4 {
		t.Fatal("shelf pane was intercepted by open")
	}
	expectShelfFile(t, a, third)
	a.dropOnTree([]string{third})
	awaitOpen(t, a)
	if a.b.file != third || len(a.tabs) != 3 {
		t.Fatal("tree background must still open a single archive")
	}
}

func TestShelfArchiveEditGuards(t *testing.T) {
	a := newShelfTest(t)
	a.cfg.Station.State = activated
	a.cfg.Station.Storage = stationCopy
	file := workspaceFixture(t, t.TempDir(), "locked.zip", "one")
	a.open(file, "")
	awaitOpen(t, a)
	tab := a.activeTab()
	tab.locked = false
	tab.dirty = true
	a.menuTab = tab.id
	send := command{Op: "rootStation", Index: -1}
	a.act(send)
	if a.v.Dialog == nil || a.v.Busy {
		t.Fatal("sent dirty tab silently")
	}
	a.act(command{Op: "answer", Request: a.v.Dialog.ID})
	s, _ := a.cfg.store(stationID)
	records, err := s.index()
	must(t, err)
	if len(records) != 0 || !tab.unsaved() {
		t.Fatal("cancel changed data")
	}
	a.act(send)
	a.act(command{Op: "answer", Request: a.v.Dialog.ID, Index: 1})
	awaitOpen(t, a)
	expectShelfFile(t, a, file)
	a.cfg.Station.State = installedOff
	a.act(send)
	if a.v.Busy || a.v.Dialog != nil || a.present().CanStoreFiles {
		t.Fatal("disabled plugin accepted a saved archive")
	}
	a.cfg.Station.State = activated
	a.cfg.HideTree = true
	a.act(command{Op: "dropRoot", Index: tab.id, End: shelfBase + stationID})
	if a.v.Dialog != nil {
		t.Fatal("hidden drop destination")
	}
	a.cfg.HideTree = false
	a.act(command{Op: "new"})
	draft := a.activeTab()
	draft.form.options.Destination = file
	a.act(command{Op: "dropRoot", Index: draft.id, End: shelfBase + stationID})
	if a.v.Busy || !a.v.Failed || a.present().SendArchive || a.v.Dialog != nil {
		t.Fatal("draft destination was treated as a saved file")
	}
}

func TestShelfArchiveHistory(t *testing.T) {
	if !historyAvailable {
		t.Skip("native clipboard only")
	}
	a := newShelfTest(t)
	a.cfg.Station.State = activated
	a.cfg.Station.Storage = stationCopy
	a.cfg.Clip.State = activated
	device := &fakeDevice{seq: 41}
	a.device = device
	file := workspaceFixture(t, t.TempDir(), "历史.zip", "inside.md")
	a.open(file, "")
	awaitOpen(t, a)
	if !a.present().CanRecordPaths || a.cfg.permitsShelf(clipID, "files.import") {
		t.Fatal("unexpected clipboard permissions")
	}
	a.act(command{Op: "rootHistory", Index: a.v.TabID})
	awaitOpen(t, a)
	if a.b.file != file || device.seq != 41 || device.reads != 0 {
		t.Fatal("unexpected navigation or clipboard mutation")
	}
	a.openShelf(clipID)
	awaitOpen(t, a)
	a.act(command{Op: "shelfKind", Index: 1})
	a.drop([]string{file})
	awaitOpen(t, a)
	if a.v.Shelf != clipID || len(a.order) != 1 || len(a.v.Rows) != 1 || a.v.Rows[0].Type != "文件位置" || !strings.Contains(a.v.Rows[0].Display, "历史.zip") {
		t.Fatal("history filter or label", a.v.Status, a.v.Rows)
	}
	l := a.b.shelf
	r := l.records[a.b.items[a.order[0]].name]
	data, e := l.store.readCapture(r)
	must(t, e)
	if r.Kind != "文件" || r.Bytes != int64(len(file)) || string(data.Data) != file || device.seq != 41 {
		t.Fatal("expected one path-only record")
	}
	a.act(command{Op: "shelfRestore"})
	awaitOpen(t, a)
	if string(device.restored.Data) != file || device.restored.Kind != "文件" {
		t.Fatal("restore did not recover file list")
	}
	a.receiveShelf(stationID, []string{filepath.Join(l.store.files, r.Name)})
	awaitOpen(t, a)
	if a.v.Dialog == nil {
		t.Fatal("originals need explicit approval")
	}
	a.act(command{Op: "answer", Index: 1, Request: a.v.Dialog.ID})
	awaitOpen(t, a)
	expectShelfFile(t, a, file)
	if a.v.Shelf != clipID {
		t.Fatal("import switched provider")
	}
	a.treeCopies = append(a.treeCopies, treeCopy{dir: filepath.Dir(file)})
	a.receiveShelf(clipID, []string{file})
	waitForListFrames(t, a)
	if !a.v.Failed || a.v.Shelf != clipID {
		t.Fatal("accepted an ephemeral path")
	}
	a.cfg.Clip.State = installedOff
	a.receiveShelf(clipID, []string{file})
	if a.v.Busy || a.present().CanRecordPaths {
		t.Fatal("revoked grant accepted")
	}
}

func TestShelfArchiveVolumes(t *testing.T) {
	a := newShelfTest(t)
	a.cfg.Station.State = activated
	a.cfg.Station.Storage = stationCopy
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "source.bin"), filepath.Join(dir, "all.zip")
	must(t, os.WriteFile(src, make([]byte, 150000), 0600))
	must(t, packVolumes(t.Context(), []string{src}, dst, "store", "", 64<<10, nil))
	a.open(volumePath(dst, 1), "")
	awaitOpen(t, a)
	parts := a.activeTab().volumes
	if len(parts) < 2 {
		t.Fatal("no split volumes")
	}
	a.act(command{Op: "sendStation"})
	awaitOpen(t, a)
	for _, p := range parts {
		expectShelfFile(t, a, p)
	}
}
