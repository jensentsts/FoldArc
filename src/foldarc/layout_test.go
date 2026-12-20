package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestColumnPreferencesAndTypes(t *testing.T) {
	a := demoBook(t, "a.txt", "b.PNG", "C.png", "d.csv", "folder/item")
	a.act(command{Op: "sort", Text: "type"})
	if a.v.Rows[0].Icon != "dir" || a.v.Rows[1].Type != "CSV" || a.v.Rows[2].Type != "PNG" || a.v.Rows[3].Type != "PNG" || a.v.Rows[4].Type != "TXT" {
		t.Fatal(a.v.Rows)
	}
	a.act(command{Op: "sort", Text: "type"})
	if a.v.Rows[0].Icon != "dir" || a.v.Rows[1].Type != "TXT" {
		t.Fatal("descending order")
	}
	p := defaults()
	if !p.tablePreference("width-n", 285) || !p.tablePreference("moveColumn", 20) || !p.tablePreference("column", 5) || !p.tablePreference("column", 1) || !p.tablePreference("zoom", 230) {
		t.Fatal(p)
	}
	slots := a.columnLayout(1120, p)
	if slots[0].Key != "size" || slots[1].Key != "name" || slots[1].Width != 285 || slots[2].Width != 0 || slots[5].Width == 0 || p.Table.Zoom != 200 {
		t.Fatal(slots)
	}
	for w := 320; w < 1800; w += 21 {
		sum := checkWidth + listGutter
		for i, c := range a.columnLayout(w, p) {
			sum += c.Width
			if i != c.Order {
				t.Fatal("duplicate column key")
			}
		}
		if sum > w {
			t.Fatal(w, sum)
		}
	}
	if p.tablePreference("column", 0) || p.tablePreference("moveColumn", 63) || p.tablePreference("width-x", 90) {
		t.Fatal("invalid column edit")
	}
	if !p.tablePreference("columnsReset", 0) || p.Table.order() != columnIDs || p.Table.Width[0] != 0 || p.visibleColumn(5) {
		t.Fatal("reset failed")
	}
	if !p.tablePreference("mode", 2) {
		t.Fatal("mode")
	}
	a.act(command{Op: "marquee", Request: 3, Index: 0, End: 5, IDs: []int{1, 2}})
	if len(a.selection) != 2 || !a.selection[a.order[1]] || !a.selection[a.order[4]] {
		t.Fatal("icon selection", a.selection)
	}
}
func TestPreviewTurnCacheAndCancel(t *testing.T) {
	a := demoBook(t, "a.pdf", "b.md")
	a.cancelPreview()
	var reads int
	d := &previewData{preview: preview{Serial: a.peek.serial}}
	if !d.usePages(context.Background(), 4, func(ctx context.Context, n int) (*frame, error) { reads++; return &frame{pos: n}, nil }) {
		t.Fatal("first")
	}
	d.source.sheets = []string{"预算", "预算", "交付清单", "汇总"}
	d.SheetName = d.source.sheets[0]
	a.peek.data = d
	a.v.Preview = d.preview
	for _, step := range []int{1, -1, 1} {
		a.act(command{Op: "previewPage", Index: step})
		waitView(t, a, func() bool { return !a.v.Preview.Turning })
	}
	if reads != 2 || a.v.Preview.Page != 2 || a.peek.data.frame.pos != 2 {
		t.Fatal("page cache", reads)
	}
	for _, text := range []string{"4", "1", "3", "2", "0", "5", "bad"} {
		a.act(command{Op: "jumpPreview", Text: text})
		waitView(t, a, func() bool { return !a.v.Preview.Turning })
		want := map[string]int{"1": 1, "2": 2, "3": 3, "4": 4}[text]
		if want == 0 {
			want = 2
		}
		if a.v.Preview.Page != want || a.peek.data.frame.pos != want || a.v.Preview.SheetName != d.source.sheets[want-1] {
			t.Fatalf("jump %q got %d/%d", text, a.v.Preview.Page, a.peek.data.frame.pos)
		}
	}
	a.peek.data.source.next = nil
	done := make(chan struct{})
	a.peek.data.source.read = func(ctx context.Context, n int) (*frame, error) { <-ctx.Done(); close(done); return nil, ctx.Err() }
	a.act(command{Op: "previewPage", Index: 1})
	a.cancelPreview()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("render was not cancelled")
	}
	a.drain()
	if a.peek.data != nil || a.v.Preview.Kind != "" {
		t.Fatal("stale result")
	}
}
func TestDiskDisclosureAndNavigation(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "alpha")
	must(t, os.MkdirAll(filepath.Join(child, "deeper"), 0700))
	must(t, os.Mkdir(filepath.Join(root, "beta"), 0700))
	a := newApp()
	defer a.shutdown()
	a.explore(root, "", "start")
	awaitOpen(t, a)
	node := func(dir string) int {
		for id, p := range a.disk.nodes {
			if p == dir {
				return id
			}
		}
		return 0
	}
	id := node(child)
	if id >= systemRootNode {
		t.Fatal("disclosure not rendered")
	}
	a.act(command{Op: "expand", Index: id})
	waitView(t, a, func() bool { return node(filepath.Join(child, "deeper")) < systemRootNode })
	if a.b.file != root || node(filepath.Join(root, "beta")) == 0 {
		t.Fatal("disclosure changed directory")
	}
	a.act(command{Op: "dir", Index: node(child)})
	awaitOpen(t, a)
	if a.b.file != child || node(filepath.Join(root, "beta")) == 0 {
		t.Fatal("lost sibling")
	}
}
