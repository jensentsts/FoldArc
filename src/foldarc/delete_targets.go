package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type deleteItem struct {
	file string
	dir  bool
	size int64
	mod  time.Time
}

// Never derive a delete target from shellPaths: there an empty selection
// intentionally means "properties of the current folder".
func (a *app) deleteTargets() []deleteItem {
	b := a.b
	if b == nil || !b.local || b.shelf != nil || a.sources != nil || !a.v.listing() || a.v.Settings != 0 || !a.v.Local || a.v.Collection || a.v.Shelf != 0 || a.v.Vacant || a.v.ReadOnly || len(a.selection) == 0 || len(a.selection) > maxTransferItems || !filepath.IsAbs(b.file) {
		return nil
	}
	if _, ok := a.cfg.shelfAt(b.file); ok {
		return nil
	}
	items := make([]deleteItem, 0, len(a.selection))
	for _, id := range a.order {
		if !a.selection[id] {
			continue
		}
		if id < 0 || id >= len(b.items) {
			return nil
		}
		e := b.items[id]
		if !validLeaf(e.name) {
			return nil
		}
		p := filepath.Join(b.file, e.name)
		if !removablePath(p) || strings.EqualFold(e.name, "$Recycle.Bin") {
			return nil
		}
		items = append(items, deleteItem{p, e.dir, e.size, e.mod})
	}
	if len(items) != len(a.selection) {
		return nil
	}
	return items
}

// Only the model supplies names. Reject stale items before asking the OS
// to process any part of the batch, even when confirmation is disabled.
func (t deleteItem) valid() bool {
	if !removablePath(t.file) {
		return false
	}
	info, err := os.Lstat(t.file)
	return err == nil && (info.IsDir() || info.Mode().IsRegular()) && info.IsDir() == t.dir && (t.dir || info.Size() == t.size) && (t.mod.IsZero() || info.ModTime().Equal(t.mod))
}

func (a *app) removalDetail(items []deleteItem) string {
	names := make([]string, 0, 3)
	for _, t := range items[:min(3, len(items))] {
		names = append(names, shorten(filepath.Base(t.file), 46))
	}
	detail := strings.Join(names, "  ·  ")
	if len(items) > 1 {
		detail = fmt.Sprintf(a.translate("已选 %d 项"), len(items)) + "    " + detail
	}
	if len(items) > 3 {
		detail += " …"
	}
	return detail
}
