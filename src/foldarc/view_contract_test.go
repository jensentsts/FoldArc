package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
)

// The file is language-neutral. Entry IDs are the zero-based positions in
// the input snapshot. The backend need not expose the Go data structures.
func TestDirectoryViewContract(t *testing.T) {
	var contract struct {
		Schema  int
		Entries []struct {
			Name      string
			Directory bool
			Bytes     int64
		}
		Views []struct {
			Sort, Search string
			Descending   bool
			IDs          []int
		}
	}
	data, err := os.ReadFile("testdata/directory_views.json")
	must(t, err)
	must(t, json.Unmarshal(data, &contract))
	if contract.Schema != 1 || len(contract.Views) < 2 || len(contract.Entries) == 0 {
		t.Fatal("invalid directory fixture")
	}
	b := &book{kind: "folder", flat: true, local: true}
	for _, e := range contract.Entries {
		must(t, b.add(entry{name: e.Name, dir: e.Directory, size: e.Bytes}))
	}
	must(t, b.buildTree(t.Context()))
	var wg sync.WaitGroup
	for i, v := range contract.Views {
		wg.Go(func() {
			a := newApp()
			a.b = b
			a.initNav()
			a.sortBy, a.descending, a.query = v.Sort, v.Descending, v.Search
			a.orderEntries()
			if !slices.Equal(a.order, v.IDs) {
				t.Errorf("view %d: got %v, want %v", i, a.order, v.IDs)
			}
			if len(a.order) > 0 {
				a.v.Screen = "list"
				a.cfg.HidePreview = true
				a.selectEntries(command{Op: "select", Index: a.order[0]})
				a.reverseOrder()
				if len(a.selection) != 1 || !a.selection[v.IDs[0]] {
					t.Errorf("view %d: selected by position instead of ID", i)
				}
			}
		})
	}
	wg.Wait()
	if !slices.Equal(b.tree.dirs[rootID].children, contract.Views[0].IDs) || !slices.Equal(b.photos, []int{2, 5, 0}) {
		t.Fatal("view mutated the shared listing")
	}
}

func TestSharedHelperBudget(t *testing.T) {
	var pool helperBudget
	const limit = 3
	n := pool.claim(2, limit)
	if n != 2 || pool.claim(6, limit) != 1 || pool.claim(1, limit) != 0 || pool.claim(1, 1) != 0 {
		t.Fatal("work from another view exceeded the shared cap")
	}
	pool.release(3)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			for range 1000 {
				n := pool.claim(2, limit)
				if n < 0 || n > 2 || pool.used.Load() > limit {
					t.Error("spare worker limit exceeded")
					return
				}
				pool.release(n)
			}
		})
	}
	wg.Wait()
	if pool.used.Load() != 0 {
		t.Fatal("helper leak")
	}
}

// Two independent first sorts over the same 100k-entry snapshot. Each
// iteration includes both orders and joining the two callers.
func BenchmarkParallelViews(b *testing.B) {
	const count = 100000
	f := &book{kind: "folder", flat: true, local: true, items: make([]entry, 0, count)}
	for i := range count {
		k := (i * 7919) % count
		if err := f.add(entry{name: fmt.Sprintf("素材 %d.jpg", k), size: int64(k % 193)}); err != nil {
			b.Fatal(err)
		}
	}
	if err := f.buildTree(b.Context()); err != nil {
		b.Fatal(err)
	}
	view := func(key string) *app {
		a := newApp()
		a.b = f
		a.initNav()
		a.sortBy = key
		return a
	}
	l, r := view("size"), view("type")
	b.ReportAllocs()
	for b.Loop() {
		l.nav.cachedOrder, r.nav.cachedOrder = nil, nil
		var wg sync.WaitGroup
		wg.Go(l.orderEntries)
		r.orderEntries()
		wg.Wait()
	}
	if len(l.order) != count || !slices.Equal(r.order, f.photos) || f.items[l.order[count-1]].size != 192 {
		b.Fatal("cross-view order")
	}
}
