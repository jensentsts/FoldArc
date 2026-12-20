//go:build !portable

package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestDrivePresentationAndRefresh(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	a.cfg.HideTree = true
	c := locationTile{Name: `C:\`, kind: "本地磁盘", label: "资料", total: 100 << 30, free: 10 << 30, fs: "NTFS"}
	d := locationTile{Name: `D:\`, kind: "可移动磁盘", total: 20 << 30, free: 25 << 30, fs: "exFAT"}
	z := locationTile{Name: `Z:\`, kind: "网络驱动器"}
	a.b = &book{file: systemRoot().address, kind: "folder", local: true, drives: []locationTile{c, d, z}}
	a.list()
	v := &a.v
	if !v.Collection || len(v.Locations) != 3 || v.Locations[0].Title != "资料 (C:)" || !v.Locations[0].Low || v.Locations[0].Used != .9 || v.Locations[1].Used != 0 || v.Locations[2].Info != "" || v.Locations[2].Low {
		t.Fatalf("unexpected drives: %+v", v.Locations)
	}
	a.act(command{Op: "pickLocation", Index: 1})
	if v.pickedVolume() != d.Name || len(v.Preview.Lines) != 5 || v.Preview.Lines[1].Right != d.fs || len(a.selection) > 0 {
		t.Fatalf("details: %+v", v.Preview)
	}
	draw := a.present()
	assets := &desktopAssets{}
	assets.decorateLocations(a, &draw, func(key string) string { return "tile:" + key }, map[string]bool{})
	if draw.LocationIcon != "tile:"+systemRoot().address || draw.Preview.FileIcon != "tile:"+d.Name || draw.Locations[1].Thumb != draw.Preview.FileIcon || v.Locations[1].Thumb != "" || v.Preview.FileIcon != "" {
		t.Fatalf("icon handle leaked into the underlying model or failed to reach preview")
	}
	a.applyDevices([]locationTile{d, z})
	if v.LocationPicked != 1 || v.pickedVolume() != d.Name || v.Preview.Title != v.Locations[0].Title {
		t.Fatal("drive letter lost when positions changed")
	}
	a.applyDevices([]locationTile{c, z})
	if v.LocationPicked != 0 || v.Preview.Title == d.Title || len(v.Preview.Lines) != 2 {
		t.Fatal("removed volume still selected")
	}
	a.applyDevices([]locationTile{c, d, z})
	a.act(command{Op: "search", Text: "MPCE", searchInPane: true})
	if len(v.Locations) != 3 || strings.Contains(v.Summary, "匹配") {
		t.Fatal("A pending file search hid mounted devices or counted them as matches")
	}
	for _, q := range []string{"d:", "EXfat", "可移动"} {
		a.act(command{Op: "search", Text: q})
		if !v.CanUp || len(v.Locations) != 1 || v.Locations[0].ID != 0 || v.Locations[0].Name != d.Name || !strings.Contains(v.Summary, "1") {
			t.Fatalf("search %q: %v %v", q, v.Locations, v.Summary)
		}
	}
	a.act(command{Op: "pickLocation", Index: 0})
	a.act(command{Op: "search", Text: "资料"})
	if v.LocationPicked != 0 || len(v.Locations) != 1 || v.Locations[0].Name != c.Name {
		t.Fatal("filter changed identity of selection")
	}
	a.act(command{Op: "search", Text: ""})
	a.lang = 1
	if title := a.driveTitle(z); title != "Network Drive (Z:)" && title != "Network drive (Z:)" {
		t.Fatalf("localized title: %s", title)
	}
	if a.driveTitle(c) != "资料 (C:)" || a.b.drives[0].Title != "" {
		t.Fatal("localization must leave user labels and raw volumes untouched")
	}
}

func TestDriveLayoutAndQuickLook(t *testing.T) {
	for _, zoom := range []int{60, 100, 160, 200} {
		for w := 220; w < 2200; w += 7 {
			g := layoutDrives(w, zoom)
			y := float32(g.Height) / 2
			if !g.onCheck(17, y) || g.onCheck(34, y) || g.onCheck(17, y-16) {
				t.Fatalf("checkbox overlaps artwork: %+v", g)
			}
			if g.Columns < 1 || g.Tile*g.Columns > w-32 || g.Bar < 1 || g.Icon+g.Bar+2*(2+6+8)+18 != g.Tile || g.Icon > g.Height {
				t.Fatalf("bad layout for %d @ %d: %+v", w, zoom, g)
			}
		}
	}
	a := newApp()
	defer a.shutdown()
	a.cfg.HideTree = true
	a.b = &book{file: systemRoot().address, kind: "folder", local: true, drives: []locationTile{{Name: `C:\`}, {Name: `D:\`}, {Name: `E:\`}}}
	a.list()
	a.act(command{Op: "pickLocation", Index: 0})
	var cmd command
	m := &listMouse{a: a, expanded: true, enabled: func() bool { return true }, enqueue: func(c command) { cmd = c }, setField: func(string, any) {}}
	m.beginLook()
	m.shortcut(39, false, false, false)
	if a.v.pickedVolume() != `D:\` {
		t.Fatal("arrow did not change drive")
	}
	m.shortcut(13, false, false, false)
	if cmd.Op != "dir" || cmd.Index != 1 {
		t.Fatal(cmd)
	}
	m.shortcut('C', true, false, false)
	if cmd.Op != "copyDrive" {
		t.Fatal(cmd)
	}
	m.shortcut(27, false, false, false)
	if cmd.Op != "collapsePeek" {
		t.Fatal(cmd)
	}
	a.act(command{Op: "none"})
	if a.v.pickedVolume() != "" {
		t.Fatal("Escape did not clear drive selection")
	}
}

func TestQuickLookFollowsVisibleOrder(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	a.cfg.HideTree = true
	a.b = &book{file: "test.zip", kind: "zip"}
	for i := 400; i >= 0; i-- {
		must(t, a.b.add(entry{name: fmt.Sprintf("Docs-%03d", i), dir: true}))
	}
	a.list()
	a.act(command{Op: "select", Index: a.order[0]})
	var cmd command
	m := &listMouse{a: a, expanded: true, enabled: func() bool { return true }, enqueue: func(c command) { cmd = c }, setField: func(string, any) {}, look: quickLook{visit: a.v.Visit, dir: a.v.Dir, index: 0, count: len(a.order)}}
	m.shortcut(35, false, false, false)
	if !a.selection[a.order[400]] || a.v.Preview.Title != "Docs-400" || a.v.Offset+len(a.v.Rows) <= 400 {
		t.Fatal(m.look, a.v.Offset, a.v.Preview.Title)
	}
	m.shortcut(37, false, false, false)
	if !a.selection[a.order[399]] || a.v.Selected != 1 {
		t.Fatal("did not follow sort order")
	}
	m.typing = true
	if m.shortcut(37, false, false, false) || m.shortcut('C', true, false, false) {
		t.Fatal("stole text selection")
	}
	m.typing = false
	m.shortcut(46, false, false, false)
	if cmd.Op != "" {
		t.Fatal("hidden list accepted delete")
	}
	a.v.Visit++
	m.stepLook(-1)
	if !a.selection[a.order[399]] {
		t.Fatal("stale quick look changed selection")
	}
}

func TestAccentContrast(t *testing.T) {
	if !(uiColor{255, 0, 105, 190}).usable() || (uiColor{255, 255, 220, 10}).usable() || (uiColor{255, 15, 15, 15}).usable() || (uiColor{0, 0, 105, 190}).usable() {
		t.Fatal("accent contrast gate")
	}
	got := systemAccent()
	if len(got) != 7 || got[0] != '#' {
		t.Fatal(got)
	}
	t.Log("Windows accent with white foreground:", got)
}

func TestStableShellSlots(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	a.cfg.HideTree = true
	a.b = &book{file: systemRoot().address, kind: "folder", local: true, drives: []locationTile{{Name: "Q:\\"}}}
	a.list()
	assets := desktopAssets{iconBook: a.b, iconRequest: systemRoot().address + "\x00Q:\\"}
	v := a.present()
	assets.decorate(a, &v)
	if v.LocationIcon != iconPending || v.Locations[0].Thumb != iconPending || v.Preview.FileIcon != iconPending {
		t.Fatal("cold slots exposed the fallback")
	}
	if assets.iconTimeout(time.Now().Add(-time.Second)) || !assets.iconTimeout(time.Now().Add(time.Second)) {
		t.Fatal("incorrect fallback deadline")
	}
	v = a.present()
	assets.decorate(a, &v)
	if v.LocationIcon != "" || v.Locations[0].Thumb != "" {
		t.Fatal("slow provider should show fallback")
	}
	assets.storeIcons(map[string]shellTile{systemRoot().address: {tileImage: tileImage{data: pendingPixels}}, "Q:\\": {tileImage: tileImage{data: pendingPixels}}}, nil)
	v = a.present()
	assets.decorate(a, &v)
	if v.LocationIcon == "" || v.Locations[0].Thumb == "" || v.Preview.FileIcon != v.LocationIcon || a.v.Locations[0].Thumb != "" {
		t.Fatal("icon result not projected")
	}
	key := v.Locations[0].Thumb
	assets.storeIcons(map[string]shellTile{"Q:\\": {}}, map[string]bool{"Q:\\": true})
	if assets.icons["Q:\\"].key != key {
		t.Fatal("failed refresh discarded cached art")
	}
}

func TestShellViewportKeepsCommonClasses(t *testing.T) {
	assets := desktopAssets{icons: map[string]shellTile{}}
	for _, key := range []string{"type.txt", "type.unknown", folderClass} {
		assets.icons[key] = shellTile{tileImage: tileImage{key: key}}
	}
	for i := 0; i < 381; i++ {
		assets.icons[fmt.Sprintf("file%d", i)] = shellTile{}
	}
	assets.storeIcons(map[string]shellTile{"new-file": {}}, map[string]bool{"new-file": true})
	if len(assets.icons) != 3 || assets.nativeSlot(iconPending, "new.txt", false) != "type.txt" ||
		assets.nativeSlot(iconPending, "my-folder", true) != folderClass ||
		assets.nativeSlot(iconPending, "x.unknown", false) != iconPending {
		t.Fatal("viewport cleanup lost native classes or kept arbitrary extensions")
	}
}

func TestSearchKeepsMatchedAncestor(t *testing.T) {
	plan := compileSearch("path:年度计划")
	short := lookupParent("E:\\😀资料归档\\年度计划\\very-long-subdirectory\\documents\\project\\archive\\file.txt", plan)
	if !strings.Contains(short, "年度计划") || len(plan.matchRanges(short, true)) != 2 {
		t.Fatal(short)
	}
}

func TestLocationCommandsUseProviderCapabilities(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	a.cfg.HideTree = true
	a.b = &book{file: systemRoot().address, kind: "folder", local: true}
	a.list()
	commands := a.browserCommands()
	for _, op := range []string{"newMenu", "newFolder", "paste", "viewMenu", "deleteLocal", "contextNew", "packSelection", "invert"} {
		if commands.allows(op) {
			t.Fatalf("action %s accepted for a location collection", op)
		}
	}
	if !commands.allows("copyAddress") || !commands.allows("paneSplit") || !commands.allows("copyDrive") {
		t.Fatal("navigation must stay enabled")
	}
	for _, path := range []string{systemRoot().address, recyclePath, "", "tmp"} {
		if describeLocation(path).acceptsFiles() {
			t.Fatal(path)
		}
	}
	if !describeLocation(systemRoot().address).transferable() || describeLocation(recyclePath).transferable() {
		t.Fatal("tab destination policy")
	}
	a.b.file = t.TempDir()
	if !a.browserCommands().allows("newFolder") || !describeLocation(a.b.file).acceptsFiles() {
		t.Fatal("local folder unavailable")
	}
}

func TestShellRootResolution(t *testing.T) {
	old := resolveShellAddress
	defer func() { resolveShellAddress = old }()
	resolveShellAddress = func(string) (int, string) { return 2, "" }
	dest, ok := resolveLocation("localized shell alias")
	if !ok || dest != systemRoot() {
		t.Fatal(dest)
	}
	resolveShellAddress = func(string) (int, string) { return 3, "" }
	if _, ok := resolveLocation("bad provider"); ok {
		t.Fatal("empty provider target accepted")
	}
}
