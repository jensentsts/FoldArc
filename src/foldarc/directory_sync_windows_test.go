//go:build !portable

package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestLiveDirectorySyncAcrossViews(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("pick.txt", "keep")
	write("z.txt", "z")
	type window struct {
		a *app
		d directorySync
	}
	windows := []window{{a: newApp()}, {a: newApp()}}
	for i := range windows {
		w := &windows[i]
		a := w.a
		defer a.shutdown()
		defer w.d.close()
		a.cfg.HidePreview = true
		a.explore(dir, "", "start")
		waitView(t, a, func() bool { return a.v.Local && !a.v.Busy })
		w.d.follow(a.b)
		a.act(command{Op: "select", Index: a.order[0]})
	}
	active := windows[0].a
	active.act(command{Op: "sort", Text: "size"})
	active.act(command{Op: "search", Text: ".txt"})
	for _, id := range active.order {
		if active.b.items[id].name == "pick.txt" {
			active.act(command{Op: "select", Index: id})
		}
	}
	before := len(active.history.past)
	syncViews := func(check func(*app) bool) {
		t.Helper()
		end := time.Now().Add(4 * time.Second)
		for time.Now().Before(end) {
			ready := true
			for i := range windows {
				w := &windows[i]
				if r, ok := w.d.poll(w.a, time.Now(), true); ok {
					r.install(w.a, 0)
				}
				if !check(w.a) {
					ready = false
				}
			}
			if ready {
				return
			}
			time.Sleep(8 * time.Millisecond)
		}
		t.Fatalf("directory snapshots diverged: %v / %v", windows[0].a.v.Rows, windows[1].a.v.Rows)
	}
	write("a.txt", "a")
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	syncViews(func(a *app) bool { return len(a.b.items) == 4 && slices.Contains(a.disk.folder(dir).children, "sub") })
	if active.query != ".txt" || active.sortBy != "size" || len(active.order) != 3 || len(active.history.past) != before {
		t.Fatal("history, filter or order changed")
	}
	for _, w := range windows {
		a := w.a
		if len(a.selection) != 1 || a.anchor < 0 || a.itemKey(a.anchor) != "pick.txt" {
			t.Fatal("selection moved to another file")
		}
	}
	if err := os.Rename(filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")); err != nil {
		t.Fatal(err)
	}
	write("z.txt", "changed")
	syncViews(func(a *app) bool {
		return slices.ContainsFunc(a.b.items, func(e entry) bool { return e.name == "b.txt" }) && slices.ContainsFunc(a.b.items, func(e entry) bool { return e.name == "z.txt" && e.size == 7 })
	})
	if err := os.Remove(filepath.Join(dir, "pick.txt")); err != nil {
		t.Fatal(err)
	}
	syncViews(func(a *app) bool { return len(a.b.items) == 3 && len(a.selection) == 0 && a.anchor == -1 })
}

func TestDirectoryChangeCoalescingAndNavigation(t *testing.T) {
	d := directorySync{}
	now := time.Now()
	for i := range 16 {
		d.changed(now.Add(time.Duration(i) * 35 * time.Millisecond))
	}
	if delay := d.due.Sub(now); delay != 450*time.Millisecond {
		t.Fatal(delay)
	}
	a := newApp()
	defer a.shutdown()
	b := &book{local: true, file: t.TempDir()}
	a.b = b
	d.follow(b)
	defer d.close()
	old := d.ctx
	d.dirty <- struct{}{}
	d.poll(a, now, false)
	if d.result != nil || d.due.IsZero() {
		t.Fatal("pending gesture discarded notification")
	}
	d.result = make(chan directorySnapshot, 1)
	d.result <- directorySnapshot{from: b, next: &book{}}
	d.follow(&book{local: true, file: t.TempDir()})
	if old.Err() != context.Canceled || d.result != nil || !d.due.IsZero() {
		t.Fatal("result escaped old visit")
	}
	d.follow(&book{local: true, file: systemRoot().address})
	if d.dir != "" {
		t.Fatal("virtual path must not be watched")
	}
}

func TestResizePublishesOnlyChangedCellWidths(t *testing.T) {
	var keys []string
	m := listMouse{setField: func(k string, _ any) { keys = append(keys, k) }}
	g := tableGeometry{Width: 620, Height: 29}
	g.Slots[0] = columnSlot{Key: "name", Width: 313}
	next := g
	next.Width += 12
	next.Slots[0].Width += 12
	m.publishTable(g, next)
	if !slices.Equal(keys, []string{"cellWidth0", "gridLayout"}) {
		t.Fatal(keys)
	}
	keys = nil
	next.Slots[0].Key = "date"
	next.Slots[0].Width = g.Slots[0].Width
	m.publishTable(g, next)
	if !slices.Equal(keys, []string{"cellLayout", "gridLayout"}) {
		t.Fatal(keys)
	}
}
