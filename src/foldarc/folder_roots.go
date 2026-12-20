package main

import (
	"path/filepath"
	"slices"
)

// Folder roots keep only a navigation bookmark. Their contents are read
// through the ordinary file manager, never projected into an archive.
type folderRoot struct {
	id   int
	dir  string
	last location
}

func (a *app) folderRoot(id int) *folderRoot {
	if id > shelfBase {
		return a.shelfRoot(id - shelfBase)
	}
	for _, f := range a.folders {
		if f.id == id {
			return f
		}
	}
	return nil
}

// Prefer the most specific pinned folder when working inside nested roots.
func (a *app) containingFolder(dir string) *folderRoot {
	if s, ok := a.cfg.shelfAt(dir); ok {
		return &folderRoot{id: shelfBase + s.id, dir: s.files}
	}
	var best *folderRoot
	for _, f := range a.folders {
		rel, err := filepath.Rel(f.dir, dir)
		if err == nil && filepath.IsLocal(rel) && (best == nil || len(f.dir) > len(best.dir)) {
			best = f
		}
	}
	return best
}

func (a *app) pinFolder(dir string) {
	if _, ok := a.cfg.shelfAt(dir); ok {
		return
	}
	if dir == "" || !describeLocation(dir).filesystem() {
		return
	}
	for _, f := range a.folders {
		if fileKey(f.dir) == fileKey(dir) {
			return
		}
	}
	a.serial++
	a.folders = append(a.folders, &folderRoot{id: a.serial, dir: dir})
}

func (a *app) folderAction(f *folderRoot, op string) {
	switch op {
	case "removeFolderRoot", "closeRoot":
		a.folders = slices.DeleteFunc(a.folders, func(x *folderRoot) bool { return x == f })
		a.treeRows()
	case "switchRoot", "folderHome":
		if !a.v.listing() {
			return
		}
		if op == "switchRoot" && f.last.local && a.v.FolderID != f.id {
			a.switchTo(f.last, nil)
			return
		}
		a.explore(f.dir, "", "dir")
	}
}
