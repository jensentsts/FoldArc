package main

import (
	"context"
	"path/filepath"
)

// Dropping a selection back into its parent or onto an item in the
// selection is a cancelled drag. Do not apply this rule to clipboard paste.
func sameDropLocation(paths []string, dest string) bool {
	if len(paths) == 0 || !filepath.IsAbs(dest) {
		return false
	}
	key := fileKey(dest)
	sameParent := true
	for _, src := range paths {
		path := fileKey(src)
		if path == key {
			return true
		}
		if sameParent && filepath.Dir(path) != key {
			sameParent = false
		}
	}
	return sameParent
}

// Resolve a visible node rather than accepting destination paths from clients.
func (a *app) managerTarget(id int) string {
	if !a.v.listing() || !a.v.Local || a.v.inWorkspace() || a.cfg.HideTree || a.v.Settings != 0 || a.v.Dialog != nil || a.v.Busy {
		return ""
	}
	p := a.disk.nodes[id]
	if p == pcPath || p == recyclePath || !filepath.IsAbs(p) {
		return ""
	}
	for _, n := range a.v.Tree {
		if n.ID == id && n.TabID == 0 {
			return p
		}
	}
	return ""
}

var folderLookups = make(chan struct{}, 2)

func folderSnapshot(ctx context.Context, dir string, cfg preferences, cols int, lang int) (*view, error) {
	b, err := readDirectory(ctx, dir)
	if err != nil {
		return nil, err
	}
	defer b.Close()
	if err = b.buildTree(ctx); err != nil {
		return nil, err
	}
	cfg.HideTree, cfg.HidePreview = true, true
	a := &app{cfg: cfg, b: b, tileCols: cols, lang: lang}
	a.initNav()
	a.v = view{Screen: "list", Local: true, HasBook: true, Title: folderLabel(dir), Kind: "本地文件"}
	a.orderEntries()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	a.treeRows()
	a.rows()
	a.cfg.HidePreview = false
	a.refreshPreview()
	v := a.present()
	return &v, nil
}
