package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const rootID = -1

type branch struct {
	children, dirs []int
	bytes, packed  int64
	files, folders int
}

type directoryIndex struct {
	raw     int
	parents []int
	dirs    map[int]*branch
}

type nodeView struct {
	Volume               string `json:",omitempty"`
	TabID                int
	Hint                 string `json:",omitempty"`
	Dirty, Focused       bool
	Thumb                string `json:",omitempty"`
	ID, Depth            int
	Name, Indent, Icon   string
	Active, Open, Branch bool
}
type navigator struct {
	resultsInPane bool   // A recursive search has its own rows. Do not also filter the location list.
	matches       branch // matching files only, without double-counting descendants
	dir, offset   int
	reenter       int
	top           int
	scroll        float64
	expanded      map[int]bool
	treeLimit     int
	// Reuse one unfiltered order when returning from search or a small
	// subdirectory. Only IDs are retained, scoped to this book/level.
	cachedDir      int
	cachedKey      string
	cachedDesc     bool
	cachedDistinct bool
	cachedOrder    []int
}

// Reconstruct missing folder headers without renumbering physical entries.
// Streaming readers still visit precisely the original members in stream order.
func (b *book) buildTree(ctx context.Context) error {
	if b.tree != nil {
		return nil
	}
	if b.flat {
		return b.buildDiskTree(ctx)
	}
	t := &directoryIndex{raw: len(b.items), dirs: map[int]*branch{rootID: {}}, parents: make([]int, len(b.items))}
	byPath := map[string]int{".": rootID, "/": rootID}
	for i, e := range b.items {
		if !e.dir {
			continue
		}
		n := path.Clean(e.name)
		if _, exists := byPath[n]; !exists {
			byPath[n] = i
			t.dirs[i] = &branch{}
		}
	}
	// Climb only until an existing ancestor is found, then install the chain top down.
	parentFor := func(n string) (int, error) {
		var missing []string
		parent := rootID
		for {
			if n == "/" || n == "." {
				break
			}
			if found, ok := byPath[n]; ok {
				parent = found
				break
			}
			if len(missing) >= 512 || len(b.items)+len(missing) >= maxEntries {
				return 0, errors.New("归档目录过深或条目过多")
			}
			missing = append(missing, n)
			n = path.Dir(n)
		}
		for i := len(missing) - 1; i >= 0; i-- {
			id := len(b.items)
			b.items = append(b.items, entry{id: id, name: missing[i], dir: true, packed: -1})
			t.parents = append(t.parents, parent)
			t.dirs[id] = &branch{}
			byPath[missing[i]] = id
			t.dirs[parent].children = append(t.dirs[parent].children, id)
			parent = id
		}
		return parent, nil
	}
	for i := 0; i < t.raw; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		b.items[i].indexLeaf()
		e := b.items[i]
		n := path.Clean(e.name)
		parent, err := parentFor(path.Dir(n))
		if err != nil {
			return err
		}
		t.parents[i] = parent
		// Root markers and repeated directory headers have no separate tree row.
		if e.dir && t.dirs[i] == nil {
			continue
		}
		t.dirs[parent].children = append(t.dirs[parent].children, i)
	}
	order := []int{rootID}
	for i := 0; i < len(order); i++ {
		d := t.dirs[order[i]]
		for _, id := range d.children {
			e := b.items[id]
			if e.dir {
				d.dirs = append(d.dirs, id)
				order = append(order, id)
			} else {
				d.files++
				d.bytes += e.size
				if e.packed < 0 {
					d.packed = -1
				} else if d.packed >= 0 {
					d.packed += e.packed
				}
			}
		}
		sortIDs(d.dirs, func(i, j int) int {
			if v := naturalCompare(b.items[i].leaf(), b.items[j].leaf()); v != 0 {
				return v
			}
			return cmp.Compare(i, j)
		})
	}
	for i := len(order) - 1; i > 0; i-- {
		id := order[i]
		d, p := t.dirs[id], t.dirs[t.parents[id]]
		// Disk trees are lazy. Only the shelf knows the size of a copied directory
		// without walking the source again or expanding it in the user interface.
		if b.shelf != nil && t.parents[id] == rootID {
			if r := b.shelf.records[b.items[id].name]; r != nil {
				d.bytes = r.Bytes
			}
		}
		p.files += d.files
		p.bytes += d.bytes
		p.folders += 1 + d.folders
		if d.packed < 0 {
			p.packed = -1
		} else if p.packed >= 0 {
			p.packed += d.packed
		}
		b.items[id].size = d.bytes
		b.items[id].packed = d.packed
	}
	if b.shelf != nil {
		b.total = t.dirs[rootID].bytes
	}
	b.tree = t
	return nil
}
func (a *app) initNav() {
	a.nav = navigator{dir: rootID, expanded: map[int]bool{rootID: true}, treeLimit: 120}
	a.selection = map[int]bool{}
	a.anchor = -1
	a.order = nil
	a.query = ""
}
func (a *app) browse(id int, history bool) {
	if !a.v.listing() || a.b.tree.dirs[id] == nil {
		return
	}
	if a.sources != nil && !a.loadSourceChildren(id, func() { a.browse(id, history) }) {
		return
	}
	if a.v.Failed {
		a.status("就绪", false)
	}
	n := &a.nav
	if history && id != n.dir {
		a.remember()
	}
	n.dir = id
	for p := id; p != -1; p = a.b.tree.parents[p] {
		n.expanded[p] = true
	}
	n.expanded[rootID] = true
	a.anchor = -1
	a.resetSelection()
	a.query = ""
	a.reorder()
}
func (a *app) navigate(c command) {
	if !a.v.listing() || a.b.tree == nil {
		return
	}
	n, t := &a.nav, a.b.tree
	if c.Op == "enter" && c.Index < 0 && a.v.ParentFocus && a.v.CanUp {
		c.Op = "up"
	}
	if a.b.local && a.navigateFolderTree(c) {
		return
	}
	if a.b.local && a.navigateDisk(c) {
		return
	}
	switch c.Op {
	case "enter":
		id := c.Index
		if id < 0 {
			id = a.anchor
			if !a.selection[id] {
				return
			}
		}
		if id < 0 || id >= len(a.b.items) {
			return
		}
		if a.sources != nil {
			if t.dirs[id] != nil {
				a.browse(id, true)
			} else {
				a.openSource(id)
			}
			return
		}
		if a.cfg.InternalViewer && a.b.items[id].picture {
			a.act(command{Op: "photo", Index: id})
		} else if a.b.local {
			a.enterLocal(id)
		} else if t.dirs[id] != nil {
			a.browse(id, true)
		} else if a.v.HasArchive && archiveProgram(a.b.items[id].name) {
			a.confirmProgram(id)
		} else if nestedArchive(a.b.items[id].name) {
			a.openMember(id)
		} else if a.b.items[id].picture {
			a.act(command{Op: "external", Index: id})
		} else if a.v.HasArchive && canChooseEditor(a.b.items[id].name) {
			a.selectEntries(command{Op: "select", Index: id})
			a.openEditor(false)
		} else {
			if a.cfg.HidePreview {
				a.configure("preview", 0)
			}
			a.selectEntries(command{Op: "select", Index: id})
		}
	case "dir":
		if c.Index < rootID {
			a.returnTo(-2 - c.Index)
			return
		}
		a.browse(c.Index, true)
	case "up":
		if a.query != "" {
			a.browse(n.dir, false)
		} else if n.dir != rootID {
			a.browse(t.parents[n.dir], true)
		} else {
			a.upFromRoot()
		}
	case "expand":
		if t.dirs[c.Index] != nil && a.loadSourceChildren(c.Index, func() { a.navigate(c) }) {
			n.expanded[c.Index] = !n.expanded[c.Index]
			a.treeRows()
		}
	case "moreDirs":
		n.treeLimit += 120
		a.treeRows()
	case "collapse":
		n.expanded = map[int]bool{rootID: true}
		n.treeLimit = 120
		a.treeRows()
	}
}
func (a *app) upFromRoot() {
	if a.sources != nil || a.v.Vacant {
		return
	}
	if len(a.parents) > 0 {
		a.returnTo(len(a.parents) - 1)
		return
	}
	file := a.b.file
	if a.b.kind == "folder" {
		a.explore(file, "", "start")
		return
	}
	a.explore(filepath.Dir(file), filepath.Base(file), "archive")
}
func (a *app) treeRows() {
	a.workspaceView()
	n, t, v := &a.nav, a.b.tree, &a.v
	v.Dir = n.dir
	v.Query = a.query
	v.ArchiveRoot = n.dir == rootID && a.query == "" && a.b.kind != "folder"
	v.CanUp = true
	a.historyFlags()
	if a.sources != nil {
		v.CanUp = n.dir != rootID || a.query != ""
		v.ArchiveRoot = false
	}
	v.Address = a.currentAddress()
	v.Crumbs = nil
	v.Tree = nil
	v.Places = nil
	v.MoreDirs = false
	v.FolderID = 0
	v.Shelf = 0
	v.ShelfTop = false
	v.ShelfBar = ""
	if v.Vacant {
		v.CanUp, v.ArchiveRoot = false, false
		v.Address = ""
		v.Crumbs = []nodeView{{ID: rootID, Name: v.Title, Active: true}}
		a.tabTree()
		return
	}
	if a.b.local {
		if f := a.containingFolder(a.b.file); f != nil && !a.b.managerDrop {
			v.FolderID = f.id
		}
		a.localRows()
		a.tabTree()
		return
	}
	for id := n.dir; ; id = t.parents[id] {
		name := filepath.Base(a.b.file)
		if id != rootID {
			name = path.Base(a.b.items[id].name)
		}
		v.Crumbs = append(v.Crumbs, nodeView{ID: id, Name: name, Active: id == n.dir})
		if id == rootID {
			break
		}
	}
	slices.Reverse(v.Crumbs)
	if len(a.parents) > 0 {
		trail := make([]nodeView, 0, len(a.parents)+len(v.Crumbs))
		for i, p := range a.parents {
			trail = append(trail, nodeView{ID: -2 - i, Name: filepath.Base(p.b.file)})
		}
		v.Crumbs = append(trail, v.Crumbs...)
	}
	if a.cfg.HideTree {
		return
	}
	// Archive navigation is confined to this book.
	route := make(map[int]int)
	for child := n.dir; child != rootID; child = t.parents[child] {
		route[t.parents[child]] = child
	}
	var walk func(int, int)
	walk = func(id, depth int) {
		name := filepath.Base(a.b.file)
		if id != rootID {
			name = path.Base(a.b.items[id].name)
		}
		dirs := t.dirs[id].dirs
		v.Tree = append(v.Tree, nodeView{ID: id, Name: name, Depth: depth, Indent: fmt.Sprintf("indent%d", min(depth, 6)), Active: id == n.dir, Open: n.expanded[id], Branch: len(dirs) > 0 || a.sources != nil && !a.sources.loaded[id]})
		if !n.expanded[id] {
			return
		}
		child, onRoute := route[id]
		walkSiblings(dirs, child, onRoute, n.treeLimit, &v.MoreDirs, func() int { return n.treeLimit - len(v.Tree) }, func(next int) { walk(next, depth+1) })
	}
	walk(rootID, 0)
	a.tabTree()
}
func (a *app) visibleItems() []int {
	d := a.b.tree.dirs[a.nav.dir]
	a.nav.matches = branch{packed: -1}
	if shelf := a.b.shelf; shelf != nil {
		ids := shelf.filter(a.b, d.children, a.query)
		a.nav.matches = shelf.visible
		return ids
	}
	if a.query == "" {
		return slices.Clone(d.children)
	}
	q := compileSearch(a.query)
	var ids []int
	stack := []int{a.nav.dir}
	// Only stack subdirectories. A flat list, however large, needs no copy.
	for len(stack) > 0 {
		k := len(stack) - 1
		children := a.b.tree.dirs[stack[k]].children
		stack = stack[:k]
		for index, id := range children {
			e := &a.b.items[id]
			if q.matchesEntry(e.leaf(), e.name, "", e.dir, e.size, e.mod) {
				// Estimate a broad result only after enough actual matches.
				// Bound speculation to 1 MiB on x64, even on huge volumes.
				if a.b.flat && len(ids) == 256 && len(children) > 1024 {
					estimate := min(1<<17, len(children)*257/(index+1))
					ids = slices.Grow(ids, estimate-len(ids))
				}
				ids = append(ids, id)
				if e.dir {
					a.nav.matches.folders++
				} else {
					a.nav.matches.files++
					a.nav.matches.bytes += max(0, e.size)
				}
			}
			if e.dir && !a.b.flat {
				stack = append(stack, id)
			}
		}
	}
	return ids
}

// A literal run of digits, punctuation or CJK ideographs cannot change
// during case folding. Search that run before folding the entire name. In
// particular, Chinese-only searches can use the native substring search.
type nameQuery struct{ lower, literal string }

func newNameQuery(text string) nameQuery {
	q := nameQuery{lower: strings.ToLower(text)}
	start := 0
	for i, r := range q.lower {
		if r < utf8.RuneSelf && (r < 'a' || r > 'z') || r >= 0x4e00 && r <= 0x9fff {
			continue
		}
		if i-start > len(q.literal) {
			q.literal = q.lower[start:i]
		}
		start = i + utf8.RuneLen(r)
	}
	if len(q.lower)-start > len(q.literal) {
		q.literal = q.lower[start:]
	}
	return q
}
func (q nameQuery) matches(name string) bool {
	if q.literal != "" {
		if !strings.Contains(name, q.literal) {
			return false
		}
		if len(q.literal) == len(q.lower) {
			return true
		}
	}
	return containsLower(name, q.lower)
}

// Keep common ASCII and multilingual filenames on the stack. Use the
// standard library for oversized names or expanding Unicode mappings.
func containsLower(name, q string) bool {
	var buf [256]byte
	if len(name) > len(buf) {
		return strings.Contains(strings.ToLower(name), q)
	}
	n := 0
	for _, r := range name {
		if r < utf8.RuneSelf {
			if r >= 'A' && r <= 'Z' {
				r += 'a' - 'A'
			}
			buf[n] = byte(r)
			n++
			continue
		}
		lower := unicode.ToLower(r)
		if r == utf8.RuneError || utf8.RuneLen(lower) > utf8.RuneLen(r) {
			return strings.Contains(strings.ToLower(name), q)
		}
		n += utf8.EncodeRune(buf[n:], lower)
	}
	return bytes.Contains(buf[:n], []byte(q))
}
func (a *app) selectedSize() int64 {
	if len(a.selection) == 0 {
		return a.b.total
	}
	// Outside search, all visible rows are disjoint children of one directory.
	if a.query == "" && a.v.AllSelected && len(a.order) == len(a.selection) {
		return a.b.tree.dirs[a.nav.dir].bytes
	}
	var sum int64
outer:
	for id := range a.selection {
		for p := a.b.tree.parents[id]; p != rootID; p = a.b.tree.parents[p] {
			if a.selection[p] {
				continue outer
			}
		}
		sum += a.b.items[id].size
	}
	return sum
}
