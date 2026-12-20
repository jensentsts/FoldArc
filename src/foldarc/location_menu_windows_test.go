//go:build !portable

package main

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestDriveMenuHitTargets(t *testing.T) {
	for _, w := range []int{315, 550, 850, 1500} {
		for _, zoom := range []int{70, 100, 155} {
			g := layoutDrives(w, zoom)
			first := bounds{120, -15, 120 + float32(g.Tile), float32(g.Height) - 15}
			if g.indexAt(first, 119, 5, 6) != -1 || g.indexAt(first, 121, -16, 6) != -1 || g.indexAt(first, first.l+float32(g.Columns*g.Tile), 20, 6) != -1 {
				t.Fatal("background matched a drive", g)
			}
			for i := 0; i < 7; i++ {
				x := first.l + float32(i%g.Columns*g.Tile) + 1
				y := first.t + float32(i/g.Columns*g.Height) + 1
				want := i
				if i == 6 {
					want = -1
				}
				if got := g.indexAt(first, x, y, 6); got != want {
					t.Fatalf("expected %d, got %d in %+v", want, got, g)
				}
			}
		}
	}
}

func TestNativeContextTargets(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	a.cfg.HideTree = true
	a.b = &book{file: systemRoot().address, kind: "folder", local: true, drives: []locationTile{{Name: `D:\`}}}
	a.list()
	var c command
	m := &listMouse{a: a, enabled: func() bool { return true }, enqueue: func(x command) { c = x }}
	a.act(command{Op: "pickLocation", Index: 0})
	a.disk.nodes = map[int]string{-77: `E:\`}
	if m.treeMenuFor(&nodeView{ID: -77}) != "driveMenu" || m.menuPath != `E:\` || a.shellPaths()[0] != `D:\` {
		t.Fatal("right-click on a different branch changed the list target")
	}
	if m.treeMenuFor(nil) != "treeMenu" || m.menuPath != "" {
		t.Fatal("blank tree inherited a drive")
	}
	if m.treeMenuFor(&nodeView{ID: systemRootNode}) != "rootLocationMenu" || m.menuPath != systemRoot().address {
		t.Fatal("computer root target")
	}
	if !m.shortcut(13, false, false, true) || c.Op != "properties" {
		t.Fatal(c)
	}
	m.typing = true
	if m.shortcut(13, false, false, true) {
		t.Fatal("text input lost Alt+Enter")
	}
	for _, kind := range desktopMenuTypes {
		ops := map[string]bool{}
		for _, item := range contextActions(kind, false) {
			if item.Op == "" {
				continue
			}
			if ops[item.Op] || item.Label == "" || item.Icon != "" && paths[item.Icon] == "" {
				t.Fatalf("%s invalid menu action %+v", kind, item)
			}
			ops[item.Op] = true
		}
		if kind == "driveMenu" && (!ops["openTarget"] || !ops["targetProps"] || !ops["targetShell"] || ops["up"] || ops["all"] || ops["paste"] || ops["addFiles"]) {
			t.Fatal(kind, ops)
		}
		if kind == "rootBackgroundMenu" && (!ops["refreshDir"] || ops["targetShell"] || ops["copyTarget"] || ops["up"] || ops["paste"]) {
			t.Fatal(kind, ops)
		}
	}
}

func TestLocalShellSelection(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	a.cfg.HideTree = true
	a.b = &book{file: t.TempDir(), kind: "folder", local: true}
	for _, name := range []string{"one.txt", "two.txt", "three.zip", "dir"} {
		must(t, a.b.add(entry{name: name, dir: name == "dir"}))
	}
	a.list()
	m := listMouse{a: a}
	a.selection = map[int]bool{0: true, 1: true}
	items := a.shellPaths()
	if len(items) != 2 || !sameParent(items) || filepath.Dir(items[0]) != a.b.file || m.desktopMenu("localManyMenu") != "mixedFilesMenu" {
		t.Fatal(items)
	}
	a.selection[2] = true
	if m.desktopMenu("localManyMenu") != "localManyMenu" {
		t.Fatal("archive action lost")
	}
	a.selection = map[int]bool{3: true}
	if m.desktopMenu("localMenu") != "diskFolderMenu" || m.menuPath != filepath.Join(a.b.file, "dir") {
		t.Fatal(m.menuPath)
	}
	a.b.items[3].name = `..\other`
	if a.shellPaths() != nil {
		t.Fatal("allowed foreign selection")
	}
}

func TestVirtualPropertiesNeverLaunchShell(t *testing.T) {
	a := demoBook(t, "test.txt", "dir/item.txt")
	var id int
	for i, e := range a.b.items {
		if e.name == "test.txt" {
			id = i
		}
	}
	a.act(command{Op: "select", Index: id})
	if a.shellPaths() != nil {
		t.Fatal("virtual item reached system Shell")
	}
	m := listMouse{a: a}
	m.locationAction("properties")
	d := a.v.Dialog
	if d == nil || d.Detail != "test.txt" || d.Title != "属性" {
		t.Fatal(d)
	}
	fields := map[string]string{}
	for _, field := range d.Fields {
		fields[field.Text] = field.Right
	}
	if fields["包内位置"] != "test.txt" || fields["压缩包"] != propertyPath(a.b.file) || fields["CRC32"] != fmt.Sprintf("%08X", a.b.rawZIP.File[id].CRC32) {
		t.Fatal(fields)
	}
	a.act(command{Op: "answer", Request: d.ID, Index: 1})
	if a.v.Dialog != nil || a.v.Selected != 1 {
		t.Fatal("properties changed selection")
	}
	for _, node := range a.v.Tree {
		if node.Name != "dir" {
			continue
		}
		if m.treeMenuFor(&node) != "memberMenu" {
			t.Fatal("virtual folder treated as background")
		}
		m.locationAction("memberProps")
		if a.v.Dialog == nil || a.v.Dialog.Detail != "dir" || !a.selection[id] {
			t.Fatal("tree properties navigated away from the selected file")
		}
		return
	}
	t.Fatal("folder missing from tree")
}
