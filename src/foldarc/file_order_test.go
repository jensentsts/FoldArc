package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"path"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWideOrderMatchesSequentialSort(t *testing.T) {
	r := rand.New(rand.NewPCG(441, 572))
	for _, mode := range []string{"sorted", "reversed", "duplicates", "random", "skew", "equal"} {
		data := make([]int, 66001)
		for i := range data {
			switch mode {
			case "sorted":
				data[i] = i
			case "reversed":
				data[i] = len(data) - i
			case "duplicates":
				data[i] = r.IntN(23)
			case "random":
				data[i] = r.Int()
			case "skew":
				if i%129 == 0 {
					data[i] = r.IntN(8)
				}
			}
		}
		want := slices.Clone(data)
		slices.Sort(want)
		parallelIDs(data, cmp.Compare[int], 4)
		if !slices.Equal(data, want) {
			t.Fatal(mode)
		}
	}
}

func TestReverseOrderMatchesNewSort(t *testing.T) {
	b := &book{kind: "zip"}
	// Repeat names with both equal and differing keys, including a run
	// of digits straddling the prefix fast path and an implicit directory.
	names := []string{"A/标题 003.txt", "B/标题 003.txt", "folder/0000000000009.jpg", "A/标题 2.txt", "B/标题 003.txt", "image-00123.jpg", "IMAGE-00123.jpg", "image-123.jpg", "image-00001.jpg", "C/字典", "a.zip", "C/example.7z"}
	for i := range 1300 {
		must(t, b.add(entry{name: names[i%len(names)], size: int64(i%5 + 1), packed: int64(i%3 + 1), mod: time.Unix(int64(i%9), 0)}))
	}
	must(t, b.buildTree(t.Context()))
	a := newApp()
	a.b = b
	a.nav.dir = rootID
	for _, q := range []string{"", "标题", "image", "0", "/"} {
		for _, key := range []string{"name", "type", "size", "date", "packed", "ratio"} {
			a.sortBy, a.query, a.descending = key, q, false
			a.orderEntries()
			for range 2 {
				a.descending = !a.descending
				a.reverseOrder()
				got := slices.Clone(a.order)
				a.nav.cachedOrder = nil
				a.orderEntries()
				if !slices.Equal(got, a.order) {
					t.Fatalf("incorrect inverse for %q %q %v", q, key, a.descending)
				}
			}
		}
	}
}

func TestFlatOrderSharesWithoutMutation(t *testing.T) {
	b := &book{kind: "folder", flat: true, local: true}
	for _, name := range []string{"movie000012.jpg", "z", "movie00001.jpg", "a", "movie0000012.jpg", "movie10.jpg"} {
		dir := len(name) == 1
		must(t, b.add(entry{name: name, dir: dir, picture: !dir}))
	}
	must(t, b.buildTree(t.Context()))
	root := b.tree.dirs[rootID]
	if !slices.Equal(root.children, []int{3, 1, 2, 5, 0, 4}) {
		t.Fatal(root.children)
	}
	dirs, photos := slices.Clone(root.dirs), slices.Clone(b.photos)
	a := newApp()
	a.b = b
	a.nav.dir = rootID
	a.sortBy = "name"
	a.orderEntries()
	if &a.order[0] != &root.children[0] {
		t.Fatal("redundant disk index")
	}
	a.reverseOrder()
	if !slices.Equal(dirs, root.dirs) || !slices.Equal(photos, b.photos) || !slices.Equal(a.order, []int{1, 3, 4, 0, 5, 2}) {
		t.Fatal("sort mutated immutable disk, photo or directory index")
	}
}

func TestSparseMembersKeepSourceOrder(t *testing.T) {
	b := &book{items: make([]entry, 10000)}
	for i := range b.items {
		b.items[i] = entry{dir: true, id: i}
	}
	seen := []int{}
	visit := func(id int, e entry, _ io.Reader) error {
		if id != e.id {
			t.Fatal("wrong identity")
		}
		seen = append(seen, id)
		return nil
	}
	ids := map[int]bool{9982: true, 101: false, 75: true, 3: true, 0: true}
	must(t, b.each(t.Context(), ids, visit))
	if !slices.Equal(seen, []int{0, 3, 75, 9982}) {
		t.Fatal(seen)
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if err := b.each(ctx, ids, visit); err != context.Canceled {
		t.Fatal(err)
	}
	for i := 1; i < 40; i++ {
		base := fmt.Sprintf("系列%0*d", i, 0)
		if naturalCompare(base+"9", base+"10") >= 0 || naturalCompare(base+"3", base+"03") >= 0 {
			t.Fatalf("broken numeric prefix %q", base)
		}
	}
}

func TestOrderAfterFilteringAndNavigation(t *testing.T) {
	b := &book{}
	for i := range 4 * pageSize {
		must(t, b.add(entry{name: fmt.Sprintf("file-%d.txt", i), size: int64((37 * i) % 173)}))
	}
	must(t, b.add(entry{name: "folder/child", size: 1}))
	must(t, b.buildTree(t.Context()))
	a := newApp()
	a.b = b
	a.initNav()
	for _, key := range []string{"size", "type", "date", "name", "source"} {
		a.sortBy, a.descending = key, true
		a.orderEntries()
		original := a.order
		want := slices.Clone(a.order)
		a.query = "file-1"
		a.orderEntries()
		if len(a.order) >= len(want) || !slices.Equal(original, want) {
			t.Fatal("filtered result replaced full order", key)
		}
		a.query = ""
		a.nav.dir = b.tree.dirs[rootID].dirs[0]
		a.orderEntries()
		if len(a.order) != 1 {
			t.Fatal("cached order crossed a directory boundary")
		}
		a.nav.dir = rootID
		a.orderEntries()
		if &a.order[0] != &original[0] || !slices.Equal(a.order, want) {
			t.Fatal("failed to restore", key)
		}
		a.descending = false
		a.orderEntries()
		asc := slices.Clone(a.order)
		a.nav.cachedOrder = nil
		a.orderEntries()
		if !slices.Equal(asc, a.order) {
			t.Fatal("stale direction", key)
		}
	}
}

func TestSearchPlanMatchesUnicodeLower(t *testing.T) {
	names := []string{"aBc.TXT", "Kelvin", "ΣΜΟΣ", "𐐀.TXT", "𠮷年报.PDF", "山水-00001", "主体.中文.Zip", "\x80invalid", "a/b/a", "a/b/", "long/" + strings.Repeat("aB", 200)}
	for _, s := range names {
		e := entry{name: s}
		e.indexLeaf()
		if e.leaf() != path.Base(s) {
			t.Fatalf("leaf(%q)=%q", s, e.leaf())
		}
		for _, q := range []string{"a", "k", "abc", "σ", "𐐨", "年报.pdf", "ⱥä", "missing", "00001", "山水", "体.中文.z", "./BC", "b/", "\x80", s} {
			if newNameQuery(q).matches(s) != strings.Contains(strings.ToLower(s), strings.ToLower(q)) {
				t.Fatalf("mismatch %q in %q", q, s)
			}
		}
	}
}

func TestDirectionMemoSeparatesTies(t *testing.T) {
	b := &book{}
	// Unique sizes, repeated basenames. Type sort must rediscover ties.
	for i := range 4 * pageSize {
		must(t, b.add(entry{name: fmt.Sprintf("A%d.jpg", i%11), size: int64(i)}))
	}
	must(t, b.buildTree(t.Context()))
	a := newApp()
	a.b = b
	a.initNav()
	for _, key := range []string{"size", "type", "name", "size"} {
		a.sortBy, a.descending = key, false
		a.orderEntries()
		want := slices.Clone(a.order)
		for range 4 {
			a.descending = !a.descending
			a.reverseOrder()
			a.rememberOrder()
			if a.nav.cachedDistinct != (key == "size") {
				t.Fatalf("bad tie memo for %s", key)
			}
			if !a.descending && !slices.Equal(a.order, want) {
				t.Fatal("unstable physical order", key)
			}
		}
	}
}
