//go:build !portable

package main

import (
	"context"
	"testing"
	"time"
)

// The scanner can already have posted its last batch when another keystroke
// arrives. The old channel and ID must become unreachable before the timer.
func TestLookupEditCancelsBeforeDebounce(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ch := make(chan searchBatch, 1)
	ch <- searchBatch{hits: []fileMatch{{path: "stale.txt"}}, done: true}
	var f fileFinder
	f.lookupView = lookupView{Active: true, Running: true, Pane: true, Here: true, Pick: 8, Count: 1}
	f.root = "root"
	f.query = "year"
	f.base = 7
	f.next = 8
	f.batches = ch
	f.cancel = cancel
	f.hits = []fileMatch{{path: "old.txt"}}
	f.editingQuery("year")
	if ctx.Err() != nil || f.editing {
		t.Fatal("unchanged input interrupted search")
	}
	f.editingQuery("year2")
	if ctx.Err() == nil || f.Running || f.batches != nil || !f.editing || f.Count != 0 || f.Pick != 0 || f.item(8) != nil {
		t.Fatal("old request still active")
	}
	f.editingQuery("year")
	if !f.editing || f.next != 8 || !f.Here || !f.Pane || f.root != "root" {
		t.Fatal("lost scope or reused ID")
	}
	f.clear()
	if f.editing || f.Active || f.next != 8 {
		t.Fatal("navigation failed to clear pending query")
	}
}

func TestSearchPaneDefersLocalOrder(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	b := &book{file: t.TempDir(), kind: "folder", local: true, flat: true}
	for _, name := range []string{"研发", "年度计划.txt", "other.txt"} {
		must(t, b.add(entry{name: name, dir: name == "研发"}))
	}
	must(t, b.buildTree(t.Context()))
	a.b = b
	a.nav.dir = rootID
	a.v.Screen = "list"
	a.act(command{Op: "search", Text: "ndjh", searchInPane: true})
	if len(a.order) != 0 || a.query != "ndjh" {
		t.Fatalf("recursive search rebuilt hidden rows: %v", a.order)
	}
	var f fileFinder
	f.start(a, false, false)
	defer f.clear()
	if !f.Pane {
		t.Fatal("missing recursive view")
	}
	f.start(a, false, true)
	if f.Pane || f.Count != 1 || len(a.order) != 1 || b.items[a.order[0]].name != "年度计划.txt" {
		t.Fatalf("scope error: %v", a.order)
	}
	a.act(command{Op: "search", Text: "", searchInPane: true})
	if len(a.order) != 3 {
		t.Fatal("clearing search failed to restore folder")
	}
}

func TestLookupHandoffAndCancel(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	a.b = &book{file: t.TempDir(), local: true}
	a.v.Screen, a.query = "list", "year"
	for _, action := range []string{"poll", "edit", "close"} {
		t.Run(action, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			out := make(chan searchBatch, 1)
			accepted := make(chan struct{}, 1)
			f := fileFinder{root: a.b.file, query: a.query, batches: out, accepted: accepted, cancel: cancel}
			f.Active, f.Pane, f.Running = true, true, true
			woken, returned := make(chan struct{}), make(chan bool, 1)
			go func() {
				returned <- deliverSearchBatch(ctx, out, accepted, func() { close(woken) }, searchBatch{seen: 42})
			}()
			select {
			case <-woken:
			case <-ctx.Done():
				t.Fatal("window never notified")
			}
			select {
			case <-returned:
				t.Fatal("enqueue mistaken for delivery")
			default:
			}
			switch action {
			case "poll":
				f.poll(a)
			case "edit":
				f.editingQuery("year2")
			case "close":
				f.clear()
			}
			select {
			case ok := <-returned:
				if ok != (action == "poll") || ok && f.Seen != 42 {
					t.Fatal("incorrect acknowledgement")
				}
			case <-time.After(time.Second):
				t.Fatal("reader did not unblock")
			}
		})
	}
}
