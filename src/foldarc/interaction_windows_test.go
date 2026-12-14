//go:build !portable

package main

import "testing"

func TestMarqueeCrossesParentWithoutSelectingIt(t *testing.T) {
	// Parent occupies [70,100). Its lower edge starts the first real row.
	g := gesture{parent: true, y: 80, top: 70, h: 30}
	for _, tc := range []struct {
		y     float32
		count int
	}{{75, 0}, {96, 0}, {100, 0}, {101, 1}, {130, 1}, {135, 2}, {210, 3}} {
		if lo, hi := g.hits(tc.y, 70, 3, 1, 1); lo != 0 || hi != tc.count {
			t.Fatal(tc, lo, hi)
		}
	}
	// The anchor moves with the content during auto-scroll.
	g.top, g.y = -230, -220
	if lo, hi := g.hits(160, 70, 24, 1, 1); lo != 0 || hi != 12 {
		t.Fatal("lost anchor", lo, hi)
	}
	g.parent, g.y, g.top = false, 170, 70
	if lo, hi := g.hits(75, 70, 3, 1, 1); lo != 0 || hi != 3 {
		t.Fatal(lo, hi)
	}
	if lo, hi := g.hits(75, 70, 20, 3, 1); lo != 0 || hi != 11 {
		t.Fatal("tile range", lo, hi)
	}
}

func TestHitTestUpLinkAndFiles(t *testing.T) {
	a := demoBook(t, "one", "two", "three")
	m := listMouse{a: a, geometry: tableGeometry{Count: 3, Tile: 100, Mode: 2}}
	for _, h := range []float32{76, 100, 144, 220} {
		b := bounds{10, 30, 110, 30 + h}
		for _, tc := range []struct {
			x, y float32
			want int
		}{{40, 31, parentSlot}, {120, 31, 0}, {280, 35, 1}, {40, 31 + h, 2}, {312, 31, outsideRows}, {40, 29, outsideRows}} {
			if got := m.rowAt(tc.x, tc.y, b); got != tc.want {
				t.Fatal(h, tc, got)
			}
		}
		a.v.Offset = 2
		if m.rowAt(40, 31, b) != 0 || a.v.firstSlot() != 3 {
			t.Fatal("scrolled window")
		}
		a.v.Offset = 0
	}
}

func TestLocalIconKeysUseActualItem(t *testing.T) {
	a := demoBook(t, "first.exe", "next.exe", "images/logo.png")
	if k := a.iconKey(row{ID: 0, Name: "first.exe"}); k != "type.exe" {
		t.Fatal("archive member sent to shell", k)
	}
	a.b.local = true
	a.v.Local = true
	a.b.file = "E:\\demo"
	a.b.items[2].name = "images"
	for i, name := range []string{"first.exe", "next.exe", "images"} {
		if k := a.iconKey(row{ID: i, Name: name}); k != a.b.file+"\\"+name {
			t.Fatal("generic icon", name, k)
		}
	}
	a.b.file = "\\\\server\\share"
	if k := a.iconKey(row{ID: 0, Name: "first.exe"}); k != "type.exe" {
		t.Fatal("network path", k)
	}
}

func TestSideButtonsNavigateOnce(t *testing.T) {
	a := demoBook(t, "展览/画册/封面.png")
	a.act(command{Op: "enter", Index: a.v.Rows[0].ID})
	parent := a.v.Dir
	a.act(command{Op: "enter", Index: a.v.Rows[0].ID})
	child := a.v.Dir
	enabled := true
	m := &listMouse{a: a, enabled: func() bool { return enabled }, enqueue: a.act}
	if !m.historyButton(0x20b, 1<<16, 0) || a.v.Dir != child ||
		!m.historyButton(0x20c, 1<<16, 0) || a.v.Dir != parent {
		t.Fatal("incorrect XBUTTON1 navigation")
	}
	if !m.historyButton(0x20d, 2<<16, 0) || a.v.Dir != parent ||
		!m.historyButton(0x20c, 2<<16, 0) || a.v.Dir != child {
		t.Fatal("incorrect XBUTTON2 navigation")
	}
	if !m.historyButton(0x319, 0, 0x8001<<16) || a.v.Dir != parent ||
		!m.historyButton(0x100, 0xa7, 0) || a.v.Dir != child {
		t.Fatal("browser commands")
	}
	m.gesture = &gesture{}
	if m.historyButton(0x20c, 1<<16, 0) {
		t.Fatal("interrupted a drag")
	}
	m.gesture = nil
	enabled = false
	if m.historyButton(0x20c, 1<<16, 0) || a.v.Dir != child {
		t.Fatal("disabled list reacted")
	}
}
func TestSplitterHoverLimits(t *testing.T) {
	r := bounds{212, 114, 213, 694}
	for _, p := range []struct {
		x, y float32
		hit  bool
	}{
		{208, 114, true}, {217, 693.9, true}, {212.5, 420, true},
		{207.99, 400, false}, {217.01, 400, false}, {212, 113.99, false}, {212, 694, false},
	} {
		if r.onSplitter(p.x, p.y) != p.hit {
			t.Fatal("resize cursor and grab area disagree", p)
		}
	}
	if (bounds{212, 114, 212, 694}).onSplitter(212, 151) {
		t.Fatal("hidden grip")
	}
}
