package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
)

func (v *view) listing() bool { return v.Screen == "list" || v.Screen == "create" }

// IDs at the root correspond to a.files. Descendants are read on demand
// for browsing only and never become extra inputs to the compressor.
type sourceBrowser struct {
	previous archiveLevel
	parents  []archiveLevel
	paths    []string
	loaded   map[int]bool
}

func (a *app) leaveSources() {
	s := a.sources
	if s == nil {
		return
	}
	a.stop()
	l := s.previous
	a.b, a.nav, a.selection, a.order = l.b, l.nav, l.selection, l.order
	a.pos, a.page, a.anchor = l.pos, l.page, l.anchor
	a.query, a.sortBy, a.descending = l.query, l.sortBy, l.descending
	a.parents = s.parents
	a.sources = nil
	a.files = nil
	a.rowSpare = nil
	a.visit++
}

func (a *app) loadSources() {
	a.stop()
	if a.sources == nil {
		a.sources = &sourceBrowser{previous: archiveLevel{b: a.b, nav: a.nav, selection: a.selection, order: a.order, anchor: a.anchor, page: a.page, pos: a.pos, query: a.query, sortBy: a.sortBy, descending: a.descending}, parents: a.parents}
		a.parents = nil
		a.sortBy = "source"
		a.descending = false
	}
	s := a.sources
	previous := a.b
	old := s.paths
	s.paths = slices.Clone(a.files)
	s.loaded = map[int]bool{rootID: true}
	a.initNav()
	a.visit++
	a.v = view{Screen: "create", Title: "新建压缩包", Kind: "待压缩", Status: "就绪", HasBook: s.previous.b != nil, Visit: a.visit, Description: fmt.Sprintf("%d 个来源", len(a.files))}
	b := &book{sources: true, kind: "folder", file: "待压缩文件", items: make([]entry, 0, len(a.files)), tree: &directoryIndex{dirs: map[int]*branch{rootID: {}}, parents: make([]int, 0, len(a.files))}}
	a.b = b
	cursor := 0
	for _, file := range a.files {
		if previous != nil && previous.sources {
			for cursor < len(old) && old[cursor] != file {
				cursor++
			}
			if cursor < len(old) {
				b.appendSource(rootID, previous.items[cursor])
				cursor++
				continue
			}
		}
		e := entry{name: filepath.Base(file), packed: -1}
		if fi, err := os.Stat(file); err == nil {
			e.dir = fi.IsDir()
			e.mod = fi.ModTime()
			if fi.Mode().IsRegular() {
				e.size = fi.Size()
			}
		}
		e.open = func() (io.ReadCloser, error) { return os.Open(file) }
		b.appendSource(rootID, e)
	}
	a.reorder()
}
func (b *book) appendSource(parent int, e entry) {
	id := len(b.items)
	e.id = id
	e.picture = !e.dir && picture(e.name)
	if e.picture {
		b.photos = append(b.photos, id)
	}
	b.items = append(b.items, e)
	t := b.tree
	t.raw++
	t.parents = append(t.parents, parent)
	d := t.dirs[parent]
	d.children = append(d.children, id)
	if e.dir {
		d.dirs = append(d.dirs, id)
		t.dirs[id] = &branch{}
		d.folders++
	} else {
		d.files++
		d.bytes += e.size
		if parent == rootID {
			b.total += e.size
		}
	}
}

// The directory read runs on the worker. Resume the original action only
// after the new children are indexed, including for a tree-only expansion.
func (a *app) loadSourceChildren(id int, then func()) bool {
	s := a.sources
	if s == nil || s.loaded[id] {
		return true
	}
	if id < 0 || id >= len(s.paths) {
		return false
	}
	dir := s.paths[id]
	a.run("正在读取目录…", func(ctx context.Context, _ progress) (func(), error) {
		sub, err := readDirectory(ctx, dir)
		if err != nil {
			return nil, err
		}
		if len(sub.items) > maxEntries-len(s.paths) {
			return nil, fmt.Errorf("目录项目过多")
		}
		return func() {
			if a.sources != s {
				return
			}
			for _, e := range sub.items {
				s.paths = append(s.paths, filepath.Join(dir, e.name))
				a.b.appendSource(id, e)
			}
			s.loaded[id] = true
			a.status("就绪", false)
			then()
		}, nil
	})
	return false
}

func (a *app) removeSources() {
	if a.sources == nil || a.nav.dir != rootID || len(a.selection) == 0 {
		return
	}
	kept := a.files[:0]
	for id, f := range a.files {
		if a.selection[id] {
			a.pasted.remove(f)
		} else {
			kept = append(kept, f)
		}
	}
	clear(a.files[len(kept):])
	a.files = kept
	a.loadSources()
}
func (a *app) openSource(id int) {
	file := a.sources.paths[id]
	if canChooseEditor(filepath.Base(file)) || localProgram(file) {
		if err := openAssociated(file, false, a.edit.launch, a.edit.choose); err != nil {
			a.status(err.Error(), true)
		}
	}
}
