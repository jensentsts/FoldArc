package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func newShelfTest(t *testing.T) *app {
	t.Helper()
	t.Setenv("FOLDARC_CONFIG_DIR", t.TempDir())
	a := newApp()
	a.cfg.TempRoot = tempRoot(t.TempDir())
	t.Cleanup(a.shutdown)
	return a
}
func TestStationFromFolderToDraft(t *testing.T) {
	a := newShelfTest(t)
	if a.cfg.hasShelves() {
		t.Fatal("no implicit activation")
	}
	a.act(command{Op: "shelfSettings"})
	a.act(command{Op: "plugin", Text: "on", Index: stationID})
	// This test deletes its inputs and searches the retained snapshots.
	// Go's test scratch root can differ from the OS temp directory.
	a.act(command{Op: "storage", Index: stationCopy})
	a.act(command{Op: "pluginDays", Index: stationID, Text: "1"})
	a.act(command{Op: "pluginQuota", Index: stationID, Text: "32"})
	a.act(command{Op: "shelfOpen", Index: stationID})
	awaitOpen(t, a)
	if !a.v.ShelfTop || a.v.Shelf != stationID || a.v.CanUp || len(a.v.Tree) != 1 {
		t.Fatal("missing station", a.v.Status)
	}
	src := t.TempDir()
	doc := filepath.Join(src, "文档.txt")
	must(t, os.WriteFile(doc, []byte("文字测试 · sky"), 0600))
	dir := filepath.Join(src, "目录")
	must(t, os.Mkdir(dir, 0700))
	inside := filepath.Join(dir, "word.docx")
	must(t, os.WriteFile(inside, []byte("test"), 0600))
	a.addInputs([]string{doc, dir})
	awaitOpen(t, a)
	if len(a.order) != 2 || a.v.Failed {
		t.Fatal("import", a.v.Status)
	}
	must(t, os.Remove(doc))
	must(t, os.WriteFile(inside, []byte("changed"), 0600))
	s := a.b.shelf.store
	if s.policy.MiB != 32 || s.policy.Days != 1 || !under(string(a.cfg.TempRoot), s.files) {
		t.Fatal("settings", s)
	}
	a.act(command{Op: "search", Text: "Sky"})
	if len(a.order) != 1 || a.v.Rows[0].Name != "文档.txt" {
		t.Fatal("content search")
	}
	a.act(command{Op: "search"})
	a.act(command{Op: "shelfKind", Index: 3})
	if len(a.order) != 1 {
		t.Fatal("type")
	}
	enterNamed(t, a, "目录")
	if a.v.ShelfTop || a.v.Shelf != 2 || len(a.order) != 1 {
		t.Fatal("nested directory")
	}
	b, e := os.ReadFile(filepath.Join(a.b.file, "word.docx"))
	must(t, e)
	if string(b) != "test" {
		t.Fatal("reference instead of copy")
	}
	a.act(command{Op: "up"})
	awaitOpen(t, a)
	a.act(command{Op: "shelfDays", Index: 1})
	if len(a.order) != 2 {
		t.Fatal("date")
	}
	a.act(command{Op: "shelfKind", Index: 1})
	a.act(command{Op: "select", Index: a.order[0]})
	a.act(command{Op: "packSelection"})
	awaitOpen(t, a)
	if !a.v.Draft || len(a.files) != 1 {
		t.Fatal("draft integration", a.v.Status)
	}
	if e = s.prune(a.protectedPaths(false), nil, true); e == nil {
		t.Fatal("draft reference should be retained")
	}
	if _, e = os.Stat(a.files[0]); e != nil {
		t.Fatal("live selection removed", e)
	}
	if data, _ := os.ReadFile(inside); string(data) != "changed" {
		t.Fatal("original touched")
	}
	if _, e = os.Stat(filepath.Join(s.files, "目录")); !os.IsNotExist(e) {
		t.Fatal("unused folder retained")
	}
	a.act(command{Op: "shelfSettings"})
	a.act(command{Op: "plugin", Text: "remove", Index: stationID})
	if a.cfg.enabled(stationID) {
		t.Fatal("uninstall")
	}
	a.act(command{Op: "plugin", Text: "on", Index: stationID})
	if a.cfg.enabled(stationID) {
		t.Fatal("bypass reinstall")
	}
	a.act(command{Op: "plugin", Text: "install", Index: stationID})
	a.act(command{Op: "plugin", Text: "on", Index: stationID})
	check := newApp()
	check.loadPreferences()
	if !check.cfg.enabled(stationID) || check.cfg.Station.Days != 1 {
		t.Fatal("preferences")
	}
	records, e := s.index()
	must(t, e)
	if len(records) != 1 {
		t.Fatal("uninstall removed data")
	}
	oldRoot := string(a.cfg.TempRoot)
	a.changeTempRoot(t.TempDir())
	newStore, _ := a.cfg.store(stationID)
	if newStore.files == s.files {
		t.Fatal("root unchanged")
	}
	a.changeTempRoot(oldRoot)
	a.act(command{Op: "shelfOpen", Index: stationID})
	awaitOpen(t, a)
	if len(a.order) != 1 {
		t.Fatal("original location no longer accessible")
	}
}
func TestShelfLimitsAndCleanup(t *testing.T) {
	a := newShelfTest(t)
	s, e := a.cfg.store(stationID)
	must(t, e)
	s.policy.MiB = 1
	ctx := t.Context()
	item := capture{Name: "same.bin", Kind: "文件", Data: bytes.Repeat([]byte{1}, 1<<18)}
	name, e := s.insert(ctx, []capture{item, item}, nil)
	must(t, e)
	if name != item.Name {
		t.Fatal("rename")
	}
	unmanaged := filepath.Join(s.files, "mine.txt")
	must(t, os.WriteFile(unmanaged, []byte("private"), 0600))
	if _, e = s.insert(ctx, []capture{item, item, item, item, item}, nil); !errors.Is(e, errShelfFull) {
		t.Fatal("oversized batch", e)
	}
	for _, in := range []capture{{Name: "../target"}, {Name: ".", Data: []byte{}}, {Name: "cycle", File: filepath.Dir(s.base)}} {
		if _, e = s.insert(ctx, []capture{in}, nil); e == nil {
			t.Fatal("invalid path", in.Name)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e = s.insert(cancelled, []capture{item}, nil); !errors.Is(e, context.Canceled) {
		t.Fatal("cancellation", e)
	}
	entries, e := s.index()
	must(t, e)
	if len(entries) != 2 || entries[0].Name == entries[1].Name {
		t.Fatal("failed insert changed collection")
	}
	first := filepath.Join(s.files, name)
	_, e = s.insert(ctx, []capture{item, item, item}, []string{first})
	must(t, e)
	entries, e = s.index()
	must(t, e)
	if len(entries) != 4 {
		t.Fatal("limit", len(entries))
	}
	if _, e = os.Stat(first); e != nil {
		t.Fatal("active eviction")
	}
	victims, e := s.victims(entries, []string{first}, 0, 0, time.Now().AddDate(0, 0, 8))
	must(t, e)
	if len(victims) != 3 {
		t.Fatal("age")
	}
	must(t, s.prune(nil, map[string]bool{name: true}, false))
	if _, e = os.Stat(first); !os.IsNotExist(e) {
		t.Fatal("selected still present")
	}
	must(t, s.prune(nil, nil, true))
	if b, e := os.ReadFile(unmanaged); e != nil || string(b) != "private" {
		t.Fatal("unmanaged data touched")
	}
}
func TestShelfConfirmedDeletion(t *testing.T) {
	a := newShelfTest(t)
	a.cfg.Station.State = activated
	a.openShelf(2)
	awaitOpen(t, a)
	a.deposit(nil, []capture{{Name: "a.txt", Kind: "文本", Data: []byte("aa")}, {Name: "b.txt", Kind: "文本", Data: []byte("bb")}})
	awaitOpen(t, a)
	for _, answer := range []int{0, 1} {
		if a.v.Selected != 1 {
			t.Fatal("expected selection", a.v.Selected)
		}
		a.act(command{Op: "shelfDelete"})
		if a.v.Dialog == nil {
			t.Fatal("missing confirmation")
		}
		a.answer(command{Request: a.v.Dialog.ID, Index: answer})
		awaitOpen(t, a)
		if len(a.order) != 2-answer {
			t.Fatal("delete behavior")
		}
	}
}
func TestHistoryStorageRoundtrip(t *testing.T) {
	a := newShelfTest(t)
	s, e := a.cfg.store(clipID)
	must(t, e)
	in := capture{Name: "文本.txt", Kind: "对象", Data: []byte("混合 🧪"), Extra: []rawFormat{{Name: "App format", Data: []byte{1, 0, 255, 9, 0}}, {Name: "RTF", Data: []byte("abc")}}}
	for range 2 {
		_, e = s.insert(t.Context(), []capture{in}, nil)
		must(t, e)
	}
	list, e := s.index()
	must(t, e)
	if len(list) != 1 || list[0].Bytes != int64(len(in.Data)+8) {
		t.Fatal("duplicate / total")
	}
	got, e := s.readCapture(list[0])
	must(t, e)
	if !reflect.DeepEqual(got, in) {
		t.Fatal("original bytes lost")
	}
	if _, e = s.insert(t.Context(), []capture{{Name: "bad", File: "secret"}}, nil); e == nil {
		t.Fatal("automatic file fetch")
	}
	list[0].Created = time.Now().AddDate(0, 0, -4)
	book, e := readDirectory(t.Context(), s.files)
	must(t, e)
	must(t, s.load(t.Context(), book))
	must(t, book.buildTree(t.Context()))
	l := book.shelf
	l.records[in.Name].Created = list[0].Created
	l.days = 1
	if len(l.filter(book, []int{0}, "")) != 0 {
		t.Fatal("today includes older text")
	}
	l.days = 7
	l.kind = 4
	if len(l.filter(book, []int{0}, "app format")) != 1 {
		t.Fatal("format search")
	}
}

type fakeDevice struct {
	seq            uintptr
	reads, checks  int
	next, restored capture
	err            error
}

func (d *fakeDevice) Sequence() uintptr { d.checks++; return d.seq }
func (d *fakeDevice) Capture(auto, objects bool) ([]string, []capture, error) {
	d.reads++
	in := d.next
	if !objects {
		in.Extra = nil
	}
	return nil, []capture{in}, d.err
}
func (d *fakeDevice) Restore(in capture) error { d.restored = in; d.seq++; return nil }
func TestHistoryOptInAndRestore(t *testing.T) {
	if !historyAvailable {
		t.Skip("native adapter only")
	}
	a := newShelfTest(t)
	dev := &fakeDevice{seq: 100, next: capture{Name: "记录.txt", Kind: "文本", Data: []byte("info"), Extra: []rawFormat{{Name: "MathType sample", Data: []byte{5, 6, 0}}}}}
	a.device = dev
	poll := func() {
		a.plugins.next = time.Time{}
		a.pluginTick()
		waitView(t, a, func() bool { return !a.plugins.busy && !a.v.Busy })
	}
	poll()
	if dev.checks != 0 {
		t.Fatal("queried clipboard before opt-in")
	}
	a.act(command{Op: "shelfSettings"})
	a.act(command{Op: "plugin", Index: 1, Text: "objects"})
	a.act(command{Op: "plugin", Index: 1, Text: "on"})
	poll()
	if dev.reads != 0 {
		t.Fatal("copied previous contents")
	}
	dev.seq++
	poll()
	dev.seq++
	dev.err = errSkipClip
	poll()
	dev.err = nil
	a.openShelf(1)
	awaitOpen(t, a)
	if len(a.order) != 1 || a.v.Shelf != 1 {
		t.Fatal("watcher", a.v.Status)
	}
	a.act(command{Op: "select", Index: a.order[0]})
	a.act(command{Op: "shelfRestore"})
	awaitOpen(t, a)
	if !reflect.DeepEqual(dev.restored, dev.next) {
		t.Fatal("restore", a.v.Status)
	}
	poll()
	if dev.reads != 2 {
		t.Fatal("recapture of own restore")
	}
	a.act(command{Op: "shelfSettings"})
	a.act(command{Op: "plugin", Index: 1, Text: "off"})
	dev.seq++
	poll()
	if dev.reads != 2 || a.cfg.enabled(clipID) {
		t.Fatal("still reading when disabled")
	}
}
func TestTempUsageKeepsUnrelated(t *testing.T) {
	r := tempRoot(t.TempDir())
	dir, err := r.dir("transfers")
	must(t, err)
	dir = filepath.Join(dir, "transfer-12")
	must(t, os.Mkdir(dir, 0700))
	file := filepath.Join(dir, "unmarked.bin")
	must(t, os.WriteFile(file, make([]byte, 4096), 0600))
	if !strings.Contains(r.inspectCache("").Summary, "4.0 KiB") {
		t.Fatal(r.inspectCache("").Summary)
	}
	must(t, r.clean(""))
	if _, err = os.Stat(file); err != nil {
		t.Fatal(err)
	}
}

func TestShelfFromArchive(t *testing.T) {
	a := newShelfTest(t)
	a.cfg.Station.State = activated
	file := filepath.Join(t.TempDir(), "项目.zip")
	before := previewZip(t, map[string]string{"图纸/说明.txt": "FoldArc", "skip.txt": "skip"})
	must(t, os.WriteFile(file, before, 0600))
	a.open(file, "")
	awaitOpen(t, a)
	if !a.v.HasArchive || !a.v.ReadOnly {
		t.Fatal("load", a.v.Status)
	}
	for _, r := range a.v.Rows {
		if r.Name == "图纸" {
			a.act(command{Op: "select", Index: r.ID})
		}
	}
	a.act(command{Op: "sendStation"})
	awaitOpen(t, a)
	if !a.v.ReadOnly || a.v.Dirty || a.v.Failed {
		t.Fatal("changed archive", a.v.Status)
	}
	after, e := os.ReadFile(file)
	must(t, e)
	if !bytes.Equal(before, after) {
		t.Fatal("archive changed")
	}
	s, _ := a.cfg.store(2)
	b, e := os.ReadFile(filepath.Join(s.files, "图纸", "说明.txt"))
	must(t, e)
	if string(b) != "FoldArc" {
		t.Fatal("copy")
	}
	entries, e := s.index()
	must(t, e)
	if len(entries) != 1 {
		t.Fatal("unexpected copy")
	}
	a.act(command{Op: "switchRoot", Index: shelfBase + 2})
	awaitOpen(t, a)
	if a.v.Shelf != 2 || len(a.order) != 1 {
		t.Fatal("switch")
	}
	if a.v.Rows[0].Size != size(int64(len("FoldArc"))) || a.b.total != int64(len("FoldArc")) || a.b.tree.dirs[rootID].bytes != int64(len("FoldArc")) || !strings.Contains(a.v.Estimate, size(int64(len("FoldArc")))) {
		t.Fatal("folder size", a.v.Rows[0].Size, a.v.Estimate, a.b.total)
	}
	a.act(command{Op: "select", Index: a.order[0]})
	if a.localSelectionSize() != int64(len("FoldArc")) {
		t.Fatal("folder selection size")
	}
	a.act(command{Op: "none"})
	a.act(command{Op: "shelfSettings"})
	for _, choice := range []int{0, 1} {
		a.act(command{Op: "shelfClear", Index: 2})
		if a.v.Dialog == nil {
			t.Fatal("clear prompt")
		}
		a.v.Settings = 0 // Native host shows the decision over the browser.
		a.answer(command{Request: a.v.Dialog.ID, Index: choice})
		awaitOpen(t, a)
		if a.v.Settings != 6 || len(a.order) != 1-choice {
			t.Fatal("settings after clear", choice, a.v.Settings, a.v.Status)
		}
	}
}
func TestShelfOtherWindowRevokesHistory(t *testing.T) {
	if !historyAvailable {
		t.Skip("native only")
	}
	a := newShelfTest(t)
	dev := &fakeDevice{seq: 100}
	a.device = dev
	a.act(command{Op: "shelfSettings"})
	a.act(command{Op: "plugin", Index: clipID, Text: "on"})
	a.pluginTick()
	waitView(t, a, func() bool { return !a.plugins.busy })
	cfg := a.cfg
	cfg.Clip.State = installedOff
	must(t, savePreferences(cfg))
	dev.seq++
	a.plugins.next = time.Time{}
	a.pluginTick()
	waitView(t, a, func() bool { return !a.plugins.busy })
	if dev.reads != 0 || a.cfg.enabled(clipID) {
		t.Fatal("stale consent")
	}
	a.cfg.Clip.State = activated
	a.configure("theme", 2)
	clip, _, ok := storedPlugins()
	if !ok || clip.State != installedOff {
		t.Fatal("stale preferences")
	}
}
func TestShelfTamperDetection(t *testing.T) {
	a := newShelfTest(t)
	s, _ := a.cfg.store(1)
	_, e := s.insert(t.Context(), []capture{{Name: "record.txt", Kind: "文本", Data: []byte("original")}}, nil)
	must(t, e)
	list, e := s.index()
	must(t, e)
	must(t, os.WriteFile(filepath.Join(s.files, list[0].Name), []byte("changed"), 0600))
	if _, e = s.readCapture(list[0]); e == nil {
		t.Fatal("restored changed snapshot")
	}
}

func TestShelfNeverExpandsDiskAncestors(t *testing.T) {
	a := newShelfTest(t)
	home := t.TempDir()
	a.explore(home, "", "start")
	awaitOpen(t, a)
	a.disk.rootClosed = true
	a.disk.folder(home).open = false
	a.act(command{Op: "shelfSettings"})
	a.act(command{Op: "plugin", Text: "on", Index: stationID})
	a.openShelf(stationID)
	awaitOpen(t, a)
	s, _ := a.cfg.store(stationID)
	if a.v.Shelf != stationID || a.disk.folders[s.base] != nil || !a.disk.rootClosed || a.disk.last != home || a.disk.folder(home).open {
		t.Fatal("plugin navigation changed disk state", a.disk.last, a.v.Status)
	}
	sub := filepath.Join(s.files, "project", "docs")
	must(t, os.MkdirAll(sub, 0700))
	a.explore(sub, "", "dir")
	awaitOpen(t, a)
	if a.disk.folders[s.base] != nil || !a.disk.folder(s.files).open || !a.disk.folder(filepath.Dir(sub)).open || a.disk.last != home || !a.disk.rootClosed {
		t.Fatal("nested plugin path escaped root")
	}
}
