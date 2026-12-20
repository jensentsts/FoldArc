//go:build !portable

package main

import (
	"testing"
	"time"
)

func TestCaptionDragHysteresis(t *testing.T) {
	var d captionDrag
	r := bounds{858, 0, 904, 36}
	start := time.Unix(42, 0)
	// The outer area holds an existing hover but cannot start one.
	d.point(907, 18, "archives", r, start)
	if d.op != "" {
		t.Fatal("approach armed outside button")
	}
	d.point(881, 18, "archives", r, start)
	d.point(720, 72, "archives", r, start.Add(90*time.Millisecond))
	if d.fire(start.Add(time.Second)) != "" {
		t.Fatal("brief pass triggered")
	}

	start = start.Add(2 * time.Second)
	d.point(881, 18, "archives", r, start)
	d.point(907, 18, "archives", r, start.Add(85*time.Millisecond))
	if d.fire(start.Add(captionDwell-time.Millisecond)) != "" {
		t.Fatal("early switch")
	}
	if got := d.fire(start.Add(captionDwell)); got != "archives" {
		t.Fatalf("stationary hover: %q", got)
	}

	// Replacing the button under the cursor must not reverse the switch.
	for _, p := range [][2]float32{{881, 18}, {850, 18}, {902, 43}, {910, 1}, {881, 18}} {
		d.point(p[0], p[1], "manager", r, start.Add(time.Second))
		if d.op != "archives" || d.fire(start.Add(3*time.Second)) != "" {
			t.Fatal("hover bounced", p)
		}
	}
	d.point(915, 18, "manager", r, start.Add(4*time.Second))
	if d.op != "" {
		t.Fatal("drag remained latched outside outer area")
	}
	start = start.Add(5 * time.Second)
	d.point(880, 17, "manager", r, start)
	if d.fire(start.Add(captionDwell)) != "manager" {
		t.Fatal("reverse did not fire after re-entry")
	}
}

func TestCaptionDragDestination(t *testing.T) {
	dir := t.TempDir()
	b := &book{file: dir, local: true}
	local := &view{Screen: "list", Local: true}
	workbench := &view{Screen: "list"}
	d := captionDrag{op: "archives", due: time.Unix(42, 0)}
	reject := func(v *view, b *book) {
		t.Helper()
		if dest, ok := d.destination(v, b); ok || dest != "" {
			t.Fatalf("unexpected destination %q", dest)
		}
	}
	reject(local, b)
	reject(workbench, b)
	d.fire(d.due)
	reject(local, b)
	if dest, ok := d.destination(workbench, nil); !ok || dest != "" {
		t.Fatal("expected a workspace root drop")
	}
	d.op = "manager"
	reject(workbench, b)
	reject(&view{Screen: "list", Local: true, FolderID: 1}, b)
	reject(&view{Screen: "list", Local: true, Opening: true}, b)
	reject(local, nil)
	for _, p := range []string{"", systemRoot().address, recyclePath} {
		reject(local, &book{file: p, local: true})
	}
	if dest, ok := d.destination(local, b); !ok || dest != dir {
		t.Fatal("expected the restored directory")
	}
}

func TestDragCardTracksPointer(t *testing.T) {
	for _, pt := range [][2]float32{{0, 0}, {390, 305}, {564, 458}, {94, 175}, {1179, 725}} {
		x, y := pt[0], pt[1]
		r := dragCardBounds(x, y, 1180, 726)
		if r.l < 0 || r.t < 0 || r.r > 1180 || r.b > 726 || r.r-r.l != 216 || r.b-r.t != 54 ||
			(r.l-x != 16 && x-r.r != 16) || (r.t-y != 18 && y-r.b != 18) {
			t.Fatalf("cursor %v, drag card %+v", pt, r)
		}
	}
}
