package main

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

// Exercise the user-facing read + index + first order. Do not include the
// cost of creating thousands of fixtures in the timing.
func BenchmarkOpenFolder(b *testing.B) {
	const n = 2048
	dir := b.TempDir()
	for i, k := range rand.New(rand.NewPCG(121, 345)).Perm(n) {
		p := filepath.Join(dir, fmt.Sprintf("项目 %03d - Album %05d", k%73, k))
		var err error
		if i%8 == 0 {
			err = os.Mkdir(p, 0700)
		} else {
			err = os.WriteFile(p+".jpg", nil, 0600)
		}
		if err != nil {
			b.Fatal(err)
		}
	}
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		files, err := readDirectory(ctx, dir)
		if err != nil {
			b.Fatal(err)
		}
		if err = files.buildTree(ctx); err != nil {
			b.Fatal(err)
		}
		a := app{b: files}
		a.initNav()
		a.orderEntries()
		if len(a.order) != n || len(files.photos) != n-n/8 || !files.items[a.order[0]].dir {
			b.Fatal("missing entries")
		}
		files.Close()
	}
}

func BenchmarkWideFolder(b *testing.B) {
	const count = 100000
	files := &book{kind: "folder", file: "test", local: true, items: make([]entry, 0, count)}
	for _, k := range rand.New(rand.NewPCG(121, 345)).Perm(count) {
		if err := files.add(entry{name: fmt.Sprintf("sample-%06d.%s", k, []string{"Txt", "pdf", "ZIP"}[k%3]), size: int64(k % 389)}); err != nil {
			b.Fatal(err)
		}
	}
	a := newApp()
	a.cfg.HidePreview = true
	a.b = files
	a.list()
	if len(a.order) != count {
		b.Fatal("missing entries")
	}
	b.Run("SortType", func(b *testing.B) {
		a.setSort("type", true)
		for b.Loop() {
			a.setSort("type", false)
		}
	})
	b.Run("FirstNameSort", func(b *testing.B) {
		a.sortBy, a.descending = "name", false
		for b.Loop() {
			a.nav.cachedOrder = nil
			a.orderEntries()
		}
	})
	b.Run("SelectAfterAll", func(b *testing.B) {
		a.selectEntries(command{Op: "all"})
		for b.Loop() {
			a.selectEntries(command{Op: "select", Index: a.order[count-1]})
		}
	})
	b.Run("AllNone", func(b *testing.B) {
		for b.Loop() {
			a.selectEntries(command{Op: "all"})
			a.selectEntries(command{Op: "none"})
		}
	})
}

func BenchmarkSparseMembers(b *testing.B) {
	const count = 100000
	files := &book{items: make([]entry, count)}
	for i := range files.items {
		files.items[i].dir = true
	}
	picked := map[int]bool{2: true, 1650: true, 4381: true, count - 2: true}
	ctx := b.Context()
	seen := 0
	op := func(_ int, _ entry, _ io.Reader) error { seen++; return nil }
	for b.Loop() {
		if err := files.each(ctx, picked, op); err != nil {
			b.Fatal(err)
		}
	}
	if seen != len(picked)*b.N {
		b.Fatal("missed a member")
	}
}
