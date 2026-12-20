//go:build !portable

package main

import "testing"

func TestManagerPaneDropGeometry(t *testing.T) {
	// Compare relative distances, not pixels, even in a very wide pane.
	area := bounds{200, 100, 1000, 300}
	for _, tc := range []struct {
		x, y float32
		side string
		half bounds
	}{
		{280, 200, "left", bounds{200, 100, 600, 300}},
		{900, 200, "right", bounds{600, 100, 1000, 300}},
		{380, 110, "top", bounds{200, 100, 1000, 200}},
		{820, 290, "bottom", bounds{200, 200, 1000, 300}},
		{615, 203, "", bounds{}},
		{160, 205, "", bounds{}},
		{1000, 205, "", bounds{}},
		{600, 92, "", bounds{}},
	} {
		side, half := dockAt(area, tc.x, tc.y)
		if side != tc.side || half != tc.half {
			t.Errorf("dock at (%v,%v): got %q %v, want %q %v", tc.x, tc.y, side, half, tc.side, tc.half)
		}
	}
}

func TestManagerPaneRegroupOnlyParticipants(t *testing.T) {
	var deck managerPanes
	for i := 0; i < 6; i++ {
		deck.add(location{})
	}
	a, b, c, d, e, f := deck.tabs[0], deck.tabs[1], deck.tabs[2], deck.tabs[3], deck.tabs[4], deck.tabs[5]
	deck.bind(a, b, "left")
	deck.bind(c, d, "left")
	deck.bind(e, f, "top")
	deck.bind(d, b, "bottom")
	if len(deck.groups) != 2 || deck.pair(a).first != nil || deck.pair(c).first != nil ||
		deck.pair(b) != (panePair{b, d, true, 500}) || deck.pair(e) != (panePair{e, f, true, 500}) {
		t.Fatal("drag should release old peers without changing the unrelated pair")
	}
	for i, tab := range []*managerTab{a, b, d, c, e, f} {
		if deck.tabs[i] != tab {
			t.Fatal("tab order must keep both groups adjacent")
		}
	}
}
