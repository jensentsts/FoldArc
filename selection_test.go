package main

import (
	"fmt"
	"testing"
)

func TestSelectionAcrossPages(t *testing.T) {
	a := newApp()
	a.b = &book{file: "test.zip", kind: "zip"}
	for i := 0; i < 123; i++ {
		suffix := ".png"
		if i%2 == 0 {
			suffix = ".txt"
		}
		must(t, a.b.add(entry{name: fmt.Sprintf("files/%03d%s", i, suffix), size: int64(i)}))
	}
	a.list()
	a.act(command{Op: "enter", Index: a.v.Rows[0].ID})
	a.act(command{Op: "select", Index: 2})
	a.act(command{Op: "page", Index: 1})
	a.act(command{Op: "select", Mode: "range", Index: 51})
	if a.v.Selected != 50 || !a.selection[49] {
		t.Fatal("range", a.v.Selected)
	}
	a.act(command{Op: "select", Mode: "toggle", Index: 49})
	if a.selection[49] || a.v.Selected != 49 {
		t.Fatal("toggle")
	}
	a.act(command{Op: "all"})
	if !a.v.AllSelected || a.v.Selected != 123 {
		t.Fatal("all")
	}
	a.act(command{Op: "invert"})
	if a.v.Selected != 0 || a.v.AllSelected {
		t.Fatal("invert")
	}
	a.act(command{Op: "search", Text: "PNG"})
	a.act(command{Op: "all"})
	if a.v.MatchCount != 61 || a.v.Selected != 61 || !a.v.AllSelected || a.selection[2] {
		t.Fatal("filter", a.v)
	}
	a.act(command{Op: "none"})
	a.act(command{Op: "sort", Text: "size"})
	a.act(command{Op: "sort", Text: "size"})
	a.act(command{Op: "select", Index: 121})
	a.act(command{Op: "select", Mode: "range", Index: 113})
	if a.v.Selected != 5 || !a.selection[119] || a.selection[120] {
		t.Fatal("sorted range")
	}
	a.act(command{Op: "marquee", Index: 0, End: 60})
	if a.v.Selected != 60 || !a.selection[121] || a.selection[1] || a.selection[rootID] {
		t.Fatal("marquee lost sorted rows")
	}
	a.act(command{Op: "marquee", Index: 45, End: 61, Mode: "toggle"})
	if a.v.Selected != 46 || !a.selection[1] {
		t.Fatal("marquee toggle across pages")
	}
	a.act(command{Op: "batch", IDs: []int{3, 7, 7, 9, -1, 200}})
	if a.v.Selected != 3 || !a.selection[7] {
		t.Fatal("marquee")
	}
	a.act(command{Op: "batch", Mode: "toggle", IDs: []int{3, 3, 11}})
	if a.v.Selected != 3 || a.selection[3] || !a.selection[11] {
		t.Fatal("toggle marquee")
	}
}

func TestSubfolderSelection(t *testing.T) {
	a := newApp()
	a.b = &book{kind: "zip"}
	for _, e := range []entry{{name: "a/", dir: true}, {name: "a/f/1.txt"}, {name: "aa/2.txt"}, {name: "a/b.txt"}} {
		must(t, a.b.add(e))
	}
	a.list()
	a.act(command{Op: "select", Index: 0})
	ids := a.selectedIDs()
	if len(ids) != 3 || !ids[1] || ids[2] || !ids[3] || len(a.selection) != 1 {
		t.Fatal(ids)
	}
}

func TestCreateFormatsPersist(t *testing.T) {
	t.Setenv("FOLDARC_CONFIG_DIR", t.TempDir())
	for i := range createFormats {
		a := newApp()
		a.configure("format", i)
		b := newApp()
		b.loadPreferences()
		if b.cfg.Format != i || b.v.Failed {
			t.Fatalf("format %d", i)
		}
	}
}
