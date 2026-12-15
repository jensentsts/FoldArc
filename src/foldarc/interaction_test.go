package main

import (
	"os"
	"strings"
	"testing"
)

func TestContextMenuSelection(t *testing.T) {
	a := demoBook(t, "画册/封面.png", "画册/手记.md", "目录外.txt")
	folder := a.v.Rows[0].ID
	if a.menuFor(folder) != "foldersMenu" || !a.selection[folder] {
		t.Fatal("folder not targeted")
	}
	a.act(command{Op: "enter", Index: -1})
	if a.v.Dir != folder || len(a.v.Rows) != 2 {
		t.Fatal("open folder from menu", a.v.Rows)
	}
	first, second := a.v.Rows[0], a.v.Rows[1]
	pic, note := first.ID, second.ID
	if first.Name == "手记.md" {
		pic, note = note, pic
	}
	if a.menuFor(pic) != "photosMenu" || a.selectedPaths() != "画册/封面.png" {
		t.Fatal("image menu", a.selectedPaths())
	}
	a.configure("preview", 0)
	if a.menuFor(note) != "filesMenu" || a.selection[pic] || !a.selection[note] {
		t.Fatal("right click outside the selection must replace it")
	}
	a.act(command{Op: "peek"})
	if a.cfg.HidePreview || a.v.Preview.Title != "手记.md" {
		t.Fatal("preview was not restored", a.v.Preview)
	}
	a.act(command{Op: "all"})
	want := "画册/" + first.Name + "\r\n画册/" + second.Name
	if a.menuFor(pic) != "batchMenu" || a.menuFor(note) != "batchMenu" || a.selectedPaths() != want {
		t.Fatalf("right click changed selection, got %q want %q", a.selectedPaths(), want)
	}
	if a.menuFor(-1) != "emptyMenu" || a.v.Selected != 0 || a.selectedPaths() != "" {
		t.Fatal("empty-space menu kept a stale selection")
	}
}

func TestContextMenuCommands(t *testing.T) {
	markup := nativeMarkup("<!--@contextMenus-->")
	if strings.Contains(markup, "<!--@") || !strings.Contains(markup, "<svg ") {
		t.Fatal("missing menu or icon")
	}
	for _, kind := range menuTypes {
		for _, browser := range []bool{false, true} {
			ops := map[string]bool{}
			for _, item := range contextActions(kind, browser) {
				if item.Op == "" {
					continue
				}
				if ops[item.Op] || item.Label == "" || (item.Icon != "" && paths[item.Icon] == "") {
					t.Fatalf("invalid action in %s: %+v", kind, item)
				}
				ops[item.Op] = true
			}
			if ops["chooseEditor"] != (kind == "filesMenu") || ops["chooseViewer"] != (kind == "photosMenu" || kind == "galleryMenu") {
				t.Fatalf("wrong Open With action in %s", kind)
			}
			if kind == "parentMenu" {
				if len(ops) != 1 || !ops["up"] {
					t.Fatal(kind, ops)
				}
				continue
			}
			if kind == "shelfMenu" {
				if !ops["shelfHome"] || !ops["shelfSettings"] || len(ops) != 2 {
					t.Fatal(kind, ops)
				}
				continue
			}
			if kind == "folderRootMenu" {
				if !ops["removeFolderRoot"] || !ops["folderHome"] || !ops["openFolderRoot"] || ops["delete"] || ops["renameRoot"] {
					t.Fatal(kind, ops)
				}
				continue
			}
			if kind == "rootMenu" || kind == "treeMenu" {
				if !ops["new"] || !ops["open"] || ops["renameRoot"] != (kind == "rootMenu") || ops["closeRoot"] != (kind == "rootMenu") {
					t.Fatal(kind, ops)
				}
				continue
			}
			if strings.HasPrefix(kind, "source") {
				if ops["extract"] || ops["delete"] || !ops["all"] || ops["removeSources"] != (kind == "sourcesMenu") {
					t.Fatal(kind, ops)
				}
				continue
			}
			if strings.HasPrefix(kind, "local") {
				if ops["delete"] || ops["extract"] || !ops["systemFolder"] || ops["packSelection"] != (kind != "localEmptyMenu") {
					t.Fatal(kind, ops)
				}
				continue
			}
			if !ops["extract"] || ops["smart"] != (kind != "galleryMenu") || ops["photo"] != (kind == "photosMenu") ||
				ops["copyFiles"] != (kind != "emptyMenu") ||
				ops["copyPaths"] != (kind != "emptyMenu") {
				t.Fatal(kind, browser, ops)
			}
		}
	}
}

func TestSavedPanelWidths(t *testing.T) {
	a := demoBook(t, "画册/封面.png")
	before := a.v.Preview.Serial
	a.configure("treeWidth", 280)
	a.configure("previewWidth", 510)
	if a.v.Preview.Serial != before {
		t.Fatal("resizing should not reload the preview")
	}
	b := newApp()
	defer b.shutdown()
	b.loadPreferences()
	if b.cfg.TreeWidth != 280 || b.cfg.PreviewWidth != 510 {
		t.Fatal("widths not restored", b.cfg)
	}
	for _, tc := range []struct {
		total       int
		moving      string
		left, right int
	}{
		{1360, "", 280, 510},
		{1000, "treeWidth", 168, 510},
		{1000, "previewWidth", 280, 398},
		{880, "", 280, 278},
		{1360, "", 280, 510},
	} {
		if l, r := panelWidths(tc.total, b.cfg, tc.moving); l != tc.left || r != tc.right {
			t.Fatalf("%+v got %d %d", tc, l, r)
		}
	}
	b.configure("tree", 0)
	if l, r := panelWidths(880, b.cfg, ""); l != 0 || r != 510 {
		t.Fatal(l, r)
	}
	b.configure("preview", 0)
	if l, r := panelWidths(880, b.cfg, ""); l != 0 || r != 0 {
		t.Fatal(l, r)
	}
	b.configure("treeWidth", 0)
	b.configure("previewWidth", 0)
	if b.cfg.TreeWidth != 0 || b.cfg.PreviewWidth != 0 {
		t.Fatal("width reset failed")
	}
}

func TestWidePreviewKeepsColumnNames(t *testing.T) {
	long := strings.Repeat("这一列需要自动换行", 14)
	var p preview
	p.plain("|编号|题名|年份|来源|介绍|日期|\n|---|---|---|---|---|---|\n|A|甲|2026|书展|"+long+"|周一|\n||乙|2025||简介|周二|\n\n|左|右|\n|甲|乙|", true)
	if len(p.Lines) != 12 || p.Lines[0].Kind != "record" || p.Lines[4].Text != "介绍   "+long ||
		p.Lines[5].Text != "日期   周一" || p.Lines[6].Kind != "record" || p.Lines[6].Text != "题名   乙" ||
		p.Lines[10].Kind != "head" || p.Lines[11].Right != "乙" {
		t.Fatal(p.Lines)
	}
	var empty preview
	empty.table([]string{"一", "二", "三", "四"}, true)
	if len(empty.Lines) != 1 || !strings.Contains(empty.Lines[0].Text, "四") {
		t.Fatal(empty.Lines)
	}
}
func TestGalleryContextFollowsImage(t *testing.T) {
	a := demoBook(t, "first.png", "second.png", "note.txt")
	if len(a.b.photos) == 0 {
		// Lightweight fixtures only populate the tree.
		a.b.photos = []int{0, 1}
	}
	a.selection = map[int]bool{a.b.photos[0]: true}
	a.pos = 1
	a.v.Screen = "gallery"
	if !a.actionSelection()[a.b.photos[1]] || a.selectedPaths() != "second.png" || a.present().Current.ID != a.b.photos[1] {
		t.Fatal("gallery used an old selection", a.selectedPaths())
	}
	a.v.Screen = "list"
	if a.selectedPaths() != "first.png" {
		t.Fatal("changed list selection")
	}
}
func TestParentIsNavigationOnly(t *testing.T) {
	a := demoBook(t, "dir/one.txt", "dir/two.txt")
	if !a.v.CanUp || !a.v.ArchiveRoot {
		t.Fatal("archive root must lead to the filesystem")
	}
	a.act(command{Op: "dir", Index: a.v.Rows[0].ID})
	a.act(command{Op: "all"})
	if !a.v.CanUp || len(a.selectedIDs()) != 2 || len(a.v.Rows) != 2 || strings.Contains(a.copyText(true), "..") {
		t.Fatal(a.v.Rows, a.selectedPaths())
	}
	a.act(command{Op: "up"})
	if !a.v.CanUp || !a.v.ArchiveRoot || a.v.Selected != 0 || len(a.v.Rows) != 1 {
		t.Fatal("up navigation", a.v.Rows)
	}
}

func TestPanelSortAndSpacing(t *testing.T) {
	a := demoBook(t, "b.txt", "a-long-name.md")
	a.act(command{Op: "sort", Text: "size", Index: 1})
	if a.v.SortKey != "size" || a.v.SortDescending || a.v.Rows[0].Name != "b.txt" {
		t.Fatal(a.v.SortKey, a.v.Rows)
	}
	a.act(command{Op: "sort", Text: "desc", Index: 1})
	a.act(command{Op: "sort", Text: "size", Index: 1})
	if !a.v.SortDescending || a.v.Rows[0].Name != "a-long-name.md" || a.columnLayout(960, a.cfg)[2].Direction != -1 {
		t.Fatal("panel changed direction or lost the header marker")
	}
	a.act(command{Op: "sort", Text: "size"})
	if a.v.SortDescending {
		t.Fatal("header did not toggle")
	}
	for _, key := range []string{"name", "type", "date", "ratio", "packed"} {
		a.act(command{Op: "sort", Index: 1, Text: key})
		if a.v.SortKey != key {
			t.Fatal(key)
		}
	}
	a.act(command{Op: "sort", Index: 1, Text: "origin"})
	if a.v.SortKey != "packed" {
		t.Fatal("invalid draft sort")
	}
	a.configure("spacing", 1)
	a.configure("spacing", 9)
	b := newApp()
	defer b.shutdown()
	b.loadPreferences()
	if !b.cfg.TiledTight {
		t.Fatal("dense spacing not persisted")
	}
	b.configure("spacing", 0)
	if b.cfg.TiledTight {
		t.Fatal("could not switch to gaps")
	}
}

func TestOperationNotice(t *testing.T) {
	a := demoBook(t, "a.txt")
	for _, e := range []struct {
		err  error
		want string
	}{
		{os.ErrPermission, "没有访问权限"}, {os.ErrNotExist, "找不到文件或文件夹"}, {os.ErrExist, "同名文件或文件夹已存在"},
	} {
		err := &os.PathError{Op: "open", Path: "长文件名/临时文件", Err: e.err}
		a.failOperation(err)
		v := a.present()
		if !v.Failed || v.FailureTitle != e.want || v.FailureMessage != err.Path {
			t.Fatal(v.Status)
		}
		a.act(command{Op: "errorDetails"})
		if d := a.v.Dialog; d == nil || d.Detail != err.Error() || !d.Informational {
			t.Fatal(d)
		}
		a.answer(command{Request: a.v.Dialog.ID, Index: 1})
		if a.v.Dialog != nil || a.v.Failed {
			t.Fatal("notice persisted")
		}
	}
	a.status("error", true)
	a.act(command{Op: "dismissError"})
	if a.v.Failed || a.failureDetail != "" || a.v.Dialog != nil || a.v.Status != "就绪" {
		t.Fatal(a.v.Status)
	}
}
