//go:build !portable

package main

import (
	"testing"
	"time"
)

func TestAppearanceCardGlow(t *testing.T) {
	m := &listMouse{a: newApp()}
	g := &m.glow
	g.active = -1
	m.a.v.Settings = 1
	for i := firstChoiceGlow; i < len(glowTargets); i++ {
		if !m.glowVisible(i) {
			t.Fatal("hidden appearance card", i)
		}
		g.follow(i, 31, 24)
		start := g.start
		g.follow(i, 108, 55)
		if g.active != i || g.start != start || g.cx != 31 || g.cy != 24 || g.x != 108 || g.y != 55 {
			t.Fatal("the ripple must stay anchored while the glow follows", i)
		}
		g.dirty = false
		g.follow(i, 108, 55)
		if g.dirty {
			t.Fatal("stationary pointer requested another frame")
		}
	}
	m.a.v.Settings = aboutTab + 1
	m.tickGlow(true, false)
	if g.active != -1 || g.animating() {
		t.Fatal("appearance animation survived navigation")
	}
}

func TestSettingsRailGlow(t *testing.T) {
	var w, h int
	m := &listMouse{ui: func(op string, args ...uintptr) uintptr {
		if op == "draw_bitmap" {
			w, h = int(args[2]), int(args[3])
		}
		return 0
	}}
	g := &m.glow
	for _, dark := range []bool{true, false} {
		g.dark = dark
		g.follow(settingsGlow, 109, 510)
		g.start = time.Now().Add(-time.Second) // after the entry ripple
		g.draw(m, 0, bounds{0, 82, 218, 800})
		if w != 218 || h < 440 {
			t.Fatalf("rail glow clipped: %d x %d", w, h)
		}
		center := g.pixels[(h/2*w+w/2)*4+3]
		outer := g.pixels[((h/2-160)*w+w/2)*4+3]
		if center > 15 || outer == 0 || center <= outer {
			t.Fatalf("dark=%t: center=%d, outer=%d", dark, center, outer)
		}
	}
}

func TestHorizontalAboutGlow(t *testing.T) {
	// The same curve stretches to the logo even when the window changes width.
	for _, span := range []float32{300, 660, 1330} {
		const left = 230
		icon := left + span + 24
		for _, tc := range []struct {
			x    float32
			want float64
		}{
			{-10, 0}, {left, 0}, {left + span/2, .5}, {icon - 24, 1}, {icon, 1}, {icon + 160, 1},
		} {
			if got := aboutGlowStrength(tc.x, left, icon); got != tc.want {
				t.Fatalf("x=%v: got %v want %v", tc.x, got, tc.want)
			}
		}
	}
}

func TestAboutMotionRequiresThreeClicks(t *testing.T) {
	var s aboutMotion
	now := time.Unix(1234, 0)
	click := func(inside bool) {
		s.press(now)
		s.lift(now.Add(40*time.Millisecond), inside)
		now = now.Add(180 * time.Millisecond)
	}
	click(true)
	click(true)
	now = now.Add(time.Second)
	click(true)  // timeout
	click(false) // drag out
	click(true)
	click(true)
	if s.unlocked || s.next != 0 || s.scale(now) != 1 {
		t.Fatal("a partial sequence animated the static logo")
	}
	click(true)
	if !s.unlocked || s.next != 1 || !s.bursts[0].release {
		t.Fatal("third click did not unlock")
	}
	s.press(now)
	if s.scale(now.Add(150*time.Millisecond)) >= 1 || s.bursts[1].release {
		t.Fatal("missing compression or press stars")
	}
	now = now.Add(time.Second)
	s.lift(now, true)
	if s.next != 3 || !s.bursts[2].release || s.scale(now.Add(135*time.Millisecond)) <= 1 || s.scale(now.Add(time.Second)) != 1 {
		t.Fatal("missing release stars or rebound")
	}
	for range 50 {
		click(true)
	}
	if s.down || s.next != 3 {
		t.Fatal("repeated clicks did not reuse burst slots")
	}
}

func TestSelectedRowDrag(t *testing.T) {
	a := demoBook(t, "a.txt", "b.txt", "c.txt")
	a.cfg.HideTree = true
	selected, other, plain := a.v.Rows[0].ID, a.v.Rows[1].ID, a.v.Rows[2].ID
	a.selection = map[int]bool{selected: true, other: true}
	m := listMouse{a: a}
	clip := bounds{10, 20, 800, 500}
	for _, mode := range []int{0, 1, 2, 3} {
		m.geometry = tableGeometry{Mode: mode, Count: 1, Zoom: 100, Slots: a.columnLayout(780, a.cfg)}
		for _, pt := range []struct {
			x     float32
			check bool
		}{{29, true}, {58, false}, {111, false}, {400, false}, {780, false}} {
			g := gesture{id: selected, x: pt.x, y: 71, check: pt.check}
			if !m.canDragRow(&g, clip, pt.x, 115) {
				t.Fatalf("selected item in mode %d at %v started a marquee", mode, pt.x)
			}
		}
	}
	m.geometry = tableGeometry{Mode: 0, Count: 1, Slots: a.columnLayout(780, a.cfg)}
	for _, g := range []gesture{
		{id: plain, x: 780}, {id: plain, x: 29, check: true}, {id: -1, x: 780},
		{id: selected, x: 730, ctrl: true}, {id: other, x: 730, shift: true},
	} {
		if m.canDragRow(&g, clip, 600, 115) {
			t.Fatalf("lost marquee for %+v", g)
		}
	}
	if !m.canDragRow(&gesture{id: plain, x: 74}, clip, 300, 115) {
		t.Fatal("unselected name no longer starts a drag")
	}
	if len(a.selection) != 2 || !a.selection[selected] || !a.selection[other] {
		t.Fatal("drag hit test changed the selection")
	}
}

func TestSelectedRowStartsOneShellDrag(t *testing.T) {
	a := demoBook(t, "one.txt", "two.txt")
	id := a.v.Rows[0].ID
	a.act(command{Op: "all"})
	var queue []command
	m := &listMouse{
		a: a, ui: func(string, ...uintptr) uintptr { return 0 },
		enabled: func() bool { return true },
		enqueue: func(c command) { queue = append(queue, c) },
		gesture: &gesture{id: id, x: 610, y: 73, openOnRelease: true},
	}
	m.move(609, 74)
	if len(queue) != 0 || m.gesture == nil {
		t.Fatal("pointer jitter started a transfer")
	}
	m.move(584, 102)
	m.move(575, 100)
	m.release()
	if m.gesture != nil || len(queue) != 1 || queue[0].Op != "dragFiles" ||
		queue[0].Index != id || queue[0].dragVisit != a.v.Visit || len(a.selection) != 2 {
		t.Fatalf("expected one shell transfer of both files: %+v", queue)
	}
}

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

func TestContextSpacing(t *testing.T) {
	a := demoBook(t, "x", "y", "z")
	m := listMouse{a: a}
	check := func(b bounds, x, y float32, want int) {
		t.Helper()
		if i := m.contextRowAt(x, y, b); i != want {
			t.Fatalf("mode %d gap %d at %.1f,%.1f got %d want %d", m.geometry.Mode, m.geometry.Gap, x, y, i, want)
		}
	}
	for _, mode := range []int{0, 1} {
		a.cfg.Table.Mode = mode
		m.geometry = tableGeometry{Mode: mode, Count: 1, Zoom: 100, Gap: 4, Slots: a.columnLayout(750, a.cfg)}
		b := bounds{10, 10, 748, 43}
		check(b, 25, 15, parentSlot)
		check(b, 112, 42, outsideRows)
		check(b, 112, 43, outsideRows)
		check(b, 600, 51, 0)
		m.geometry.Gap = 0
		check(b, 600, 51, outsideRows)
		check(b, 80, 51, 0)
		check(b, 32, 51, 0)
		if m.rowAt(600, 51, b) != 0 {
			t.Fatal("dense primary click lost full width")
		}
		a.v.Offset = 1
		check(b, 80, 15, 0)
		a.v.Offset = 0
	}
	a.cfg.Table.Mode = 0
	a.cfg.Table.Order = "tnspdr"
	m.geometry = tableGeometry{Mode: 0, Count: 1, Zoom: 100, Slots: a.columnLayout(1000, a.cfg)}
	b := bounds{0, 0, 988, 33}
	check(b, 80, 42, outsideRows)
	check(b, checkWidth+74+5, 42, 0)
	for _, mode := range []int{2, 3} {
		m.geometry = tableGeometry{Count: 3, Tile: 126, Mode: mode, Gap: 6, Zoom: 100, IconSize: 42}
		b := bounds{0, 0, 126, 106}
		check(b, 128, 46, outsideRows)
		check(b, 140, 104, outsideRows)
		check(b, 180, 40, 0)
		m.geometry.Gap = 0
		check(b, 129, 70, outsideRows)
		check(b, 134, 10, 0)
		check(b, 189, 40, 0)
		check(b, 189, 82, 0)
	}
}
