package main

import (
	"cmp"
	"context"
	"path"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// Partition only wide, unordered lists. The workers sort disjoint portions
// of the ID vector, never the backing entries. No second directory-sized
// merge buffer or unbounded goroutines. Leave capacity for UI and readers.
func sortIDs(ids []int, compare func(int, int) int) {
	const chunk = 16384
	n := len(ids)
	if n < 2*chunk || runtime.GOMAXPROCS(0) < 3 {
		slices.SortFunc(ids, compare)
		return
	}
	extra := fileHelpers.claim(min(3, n/chunk-1), (runtime.GOMAXPROCS(0)-1)/2)
	if extra != 0 {
		defer fileHelpers.release(extra)
	}
	parallelIDs(ids, compare, 1+extra)
}

func parallelIDs(ids []int, compare func(int, int) int, workers int) {
	n := len(ids)
	if workers <= 1 || n < 16384 {
		slices.SortFunc(ids, compare)
		return
	}
	sample := [5]int{ids[0], ids[n/4], ids[n/2], ids[3*n/4], ids[n-1]}
	slices.SortFunc(sample[:], compare)
	pivot := sample[2]
	left, right := 0, n-1
	for left <= right {
		for left <= right && compare(ids[left], pivot) < 0 {
			left++
		}
		for left <= right && compare(ids[right], pivot) > 0 {
			right--
		}
		if left <= right {
			ids[left], ids[right] = ids[right], ids[left]
			left++
			right--
		}
	}
	// Avoid handing a goroutine a tiny or empty partition on skewed data.
	if left < 2048 || n-left < 2048 {
		slices.SortFunc(ids, compare)
		return
	}
	var wg sync.WaitGroup
	wg.Go(func() { parallelIDs(ids[:left:left], compare, workers/2) })
	parallelIDs(ids[left:], compare, workers-workers/2)
	wg.Wait()
}

// A disk listing contains only immediate children and unique leaf names.
// Sort its ID vector once and share that order with the tree, photo viewer
// and default file list. Only a user-requested alternative order needs a copy.
func (b *book) buildDiskTree(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n := len(b.items)
	root := &branch{children: make([]int, n), bytes: b.total}
	t := &directoryIndex{raw: n, parents: make([]int, n), dirs: map[int]*branch{rootID: root}}
	pictures := 0
	for i := range b.items {
		if i%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		t.parents[i] = rootID
		root.children[i] = i
		if b.items[i].dir {
			t.dirs[i] = &branch{}
			b.items[i].packed = 0
			root.folders++
		} else if b.items[i].picture {
			pictures++
		}
	}
	root.files = n - root.folders
	if root.files != 0 {
		root.packed = -1
	}
	sortIDs(root.children, func(i, j int) int {
		l, r := &b.items[i], &b.items[j]
		if l.dir != r.dir {
			if l.dir {
				return -1
			}
			return 1
		}
		if d := naturalCompare(l.name, r.name); d != 0 {
			return d
		}
		return cmp.Compare(i, j)
	})
	if err := ctx.Err(); err != nil {
		return err
	}
	root.dirs = root.children[:root.folders:root.folders]
	if pictures == root.files {
		b.photos = root.children[root.folders:]
	} else if pictures != 0 {
		b.photos = make([]int, 0, pictures)
		for _, id := range root.children[root.folders:] {
			if b.items[id].picture {
				b.photos = append(b.photos, id)
			}
		}
	}
	b.tree = t
	return nil
}

// The immutable disk index already holds the default order, and may share
// storage with the album and directory indexes. A shelf always has live filters.
func (a *app) restoreOrder() bool {
	if a.query != "" || a.b.shelf != nil {
		return false
	}
	key, desc := a.sortState()
	n := &a.nav
	if a.b.flat && n.dir == rootID && key == "name" && !desc {
		a.order = a.b.tree.dirs[rootID].children
		return true
	}
	if n.cachedOrder == nil || n.cachedDir != n.dir || n.cachedKey != key || n.cachedDesc != desc ||
		len(n.cachedOrder) != len(a.b.tree.dirs[n.dir].children) {
		return false
	}
	a.order = n.cachedOrder
	return true
}

func (a *app) rememberOrder() {
	if a.query == "" && a.b.shelf == nil && len(a.order) > pageSize {
		n := &a.nav
		key, desc := a.sortState()
		if n.cachedKey != key || !n.sharesOrder(a.order) {
			n.cachedDistinct = false
		}
		n.cachedDir, n.cachedOrder = n.dir, a.order
		n.cachedKey, n.cachedDesc = key, desc
	}
}

func (n *navigator) sharesOrder(order []int) bool {
	return len(order) > 0 && len(n.cachedOrder) == len(order) && &n.cachedOrder[0] == &order[0]
}

// A direction toggle reverses the two groups independently. Equal keys and
// equal basenames retain their physical archive ID order in either direction.
func (a *app) reverseOrder() {
	if len(a.order) < 2 {
		return
	}
	if children := a.b.tree.dirs[a.nav.dir].children; len(children) > 0 && &children[0] == &a.order[0] {
		a.order = slices.Clone(a.order)
	}
	if a.sortBy == "source" {
		slices.Reverse(a.order)
		return
	}
	items := a.b.items
	n := 0
	for n < len(a.order) && items[a.order[n]].dir {
		n++
	}
	slices.Reverse(a.order[:n])
	slices.Reverse(a.order[n:])
	// Once verified, a tie-free index remains tie-free in either direction.
	// Cache this only for the exact same, unfiltered ID vector.
	memo := a.nav.sharesOrder(a.order) && a.nav.cachedKey == a.sortBy
	if a.b.flat || memo && a.nav.cachedDistinct {
		return
	}
	distinct := true
	tied := func(i, j int) bool {
		l, r := &items[i], &items[j]
		if l.dir != r.dir {
			return false
		}
		switch a.sortBy {
		case "date":
			if !l.mod.Equal(r.mod) {
				return false
			}
		case "size":
			if l.size != r.size {
				return false
			}
		case "packed":
			if l.packed != r.packed {
				return false
			}
		case "ratio":
			if savings(*l) != savings(*r) {
				return false
			}
		}
		// Identical basenames necessarily have identical type labels.
		return l.leaf() == r.leaf()
	}
	for start := 0; start < len(a.order); {
		end := start + 1
		for end < len(a.order) && a.order[end-1] > a.order[end] && tied(a.order[end-1], a.order[end]) {
			end++
		}
		if end > start+1 {
			distinct = false
			slices.Reverse(a.order[start:end])
		}
		start = end
	}
	if memo {
		a.nav.cachedDistinct = distinct
	}
}

// Keep the temporary type table proportional to visible entries for narrow
// search results inside large archives. Reuse repeated extension labels.
func orderTypes(items []entry, order []int) func(int) string {
	var dense []string
	var sparse map[int]string
	if len(items) > 4*len(order) {
		sparse = make(map[int]string, len(order))
	} else {
		dense = make([]string, len(items))
	}
	cache := make(map[string]string)
	for _, id := range order {
		e := &items[id]
		label := "目录"
		if !e.dir {
			ext := path.Ext(e.name)
			if len(ext) <= 1 || len(ext) > 17 {
				label = "文件"
			} else if label = cache[ext]; label == "" {
				label = strings.ToUpper(ext[1:])
				if len(cache) < 256 {
					cache[ext] = label
				}
			}
		}
		if sparse != nil {
			sparse[id] = label
		} else {
			dense[id] = label
		}
	}
	if sparse != nil {
		return func(id int) string { return sparse[id] }
	}
	return func(id int) string { return dense[id] }
}
