package main

import (
	"archive/zip"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

// A wide directory, random order, repeated prefixes, mixed case and digits.
// All fixtures are built outside the timed region. No disk or codec throughput
// is measured by these benchmarks.
func BenchmarkBrowser(b *testing.B) {
	const count = 100000
	src := make([]entry, count)
	rng := rand.New(rand.NewPCG(12345, 67890))
	for i, k := range rng.Perm(count) {
		src[i] = entry{id: i, name: fmt.Sprintf("Album/素材/Chapter%d-Picture%06d.JPG", k%97, k), size: int64(k + 1), packed: int64(k / 2), picture: true}
	}
	makeBook := func() *book {
		items := make([]entry, count, count+2)
		copy(items, src)
		return &book{file: "demo.zip", kind: "zip", items: items, total: count * (count + 1) / 2}
	}
	index := func(b *testing.B) *book {
		book := makeBook()
		book.sortPhotos()
		if err := book.buildTree(context.Background()); err != nil {
			b.Fatal(err)
		}
		return book
	}
	b.Run("IndexPhotosAndTree", func(b *testing.B) {
		for b.Loop() {
			_ = index(b)
		}
	})
	a := newApp()
	a.b = index(b)
	a.initNav()
	a.list()
	folder := a.b.tree.dirs[a.b.tree.dirs[rootID].dirs[0]].dirs[0]
	b.Run("Revisit", func(b *testing.B) {
		a.browse(folder, true)
		for b.Loop() {
			a.browse(rootID, false)
			a.browse(folder, false)
		}
	})
	b.Run("SortSize", func(b *testing.B) {
		a.browse(folder, false)
		for b.Loop() {
			a.act(command{Op: "sort", Text: "size"})
		}
		if a.sortBy != "size" || len(a.order) != count {
			b.Fatal("size sort was not applied")
		}
	})
	b.Run("Search", func(b *testing.B) {
		a.browse(rootID, false)
		for b.Loop() {
			a.act(command{Op: "search", Text: "picture0001"})
			a.act(command{Op: "search", Text: "picture0022"})
		}
		if a.v.MatchCount != 100 {
			b.Fatal("unexpected matches", a.v.MatchCount)
		}
	})
	b.Run("SelectOne", func(b *testing.B) {
		a.cfg.HidePreview = true
		a.browse(folder, false)
		b.ReportAllocs()
		i := 0
		for b.Loop() {
			a.act(command{Op: "select", Index: a.order[i%pageSize]})
			i++
		}
		if len(a.selection) != 1 {
			b.Fatal("selection lost")
		}
		a.cfg.HidePreview = false
	})
	b.Run("ScrollAllSelected", func(b *testing.B) {
		a.browse(folder, false)
		a.act(command{Op: "all"})
		for b.Loop() {
			a.act(command{Op: "scroll", Index: (a.nav.offset + 12) % (count - pageSize)})
		}
	})
	b.Run("Scroll", func(b *testing.B) {
		a.browse(folder, false)
		for b.Loop() {
			a.act(command{Op: "scroll", Index: (a.nav.offset + 12) % (count - pageSize)})
		}
	})
}

// Measure a real, warm-cache ZIP open through the first page of the list,
// including directory indexing and name sorting, but no UI rendering.
func BenchmarkZIPList(b *testing.B) {
	file := filepath.Join(b.TempDir(), "files.zip")
	f, err := os.Create(file)
	if err != nil {
		b.Fatal(err)
	}
	z := zip.NewWriter(f)
	rng := rand.New(rand.NewPCG(12345, 67890))
	for _, k := range rng.Perm(30000) {
		w, err := z.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("Archive-Report-%06d.txt", k), Method: zip.Store})
		if err != nil {
			b.Fatal(err)
		}
		if _, err = w.Write([]byte("sample")); err != nil {
			b.Fatal(err)
		}
	}
	if err = z.Close(); err != nil {
		b.Fatal(err)
	}
	if err = f.Close(); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		a := newApp()
		a.b, err = openBook(context.Background(), file, "")
		if err != nil {
			b.Fatal(err)
		}
		a.list()
		if a.v.MatchCount != 30000 || a.v.Rows[0].Name != "Archive-Report-000000.txt" {
			b.Fatal(a.v.Status)
		}
		a.shutdown()
	}
}

func TestFileListSizeRounding(t *testing.T) {
	// Check halfway values, carries and both unit transitions against
	// the original decimal display. Include 0 and the largest signed size.
	cases := []int64{0, 1, 1023, 1024, 1<<20 - 1, 1 << 20, 1<<30 - 1, 1 << 30, 1 << 60, 1<<63 - 1}
	for _, unit := range []int64{1024, 1 << 20} {
		for k := int64(1); k < 1024; k += 3 {
			for _, f := range []int64{0, unit/4 - 1, unit / 4, unit/4 + 1, unit * 3 / 4, unit - 1} {
				cases = append(cases, k*unit+f)
			}
		}
	}
	for _, n := range cases {
		var want string
		switch {
		case n < 1024:
			want = fmt.Sprintf("%d B", n)
		case n < 1<<20:
			want = fmt.Sprintf("%.1f KiB", float64(n)/1024)
		case n < 1<<30:
			want = fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
		case n < 1<<40:
			want = fmt.Sprintf("%.2f GiB", float64(n)/(1<<30))
		default:
			want = fmt.Sprintf("%.2f EiB", float64(n)/(1<<60))
		}
		if got := size(n); got != want {
			t.Fatalf("%d: got %q want %q", n, got, want)
		}
	}
}
