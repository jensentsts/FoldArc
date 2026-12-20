package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestFileWorkspaceTitle(t *testing.T) {
	for lang, want := range []string{"文件工作台", "File workspace", "ファイルワークスペース"} {
		a := newShelfTest(t)
		a.lang = lang
		a.home()
		workspaceStep(t, a, "archives", 0)
		v := a.present()
		if !v.Vacant || v.Title != want || v.Kind != want || len(v.Crumbs) != 1 || v.Crumbs[0].Name != want || v.Preview.Title != want {
			t.Fatalf("lang %d: title %q, kind %q, path %v, preview %q", lang, v.Title, v.Kind, v.Crumbs, v.Preview.Title)
		}
	}
}

func TestVacantWorkspaceNavigation(t *testing.T) {
	a := newShelfTest(t)
	a.cfg.Station.State = activated
	a.home()
	workspaceStep(t, a, "archives", 0)
	check := func() {
		t.Helper()
		if !a.v.Vacant || a.v.HasArchive || a.v.Options != nil || a.v.CanUp || len(a.tabs) > 0 || a.v.TabID != 0 || a.v.HasUnsaved || len(a.v.Tree) != 1 || a.v.Tree[0].TabID != shelfBase+stationID {
			t.Fatal("unexpected workspace", a.v.Screen, a.v.Tree, a.v.TabID, a.v.Status)
		}
	}
	check()
	workspaceStep(t, a, "switchRoot", shelfBase+stationID)
	if a.v.Shelf != stationID {
		t.Fatal(a.v.Status)
	}
	workspaceStep(t, a, "backDir", 0)
	check()
	workspaceStep(t, a, "forwardDir", 0)
	if a.v.Shelf != stationID {
		t.Fatal(a.v.Status)
	}
	workspaceStep(t, a, "archives", 0)
	check()
	p := workspaceFixture(t, t.TempDir(), "资料.zip", "文档.txt")
	a.dropOnTree([]string{p})
	awaitOpen(t, a)
	if !a.v.HasArchive || !a.v.ReadOnly {
		t.Fatal("single archive")
	}
	workspaceStep(t, a, "closeRoot", a.v.TabID)
	check()
	workspaceStep(t, a, "new", 0)
	if a.v.TabID <= 0 || !a.v.Draft || len(a.tabs) != 1 {
		t.Fatal("new from vacant")
	}
}

func TestTreeDropAndRootOrder(t *testing.T) {
	a := newShelfTest(t)
	a.cfg.Station.State = activated
	a.emptyWorkspace()
	dir := t.TempDir()
	f := filepath.Join(dir, "hello.docx")
	must(t, os.WriteFile(f, []byte("doc"), 0600))
	p := workspaceFixture(t, dir, "样例.zip", "内部/a.txt")
	q := workspaceFixture(t, dir, "第二份.zip", "内部/b.txt")
	a.dropOnTree([]string{dir})
	awaitOpen(t, a)
	folder := a.v.FolderID
	if !a.v.Local || folder == 0 {
		t.Fatal("folder not pinned", a.v.Status)
	}
	a.dropOnTree([]string{p})
	awaitOpen(t, a)
	first := a.v.TabID
	if !a.v.ReadOnly || !a.v.HasArchive || first == 0 {
		t.Fatal("archive not opened")
	}
	groups := [][]string{{p, q}, {f}, {dir, t.TempDir()}, {f, q}}
	for _, files := range groups {
		before := a.revision
		a.dropOnTree(files)
		// Native drops run outside act/drain. Without invalidation the title
		// changes but the bound file list still shows the previous tab.
		if a.revision == before || len(a.v.Rows) != len(files) {
			t.Fatalf("draft drop did not publish %d rows", len(files))
		}
		awaitOpen(t, a)
		if !a.v.Draft || a.v.ReadOnly || len(a.files) != len(files) || a.v.TabID == first {
			t.Fatal("bad draft", files, a.files, a.v.Status)
		}
	}
	last := a.v.TabID
	a.act(command{Op: "moveRoot", Index: last, End: first})
	a.act(command{Op: "moveRoot", Index: folder, End: last})
	a.act(command{Op: "moveRoot", Index: shelfBase + 2, End: first, Mode: "after"})
	workspaceStep(t, a, "switchRoot", first)
	var ids []int
	for _, r := range a.v.Tree {
		if r.TabID != 0 {
			ids = append(ids, r.TabID)
		}
	}
	if len(ids) != len(groups)+3 || !slices.Equal(ids[:4], []int{folder, last, first, shelfBase + 2}) {
		t.Fatal("roots split", ids)
	}
	workspaceStep(t, a, "switchRoot", last)
	if len(a.files) != 2 || !a.v.Draft {
		t.Fatal("draft lost")
	}
}

func TestLockWithoutLosingPendingChanges(t *testing.T) {
	a := demoBook(t, "原件.txt")
	workspaceStep(t, a, "toggleLock", 0)
	a.stagePaste([]pastePart{{name: "新文件.txt", data: []byte("keep")}})
	awaitOpen(t, a)
	workspaceStep(t, a, "toggleLock", 0)
	if d := a.v.Dialog; d == nil || !d.Lock || !d.CanHold || d.Other != "另存为…" {
		t.Fatal("lock actions")
	}
	reply(t, a, 4, "")
	if !a.v.ReadOnly || !a.v.Dirty || a.v.Options != nil {
		t.Fatal("not held")
	}
	workspaceStep(t, a, "toggleLock", 0)
	if a.v.ReadOnly || member(t, a.b, "新文件.txt") != "keep" {
		t.Fatal("lost edits")
	}
}

func TestStationSelectionToDraftAndRename(t *testing.T) {
	a := newShelfTest(t)
	// Verify a renamed physical copy as well as the unchanged original.
	a.cfg.Station.Storage = stationCopy
	a.cfg.Station.State = activated
	a.openShelf(stationID)
	awaitOpen(t, a)
	dir := t.TempDir()
	original := filepath.Join(dir, "one.txt")
	two := filepath.Join(dir, "two.txt")
	must(t, os.WriteFile(original, []byte("one"), 0600))
	must(t, os.WriteFile(two, []byte("two"), 0600))
	a.manualFiles([]string{original, two})
	awaitOpen(t, a)
	for _, r := range a.v.Rows {
		if r.Name == "one.txt" {
			workspaceStep(t, a, "select", r.ID)
		}
	}
	workspaceStep(t, a, "rename", 0)
	reply(t, a, 1, "改名")
	store := a.b.shelf.store
	if len(a.selection) != 1 || a.v.Failed {
		t.Fatal("rename lost selection", a.v.Status)
	}
	for _, p := range []string{original, filepath.Join(store.files, "改名.txt")} {
		data, err := os.ReadFile(p)
		must(t, err)
		if string(data) != "one" {
			t.Fatal("wrong payload")
		}
	}
	workspaceStep(t, a, "all", 0)
	workspaceStep(t, a, "treeDrop", 0)
	if !a.v.Draft || len(a.files) != 2 || under(store.base, a.v.Options.Destination) {
		t.Fatal("bad station draft", a.files, a.v.Status)
	}
}

func TestLegacyScreenshotAndClipboardText(t *testing.T) {
	if !historyAvailable {
		t.Skip("Windows only")
	}
	a := newShelfTest(t)
	a.cfg.Clip = pluginPrefs{State: activated, Objects: true}
	s, err := a.cfg.store(1)
	must(t, err)
	extra := []rawFormat{{Name: "application/x-capturer-status", Data: []byte{1, 2, 3}}}
	_, err = s.insert(context.Background(), []capture{{Kind: "对象", Name: "截图.png", Data: []byte("png"), Extra: extra}}, nil)
	must(t, err)
	txt := "首行   正文\r\n\r\n\t第 2 行 📝" + strings.Repeat("\nend", 140)
	_, err = s.insert(context.Background(), []capture{{Kind: "文本", Name: "片段.txt", Data: []byte(txt)}}, nil)
	must(t, err)
	a.openShelf(1)
	awaitOpen(t, a)
	workspaceStep(t, a, "shelfKind", 4)
	if len(a.order) != 0 {
		t.Fatal("screenshot still listed under objects")
	}
	workspaceStep(t, a, "shelfKind", 2)
	if len(a.order) != 1 || strings.Contains(a.v.Rows[0].Display, "capturer") {
		t.Fatal(a.v.Rows)
	}
	workspaceStep(t, a, "select", a.order[0])
	workspaceStep(t, a, "rename", 0)
	reply(t, a, 1, "试验图")
	records, err := s.index()
	must(t, err)
	if len(records) != 2 || records[0].Name != "试验图.png" || !records[0].Named {
		t.Fatal(a.v.Status)
	}
	item, err := s.readCapture(records[0])
	must(t, err)
	if item.Kind != "图片" || len(item.Extra) != 1 || item.Extra[0].Name != extra[0].Name || !slices.Equal(item.Extra[0].Data, extra[0].Data) {
		t.Fatal("lost data")
	}
	workspaceStep(t, a, "shelfKind", 1)
	if len(a.order) != 1 || !strings.HasPrefix(a.v.Rows[0].Display, "首行 正文") {
		t.Fatal(a.v.Rows)
	}
	workspaceStep(t, a, "select", a.order[0])
	waitView(t, a, func() bool { return a.v.Preview.Kind != "loading" })
	if !a.v.Preview.Selectable || !a.present().TextClip || a.v.Preview.Plain != txt || a.v.Preview.Partial || a.v.Preview.Note != "" {
		t.Fatal("lossy text", a.v.Preview.Note)
	}
	dev := &fakeDevice{}
	a.device = dev
	workspaceStep(t, a, "shelfRestore", 0)
	if string(dev.restored.Data) != txt {
		t.Fatal("incomplete clipboard")
	}
}

func TestStationUpgradeAndRestart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FOLDARC_CONFIG_DIR", home)
	temp := filepath.Join(home, "temp")
	must(t, os.Mkdir(temp, 0700))
	for _, k := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(k, temp)
	}
	if !under(home, os.TempDir()) {
		t.Skip("isolated temp directory unavailable")
	}
	prev := defaults()
	prev.Station = pluginPrefs{State: activated}
	prev.Clip = pluginPrefs{State: activated}
	must(t, savePreferences(prev))
	clip, e := prev.store(clipID)
	must(t, e)
	_, e = clip.insert(context.Background(), []capture{{Name: "历史.txt", Kind: "文本", Data: []byte("history")}}, nil)
	must(t, e)
	prev.TempRoot = tempRoot(os.TempDir())
	legacy, e := prev.store(stationID)
	must(t, e)
	_, e = legacy.insert(context.Background(), []capture{{Name: "中转.txt", Kind: "文本", Data: []byte("snapshot")}}, nil)
	must(t, e)
	a := newApp()
	defer a.shutdown()
	for pass := range 2 {
		a.loadPreferences()
		cur, err := a.cfg.store(stationID)
		must(t, err)
		if cur.base == legacy.base || !under(home, cur.base) {
			t.Fatal("migration not adopted", a.v.Status, cur.base)
		}
		now, err := a.cfg.store(clipID)
		must(t, err)
		if now.base != clip.base {
			t.Fatal("history moved")
		}
		for s, expected := range map[string]string{filepath.Join(cur.files, "中转.txt"): "snapshot", filepath.Join(now.files, "历史.txt"): "history"} {
			data, e := os.ReadFile(s)
			must(t, e)
			if string(data) != expected {
				t.Fatal("missing after upgrade", pass)
			}
		}
		if pass == 0 {
			fresh := filepath.Join(home, "new-temp")
			must(t, os.Mkdir(fresh, 0700))
			for _, k := range []string{"TMPDIR", "TEMP", "TMP"} {
				t.Setenv(k, fresh)
			}
		}
	}
}

func TestDraftAliasSave(t *testing.T) {
	a := newShelfTest(t)
	dir := t.TempDir()
	top := filepath.Join(dir, "项目")
	must(t, os.Mkdir(top, 0700))
	file := filepath.Join(top, "demo.txt")
	must(t, os.WriteFile(file, []byte("original"), 0600))
	a.emptyWorkspace()
	a.dropOnTree([]string{top, file})
	awaitOpen(t, a)
	first := a.v.TabID
	rename := func(id int, s string) {
		t.Helper()
		workspaceStep(t, a, "select", id)
		workspaceStep(t, a, "rename", 0)
		reply(t, a, 1, s)
		if a.v.Failed {
			t.Fatal(a.v.Status)
		}
	}
	rename(0, "资料")
	workspaceStep(t, a, "enter", 0)
	if len(a.order) != 1 {
		t.Fatal("folder", a.v.Rows)
	}
	rename(a.order[0], "测试")
	workspaceStep(t, a, "up", 0)
	workspaceStep(t, a, "new", 0)
	workspaceStep(t, a, "switchRoot", first)
	if a.v.Rows[0].Display != "资料" {
		t.Fatal(a.v.Rows)
	}
	a.v.Options.Destination = filepath.Join(dir, "final.zip")
	workspaceStep(t, a, "save", 0)
	for _, n := range []string{"资料/测试.txt", "demo.txt"} {
		if member(t, a.b, n) != "original" {
			t.Fatal(n)
		}
	}
	b, err := os.ReadFile(file)
	must(t, err)
	if string(b) != "original" {
		t.Fatal("source changed")
	}
}

func TestLocalRenameNoReplace(t *testing.T) {
	a := newShelfTest(t)
	dir := t.TempDir()
	original := filepath.Join(dir, "a.txt")
	target := filepath.Join(dir, "b.txt")
	must(t, os.WriteFile(original, []byte("A"), 0600))
	must(t, os.WriteFile(target, []byte("B"), 0600))
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	var entry entry
	for _, e := range a.b.items {
		if e.name == "a.txt" {
			entry = e
		}
	}
	if err := renameOnDisk(a.cfg, a.b, entry, "b.txt"); err == nil {
		t.Fatal("overwrote a file")
	}
	if err := renameOnDisk(a.cfg, a.b, entry, "../other.txt"); err == nil {
		t.Fatal("escaped directory")
	}
	must(t, renameOnDisk(a.cfg, a.b, entry, "c.txt"))
	for name, data := range map[string]string{"b.txt": "B", "c.txt": "A"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		must(t, err)
		if string(b) != data {
			t.Fatal("replaced", name)
		}
	}
}

func TestManagerCaptionRoundTrip(t *testing.T) {
	a := newShelfTest(t)
	dir := t.TempDir()
	f := filepath.Join(dir, "说明.txt")
	must(t, os.WriteFile(f, []byte("doc"), 0600))
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	a.act(command{Op: "search", Text: "说明"})
	workspaceStep(t, a, "select", a.order[0])
	checkManager := func() {
		t.Helper()
		if !a.v.Local || a.v.inWorkspace() || a.b.file != dir || a.v.Query != "说明" || a.v.Selected != 1 || a.itemKey(a.anchor) != "说明.txt" {
			t.Fatal("lost local list", a.v.Title, a.v.Query, a.v.Selected)
		}
	}
	workspaceStep(t, a, "archives", 0)
	if !a.v.inWorkspace() || !a.v.Vacant {
		t.Fatal("not a vacant workspace")
	}
	workspaceStep(t, a, "manager", 0)
	checkManager()
	workspaceStep(t, a, "backDir", 0)
	if !a.v.Vacant {
		t.Fatal("back skipped workspace")
	}
	workspaceStep(t, a, "forwardDir", 0)
	checkManager()
	workspaceStep(t, a, "archives", 0)
	a.dropOnTree([]string{f})
	awaitOpen(t, a)
	tab := a.v.TabID
	a.v.Options.Destination = filepath.Join(dir, "打包.zip")
	workspaceStep(t, a, "manager", 0)
	checkManager()
	workspaceStep(t, a, "archives", 0)
	if !a.v.Draft || a.v.TabID != tab || len(a.files) != 1 || a.files[0] != f || filepath.Base(a.v.Options.Destination) != "打包.zip" {
		t.Fatal("draft not resumed")
	}
}
func TestManagerCaptionRoots(t *testing.T) {
	a := newShelfTest(t)
	a.cfg.Station.State = activated
	dir := t.TempDir()
	a.explore(dir, "", "start")
	awaitOpen(t, a)
	file := workspaceFixture(t, dir, "项目.zip", "src/item.txt")
	a.open(file, "")
	awaitOpen(t, a)
	enterNamed(t, a, "src")
	tab := a.v.TabID
	workspaceStep(t, a, "manager", 0)
	workspaceStep(t, a, "archives", 0)
	if a.v.TabID != tab || a.v.Address != file+"!/src" {
		t.Fatal("archive location lost", a.v.Address)
	}
	pin := t.TempDir()
	a.dropOnTree([]string{pin})
	awaitOpen(t, a)
	for _, id := range []int{a.v.FolderID, shelfBase + stationID} {
		if id > shelfBase {
			workspaceStep(t, a, "switchRoot", id)
			workspaceStep(t, a, "shelfDays", 7)
			workspaceStep(t, a, "shelfKind", 2)
		}
		if !a.v.inWorkspace() || id == 0 {
			t.Fatal("workspace root mistaken for manager")
		}
		workspaceStep(t, a, "manager", 0)
		if a.b.file != dir || a.v.inWorkspace() {
			t.Fatal("wrong manager location", a.b.file)
		}
		workspaceStep(t, a, "archives", 0)
		if a.v.FolderID != id || !a.v.inWorkspace() {
			t.Fatal("wrong root", a.v.FolderID, id)
		}
	}
	if a.v.ShelfDays != 7 || a.v.ShelfKind != 2 {
		t.Fatal("filters lost")
	}
}
func TestManagerCaptionFallback(t *testing.T) {
	a := newShelfTest(t)
	a.home()
	workspaceStep(t, a, "archives", 0)
	for i := 0; i < 2; i++ {
		if i == 1 {
			dir := t.TempDir()
			a.explore(dir, "", "start")
			awaitOpen(t, a)
			workspaceStep(t, a, "archives", 0)
			must(t, os.Remove(dir))
		}
		workspaceStep(t, a, "manager", 0)
		if !a.v.Local || a.v.inWorkspace() || runtime.GOOS == "windows" && !a.v.Collection {
			t.Fatal("missing manager start", a.v.Title)
		}
		workspaceStep(t, a, "archives", 0)
		if !a.v.Vacant || len(a.tabs) > 0 {
			t.Fatal("unexpected tab")
		}
	}
}
