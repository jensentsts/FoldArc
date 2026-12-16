//go:build !portable

package main

import (
	"slices"
	"testing"
)

func TestRepeatedRegionPublishesOnlyChanges(t *testing.T) {
	var r repeatedRegion[row]
	input := []row{{ID: 9, Name: "one"}, {ID: 14, Name: "two"}}
	var shown []row
	full, patches := 0, 0
	reject := false
	sink := regionSink{
		set: func(name string, v any) {
			if name != "files" {
				t.Fatal(name)
			}
			full++
			shown = slices.Clone(v.([]row))
		},
		patch: func(name string, v any) bool {
			if name != "files" {
				t.Fatal(name)
			}
			patches++
			if reject {
				return false
			}
			update := v.([]*row)
			next := make([]row, len(update))
			for i, p := range update {
				if p == nil {
					next[i] = shown[i]
				} else {
					next[i] = *p
				}
				if (i < len(shown) && input[i] == shown[i]) != (p == nil) {
					t.Fatal("bad patch", i)
				}
			}
			shown = next
			return true
		},
	}
	publish := func() {
		if !r.publish("files", input, sink) || !slices.Equal(shown, input) {
			t.Fatalf("wrong snapshot %#v", shown)
		}
	}
	publish()
	if n := testing.AllocsPerRun(200, func() {
		if r.publish("files", input, sink) {
			t.Fatal("unchanged viewport republished")
		}
	}); n != 0 {
		t.Fatal("idle allocations", n)
	}
	input[1].Mark = "✓"
	publish()
	input = append(input, row{ID: 7})
	publish()
	input = input[:1]
	publish()
	for _, s := range r.previous[:cap(r.previous)][1:] {
		if s != (row{}) {
			t.Fatal("trim retained a stale slot")
		}
	}
	reject = true
	input = append(input, row{ID: 8})
	publish()
	if patches != 4 || full != 2 {
		t.Fatal("incomplete fallback", patches, full)
	}
	sink.patch = nil
	input[0].Name = "changed"
	publish()
	input = nil
	publish()
	if full != 4 || r.previous != nil || shown == nil {
		t.Fatal("expected empty array, never null")
	}
}

func TestFileWindowDoesNotKeepFileData(t *testing.T) {
	var w fileWindow
	full := make([]row, pageSize+15)
	for i := range full {
		full[i] = row{ID: i, Name: "private", Thumb: "thumb", Mark: "✓"}
	}
	sink := regionSink{set: func(string, any) {}}
	w.publish("files", w.project(full, true), sink)
	for _, size := range []int{5, 0, 2, 1} {
		rows := w.project(full[:size], true)
		if len(rows) != pageSize || !slices.Equal(rows[:size], full[:size]) {
			t.Fatal("changed real rows")
		}
		for i, r := range rows[size:] {
			if r.ID >= -2 || r != (row{ID: r.ID}) {
				t.Fatal("old data exposed in blank slot", size+i)
			}
		}
		w.publish("files", rows, sink)
	}
	w.publish("files", w.project(nil, false), sink)
	if w.blank != nil || w.previous != nil {
		t.Fatal("kept slots off the file page")
	}
}

func BenchmarkStableViewport(b *testing.B) {
	var r repeatedRegion[row]
	rows := make([]row, pageSize)
	for i := range rows {
		rows[i] = row{ID: i, Name: "file", Type: "PNG", Date: "2026-01-01"}
	}
	sink := regionSink{set: func(string, any) {}}
	r.publish("rows", rows, sink)
	for b.Loop() {
		r.publish("rows", rows, sink)
	}
}
