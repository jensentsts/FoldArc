//go:build !portable

package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestDrivePresentationAndRefresh(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	a.cfg.HideTree = true
	c := driveView{Name: `C:\`, kind: "本地磁盘", label: "资料", total: 100 << 30, free: 10 << 30, fs: "NTFS"}
	d := driveView{Name: `D:\`, kind: "可移动磁盘", total: 20 << 30, free: 25 << 30, fs: "exFAT"}
	z := driveView{Name: `Z:\`, kind: "网络驱动器"}
	a.b = &book{file: pcPath, kind: "folder", local: true, drives: []driveView{c, d, z}}
	a.list()
	v := &a.v
	if !v.Computer || len(v.Drives) != 3 || v.Drives[0].Title != "资料 (C:)" || !v.Drives[0].Low || v.Drives[0].Used != .9 || v.Drives[1].Used != 0 || v.Drives[2].Info != "" || v.Drives[2].Low {
		t.Fatalf("unexpected drives: %+v", v.Drives)
	}
	a.act(command{Op: "pickDrive", Index: 1})
	if v.pickedVolume() != d.Name || len(v.Preview.Lines) != 5 || v.Preview.Lines[1].Right != d.fs || len(a.selection) > 0 {
		t.Fatalf("details: %+v", v.Preview)
	}
	draw := a.present()
	assets := &desktopAssets{}
	assets.decorateLocations(a, &draw, func(key string) string { return "tile:" + key }, map[string]bool{})
	if draw.LocationIcon != "tile:"+pcPath || draw.Preview.FileIcon != "tile:"+d.Name || draw.Drives[1].Thumb != draw.Preview.FileIcon || v.Drives[1].Thumb != "" || v.Preview.FileIcon != "" {
		t.Fatalf("icon handle leaked into the underlying model or failed to reach preview")
	}
	a.applyDevices([]driveView{d, z})
	if v.DrivePicked != 1 || v.pickedVolume() != d.Name || v.Preview.Title != v.Drives[0].Title {
		t.Fatal("drive letter lost when positions changed")
	}
	a.applyDevices([]driveView{c, z})
	if v.DrivePicked != 0 || v.Preview.Title == d.Title || len(v.Preview.Lines) != 2 {
		t.Fatal("removed volume still selected")
	}
	a.applyDevices([]driveView{c, d, z})
	for _, q := range []string{"d:", "EXfat", "可移动"} {
		a.act(command{Op: "search", Text: q})
		if !v.CanUp || len(v.Drives) != 1 || v.Drives[0].ID != 0 || v.Drives[0].Name != d.Name || !strings.Contains(v.Summary, "1") {
			t.Fatalf("search %q: %v %v", q, v.Drives, v.Summary)
		}
	}
	a.act(command{Op: "pickDrive", Index: 0})
	a.act(command{Op: "search", Text: "资料"})
	if v.DrivePicked != 0 || len(v.Drives) != 1 || v.Drives[0].Name != c.Name {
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
			if g.Columns < 1 || g.Tile*g.Columns > w-32 || g.Bar < 1 || g.Icon+g.Bar+30 != g.Tile || g.Icon > g.Height {
				t.Fatalf("bad layout for %d @ %d: %+v", w, zoom, g)
			}
		}
	}
	a := newApp()
	defer a.shutdown()
	a.cfg.HideTree = true
	a.b = &book{file: pcPath, kind: "folder", local: true, drives: []driveView{{Name: `C:\`}, {Name: `D:\`}, {Name: `E:\`}}}
	a.list()
	a.act(command{Op: "pickDrive", Index: 0})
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
