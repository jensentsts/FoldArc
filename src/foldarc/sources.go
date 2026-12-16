package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
)

func (v *view) listing() bool { return v.Screen == "list" }

// These values belong to an individual draft, not the global preferences.
// Field values use persisted format IDs, independent of menu order.
type creationOptions struct {
	Format, Level, StreamLevel, Volume, ZipStyle, RarMode int
	VolumeSize, Destination                               string
}

type sourceDraft struct {
	tab               *archiveTab
	pastes            pasteFiles
	id                uint64
	files             []string
	names             draftNames
	options           creationOptions
	result, suggested string
	pinned            bool
}

// Clipboard snapshots are held by their own draft while it is inactive.
func (a *app) startDraft(d *sourceDraft) {

	if d == nil {
		d = &sourceDraft{id: a.visit + 1, options: creationOptions{Format: a.cfg.Format, Level: a.cfg.Level, VolumeSize: "100"}}
		if a.cfg.Level != 3 {
			d.options.StreamLevel = a.cfg.Level
		}
	}
	if d.tab == nil {
		a.newTab("", d)
	}
	a.pasted, d.pastes = d.pastes, nil
	a.adding = nil
	a.history.draft = d
	a.files, d.files = d.files, nil
	a.savedPassword = ""
}

// IDs at the root correspond to a.files. Descendants are read on demand
// for browsing only and never become extra inputs to the compressor.
type sourceBrowser struct {
	draft    *sourceDraft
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
	s.draft.files = a.files
	s.draft.pastes, a.pasted = a.pasted, nil
	a.savedPassword = ""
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
	// A native drop can create a draft directly, outside the command queue.
	// Publish the new rows and tab together regardless of how we got here.
	a.revision++
	a.stop()
	if a.sources == nil {
		a.sources = &sourceBrowser{draft: a.history.draft, previous: archiveLevel{b: a.b, nav: a.nav, selection: a.selection, order: a.order, anchor: a.anchor, page: a.page, pos: a.pos, query: a.query, sortBy: a.sortBy, descending: a.descending}, parents: a.parents}
		a.parents = nil
		a.sortBy = "source"
		a.descending = false
	}
	s := a.sources
	if a.b != nil && a.b.sources {
		s.draft.result = ""
	}
	previous := a.b
	old := s.paths
	s.paths = slices.Clone(a.files)
	s.loaded = map[int]bool{rootID: true}
	a.initNav()
	a.visit++
	a.v = view{Screen: "list", Draft: true, Options: &s.draft.options, Result: s.draft.result, Title: "新建压缩包", Kind: "待压缩", Status: "就绪", HasBook: s.previous.b != nil, Visit: a.visit, Description: fmt.Sprintf("%d 个来源", len(a.files))}
	b := &book{tab: s.draft.tab, sources: true, kind: "folder", file: "待压缩文件", items: make([]entry, 0, len(a.files)), tree: &directoryIndex{dirs: map[int]*branch{rootID: {}}, parents: make([]int, 0, len(a.files))}}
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
		e := entry{name: s.draft.names.leaf(file, file), packed: -1}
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
	a.suggestDestination()
	s.draft.tab.dirty = len(a.files) > 0 && s.draft.result == ""
	if !s.draft.pinned && s.draft.options.Destination == s.draft.suggested {
		a.uniqueDraftName(s.draft)
	}
	a.reorder()
}
func (b *book) appendSource(parent int, e entry) {
	id := len(b.items)
	e.id = id
	e.leafBytes = 0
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
				src := filepath.Join(dir, e.name)
				// A draft can rename a child or combine several source directories.
				// Capture its original path before applying the draft label.
				e.disk = false
				if !e.dir {
					e.open = func() (io.ReadCloser, error) { return os.Open(src) }
				}
				s.paths = append(s.paths, src)
				if len(s.draft.names) != 0 {
					e.name = s.draft.names.leaf(s.rootPath(a.b, id), src)
				}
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
	if a.sources == nil {
		return
	}
	if a.nav.dir != rootID {
		a.status("请在清单根目录移除来源，文件夹内的原件会保留", false)
		return
	}
	if len(a.selection) == 0 {
		a.status("请选择要从清单移除的文件或文件夹", false)
		return
	}
	kept := a.files[:0]
	for id, f := range a.files {
		if a.selection[id] {
			a.pasted.remove(f)
			delete(a.sources.draft.names, f)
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
	if a.v.ReadOnly && !nestedArchive(file) {
		a.selectEntries(command{Op: "select", Index: id})
		a.openEditor(false)
		return
	}
	if nestedArchive(file) || (a.cfg.InternalViewer && picture(file)) {
		a.open(file, "")
		return
	}
	if canChooseEditor(filepath.Base(file)) || localProgram(file) {
		if err := openAssociated(file, false, a.edit.launch, a.edit.choose); err != nil {
			a.status(err.Error(), true)
		}
	}
}

// Returning without new files resumes the last folder, filter, selection
// and scroll position. New sources are added at the root so they are visible.
func (a *app) joinSources(d *sourceDraft, inputs []string) {
	var previous location
	for i := len(a.history.past) - 1; i >= 0; i-- {
		if p := a.history.past[i]; p.draft == d {
			previous = p
			break
		}
	}
	a.remember()
	a.startDraft(d)
	before := len(a.files)
	a.appendFiles(inputs)
	a.loadSources()
	if len(a.files) == before && previous.draft == d {
		a.resumeSources(previous)
	}
}
func (a *app) resumeSources(p location) {
	if a.sources != nil && a.sources.draft == p.draft {
		a.restoreRows(p, func() { a.resumeSources(p) })
	}
}
