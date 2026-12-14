package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const computerNode = -2000000

type folderBranch struct {
	children              []string
	loaded, open, loading bool
	limit                 int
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
func (d *diskNavigation) remember(b *book) {
	if len(d.folders) > 1024 {
		d.folders = nil
	}
	n := d.folder(b.file)
	n.children = nil
	for _, id := range b.tree.dirs[rootID].dirs {
		n.children = append(n.children, b.items[id].name)
	}
	n.loaded, n.open = true, true
	for p := b.file; filepath.Dir(p) != p; p = filepath.Dir(p) {
		up := d.folder(filepath.Dir(p))
		up.open = true
		child := filepath.Base(p)
		if !slices.Contains(up.children, child) {
			up.children = append(up.children, child)
		}
	}
	d.pcClosed = false
}

func (a *app) folderRows(current string) []nodeView {
	d := &a.disk
	if d.shortcuts == nil {
		d.shortcuts = folderShortcuts()
	}
	d.nodes = map[int]string{}
	nodes := make([]nodeView, 0, 32)
	add := func(p, label, icon string, level int, active, open, branch bool) {
		id := computerNode - 1 - len(d.nodes)
		d.nodes[id] = p
		nodes = append(nodes, nodeView{ID: id, Name: label, Icon: icon, Depth: level, Indent: fmt.Sprintf("indent%d", min(level, 10)), Active: active, Branch: branch, Open: open})
	}
	seen := map[string]bool{"": true}
	for _, s := range d.shortcuts {
		if !seen[s.dir] {
			add(s.dir, a.translate(s.label), s.icon, 0, false, false, false)
			seen[s.dir] = true
		}
	}
	nodes = append(nodes, nodeView{ID: computerNode, Name: a.translate("此电脑"), Icon: "pc", Active: a.b != nil && a.b.file == pcPath, Branch: true, Open: !d.pcClosed})
	if d.pcClosed {
		return nodes
	}
	var walk func(string, string, string, int)
	walk = func(p, label, icon string, depth int) {
		n := d.folders[p]
		open := n != nil && n.open
		add(p, label, icon, depth, p == current, open, n == nil || !n.loaded || len(n.children) != 0)
		if !open || depth >= 64 {
			return
		}
		shown := min(n.limit, len(n.children))
		if shown < len(n.children) {
			a.v.MoreDirs = true
		}
		for _, child := range n.children[:shown] {
			if len(nodes) >= a.nav.treeLimit+len(d.shortcuts)+32 {
				a.v.MoreDirs = true
				break
			}
			walk(filepath.Join(p, child), child, "", depth+1)
		}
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
		label := root
		if vol := filepath.VolumeName(root); len(vol) == 2 {
			label = a.translate("本地磁盘") + " (" + strings.ToUpper(vol) + ")"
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
			n.open = false
			n.limit = 120
		}
		d.pcClosed = false
		return false
	}
	if c.Op != "dir" && c.Op != "expand" {
		return false
	}
	if c.Index == computerNode {
		if c.Op == "dir" && a.b.local {
			a.explore(pcPath, "", "dir")
			return true
		}
		d.pcClosed = !d.pcClosed
		a.treeRows()
		return true
	}
	p, ok := d.nodes[c.Index]
	if !ok {
		return false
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
	if n.open && !n.loaded && !n.loading {
		n.loading = true
		go func() {
			var names []string
			f, err := os.Open(p)
			if err == nil {
				for len(names) < 100000 {
					var items []os.DirEntry
					items, err = f.ReadDir(512)
					for _, item := range items {
						if item.IsDir() {
							names = append(names, item.Name())
						}
					}
					if err != nil {
						if err == io.EOF {
							err = nil
						}
						break
					}
				}
				f.Close()
				slices.SortFunc(names, naturalCompare)
			}
			a.update <- func() {
				if d.folders[p] != n {
					return
				}
				n.loading = false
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
			}
		}()
	}
	a.treeRows()
	return true
}
