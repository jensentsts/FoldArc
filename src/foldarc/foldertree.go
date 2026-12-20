package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const systemRootNode = -2000000

type folderBranch struct {
	children     []string
	loaded, open bool
	cancel       context.CancelFunc
	limit        int
}

var treeScans = make(workerSlots, 2)

func (n *folderBranch) cancelRead() {
	if n.cancel != nil {
		n.cancel()
		n.cancel = nil
	}
}
func (d *diskNavigation) resetFolders() {
	for _, n := range d.folders {
		n.cancelRead()
	}
	d.folders = nil
}

func readBranch(ctx context.Context, p string) ([]string, error) {
	if !treeScans.acquire(ctx) {
		return nil, ctx.Err()
	}
	defer treeScans.release()
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var names []string
	const limit = 100000
	for len(names) < limit {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		items, err := f.ReadDir(512)
		for _, item := range items {
			if item.IsDir() {
				names = append(names, item.Name())
				if len(names) >= limit {
					break
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(names, naturalCompare)
	return names, ctx.Err()
}

func (d *diskNavigation) folder(p string) *folderBranch {
	if d.folders == nil {
		d.folders = make(map[string]*folderBranch)
	}
	if d.folders[p] == nil {
		d.folders[p] = &folderBranch{limit: 120}
	}
	return d.folders[p]
}

// Keep siblings from visited folders. A direct jump only materializes the
// path to the destination. Expanding a disclosure reads just that directory.
func (d *diskNavigation) remember(b *book) { d.rememberBelow(b, "") }

// A workspace root has its own visible tree. Visiting a shelf must not
// reveal its private backing store or reopen the root collection in the manager.
func (d *diskNavigation) rememberBelow(b *book, root string) {
	if len(d.folders) > 1024 {
		d.resetFolders()
	}
	n := d.folder(b.file)
	n.cancelRead()
	n.children = make([]string, 0, len(b.tree.dirs[rootID].dirs))
	for _, id := range b.tree.dirs[rootID].dirs {
		n.children = append(n.children, b.items[id].name)
	}
	n.loaded, n.open = true, true
	for p := b.file; filepath.Dir(p) != p; p = filepath.Dir(p) {
		if root != "" && fileKey(p) == fileKey(root) {
			return
		}
		up := d.folder(filepath.Dir(p))
		up.open = true
		child := filepath.Base(p)
		if !slices.Contains(up.children, child) {
			up.children = append(up.children, child)
		}
	}
	if root == "" {
		d.rootClosed = false
	}
}

// Use a bounded slice around the active path rather than always showing
// the first page. An expanded sibling can consume the remaining budget,
// but must never make the selected path disappear.
func walkSiblings[T comparable](children []T, focus T, onRoute bool, limit int, more *bool, remaining func() int, visit func(T)) {
	if len(children) == 0 {
		return
	}
	pos := -1
	if onRoute {
		pos = slices.Index(children, focus)
	}
	count := min(len(children), limit, max(remaining(), 0))
	if pos >= 0 {
		count = max(1, count)
	}
	start := min(max(0, pos-count/2), len(children)-count)
	if count < len(children) {
		*more = true
	}
	for i := start; i < start+count; i++ {
		if remaining() <= 0 {
			if i != pos {
				*more = true
			}
			if i > pos {
				break
			}
			i = pos
		}
		visit(children[i])
	}
}

func (a *app) folderRows(current string) []nodeView {
	d := &a.disk
	if d.shortcuts == nil {
		d.shortcuts = folderShortcuts()
	}
	d.nodes = map[int]string{}
	nodes := make([]nodeView, 0, 32)
	add := func(p, label, icon string, level int, active, open, branch bool) {
		id := systemRootNode - 1 - len(d.nodes)
		d.nodes[id] = p
		nodes = append(nodes, nodeView{ID: id, Name: label, Icon: icon, Depth: level, Indent: fmt.Sprintf("indent%d", min(level, 10)), Active: active, Branch: branch, Open: open})
	}
	pin := a.folderRoot(a.v.FolderID)
	if pin == nil {
		seen := map[string]bool{"": true}
		for _, s := range d.shortcuts {
			if !seen[s.dir] {
				add(s.dir, a.translate(s.label), s.icon, 0, false, false, false)
				seen[s.dir] = true
			}
		}
		nodes = append(nodes, nodeView{ID: systemRootNode, Name: a.translate(systemRoot().collectionTitle), Icon: systemRoot().icon, Active: a.b != nil && a.b.file == systemRoot().address, Branch: true, Open: !d.rootClosed})
		if d.rootClosed {
			return nodes
		}
	}
	route := make(map[string]string)
	for p := current; p != "" && filepath.Dir(p) != p; p = filepath.Dir(p) {
		route[filepath.Dir(p)] = filepath.Base(p)
	}
	var walk func(string, string, string, int)
	walk = func(p, label, icon string, depth int) {
		n := d.folders[p]
		open := n != nil && n.open
		add(p, label, icon, depth, p == current, open, n == nil || !n.loaded || len(n.children) != 0)
		if icon == "drive" {
			nodes[len(nodes)-1].Volume = volumeSuffix(p)
		}
		if !open || depth >= 64 {
			return
		}
		child, onRoute := route[p]
		walkSiblings(n.children, child, onRoute, n.limit, &a.v.MoreDirs, func() int { return a.nav.treeLimit + len(d.shortcuts) + 32 - len(nodes) }, func(next string) {
			walk(filepath.Join(p, next), next, "", depth+1)
		})
	}
	if pin != nil {
		walk(pin.dir, folderLabel(pin.dir), "folder", 0)
		return nodes
	}
	roots := diskRoots()
	if current != "" {
		root := current
		for filepath.Dir(root) != root {
			root = filepath.Dir(root)
		}
		if !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	for _, root := range roots {
		label := a.driveTitle(locationTile{Name: root})
		for _, drive := range d.volumes {
			if strings.EqualFold(drive.Name, root) {
				label = a.driveTitle(drive)
				break
			}
		}
		walk(root, label, "drive", 1)
	}
	return nodes
}

func (a *app) navigateFolderTree(c command) bool {
	d := &a.disk
	if c.Op == "moreDirs" {
		for _, n := range d.folders {
			if n.open {
				n.limit += 120
			}
		}
		return false
	}
	if c.Op == "collapse" {
		for _, n := range d.folders {
			n.cancelRead()
			n.open = false
			n.limit = 120
		}
		d.rootClosed = false
		return false
	}
	if c.Op != "dir" && c.Op != "expand" {
		return false
	}
	if c.Index == systemRootNode {
		if c.Op == "dir" && a.b.local {
			a.explore(systemRoot().address, "", "dir")
			return true
		}
		d.rootClosed = !d.rootClosed
		a.treeRows()
		return true
	}
	p, ok := d.nodes[c.Index]
	if !ok {
		return false
	}
	if p == recyclePath {
		if c.Op != "dir" {
			return true
		}
		if err := openRecycleBin(); err != nil {
			a.status(err.Error(), true)
		}
		return true
	}
	if c.Op == "dir" {
		if a.b.local && a.b.file == p {
			a.browse(rootID, false)
		} else {
			a.explore(p, "", "dir")
		}
		return true
	}
	n := d.folder(p)
	n.open = !n.open
	if !n.open {
		n.cancelRead()
	} else if !n.loaded && n.cancel == nil {
		ctx, cancel := context.WithCancel(context.Background())
		n.cancel = cancel
		go func() {
			names, err := readBranch(ctx, p)
			a.deliver(ctx, func() {
				defer n.cancelRead()
				if d.folders[p] != n {
					return
				}
				if !n.loaded && err == nil {
					n.children = names
					n.loaded = true
				}
				if a.b == nil || a.v.Screen != "list" {
					return
				}
				if err != nil && n.open {
					n.open = false
					a.status(err.Error(), true)
				}
				a.treeRows()
			})
		}()
	}
	a.treeRows()
	return true
}
