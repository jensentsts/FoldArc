//go:build !portable

package main

import "testing"

func TestMarqueeCrossesParentWithoutSelectingIt(t *testing.T) {
	g := gesture{parent: true, y: 80, top: 100, h: 30}
	for _, tc := range []struct {
		y     float32
		count int
	}{{75, 0}, {96, 0}, {100, 0}, {101, 1}, {130, 1}, {135, 2}, {210, 3}} {
		if lo, hi := g.hits(tc.y, 100, 3); lo != 0 || hi != tc.count {
			t.Fatal(tc, lo, hi)
		}
	}
	// The initial top visible file stays in the range after auto-scroll.
	g.top, g.origin = -200, 60
	if lo, hi := g.hits(160, 100, 24); lo != 2 || hi != 12 {
		t.Fatal("lost anchor", lo, hi)
	}
	g.parent, g.y, g.top = false, 170, 100
	if lo, hi := g.hits(75, 100, 3); lo != 0 || hi != 3 {
		t.Fatal(lo, hi)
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
