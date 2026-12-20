package main

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

var errNameTaken = errors.New("目标名称已存在，请换一个名称")
var errRenameStale = errors.New("项目已变化，请刷新后重试")
var errRenameBusy = errors.New("此项正在使用，请先关闭压缩包或从草稿移除。")

// The name field is preselected. Keep the original extension when the user
// types a stem; a complete filename can still specify a different extension.
func (a *app) askRename(e entry, detail, action string, apply func(string)) {
	old := path.Base(e.name)
	d := decision{Title: "重命名", Detail: detail, Input: true, Name: old, Primary: action}
	ext := path.Ext(old)
	if e.dir || ext == old {
		ext = ""
	}
	if ext != "" {
		d.Note = "未填写扩展名时保留  ·  " + ext
	}
	a.ask(d, func(_ int, name string) {
		if !validLeaf(name) {
			a.status("请输入有效的新名称", true)
			return
		}
		if path.Ext(name) == "" {
			name += ext
		}
		if name == old {
			return
		}
		apply(name)
	})
}

func (a *app) renameSelected() {
	if !a.v.listing() || a.b == nil || a.v.Collection || a.v.Settings != 0 {
		return
	}
	if a.v.HasArchive {
		a.editAction(command{Op: "rename"})
		return
	}
	if len(a.selection) != 1 {
		a.status("请只选择一项", true)
		return
	}
	var id int
	for id = range a.selection {
		break
	}
	if id < 0 || id >= len(a.b.items) {
		return
	}
	b := a.b
	e := b.items[id]
	if a.sources != nil {
		a.askRename(e, a.translate("只更改包内名称，原文件保持不变。"), "确定", func(name string) {
			a.renameSource(id, name)
		})
		return
	}
	if !b.local {
		return
	}
	src := filepath.Join(b.file, e.name)
	detail := src
	switch a.v.Shelf {
	case clipID:
		detail = a.translate("只更改历史记录的名称，保留原始内容。")
	case stationID:
		detail = a.translate("只更改中转名称，保留原件。")
	}
	a.askRename(e, detail, "确定", func(name string) {
		dest := filepath.Join(b.file, name)
		keep := a.protectedPaths(false)
		for _, t := range a.tabs {
			if t.form != nil && t.form.options.Destination != "" {
				keep = append(keep, t.form.options.Destination)
			}
		}
		for _, p := range keep {
			if under(src, p) || under(dest, p) {
				a.status(errRenameBusy.Error(), true)
				return
			}
		}
		cfg := a.cfg
		a.stop()
		a.run("正在重命名…", func(ctx context.Context, _ progress) (func(), error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := renameOnDisk(cfg, b, e, name); err != nil {
				return nil, err
			}
			return func() {
				a.relocateFolder(src, dest)
				a.explore(b.file, name, "refresh")
			}, nil
		})
	})
}

func renameOnDisk(cfg preferences, b *book, e entry, name string) error {
	if !validLeaf(name) || e.name == "" || filepath.Base(e.name) != e.name || !filepath.IsLocal(e.name) {
		return errRenameStale
	}
	from, to := filepath.Join(b.file, e.name), filepath.Join(b.file, name)
	st, err := os.Lstat(from)
	if b.reference(e.name) == nil && (err != nil || st.IsDir() != e.dir || !e.dir && !st.Mode().IsRegular()) {
		return errRenameStale
	}
	if l := b.shelf; l != nil {
		return l.store.rename(l.records[e.name], name)
	}
	if !e.mod.IsZero() && (!e.mod.Equal(st.ModTime()) || !e.dir && st.Size() != e.size) {
		return errRenameStale
	}
	// Protect the index even when its provider is currently disabled.
	for id := 1; id < cfg.providerCount(); id++ {
		if cfg.provider(id).ID == "" {
			continue
		}
		s, err := cfg.store(id)
		if err != nil {
			continue
		}
		if under(from, s.base) || under(s.base, from) && (!under(s.files, b.file) || fileKey(s.files) == fileKey(b.file)) {
			return errRenameBusy
		}
		if under(s.files, b.file) {
			unlock, err := s.lock()
			if err != nil {
				return err
			}
			defer unlock()
			break
		}
	}
	return moveLeaf(from, to)
}

// The final filesystem operation also excludes an existing target, including
// a file created between the check and the move. Never unlink a collision.
func moveLeaf(from, to string) error {
	if from == to {
		return nil
	}
	if st, err := os.Lstat(to); err == nil {
		src, err := os.Lstat(from)
		if err != nil || !strings.EqualFold(from, to) || !os.SameFile(src, st) {
			return errNameTaken
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	err := renameExclusive(from, to)
	if errors.Is(err, os.ErrExist) {
		return errNameTaken
	}
	return err
}

// Keep pinned roots and navigation history valid after renaming a folder.
func (a *app) relocateFolder(from, to string) {
	rebase := func(file string) string {
		if file != "" && under(from, file) {
			rel, _ := filepath.Rel(from, file)
			return filepath.Join(to, rel)
		}
		return file
	}
	update := func(p *location) {
		if !p.local {
			return
		}
		if fileKey(p.file) == fileKey(filepath.Dir(from)) {
			old, next := filepath.Base(from), filepath.Base(to)
			if p.selected[old] {
				delete(p.selected, old)
				p.selected[next] = true
			}
			if p.anchor == old {
				p.anchor = next
			}
		}
		p.file = rebase(p.file)
	}
	update(&a.history.manager)
	update(&a.history.workspace)
	for _, stack := range [][]location{a.history.past, a.history.future} {
		for i := range stack {
			update(&stack[i])
		}
	}
	for _, root := range a.folders {
		root.dir = rebase(root.dir)
		update(&root.last)
	}
	for k := range a.disk.folders {
		if under(from, k) || under(to, k) {
			delete(a.disk.folders, k)
		}
	}
}

// A draft may contain both a folder and a second copy of one of its files.
// Scope aliases to each input root, without changing any physical path.
type draftNames map[string]map[string]string

func (s *sourceBrowser) rootPath(b *book, id int) string {
	for b.tree.parents[id] != rootID {
		id = b.tree.parents[id]
	}
	return s.paths[id]
}
func (n draftNames) leaf(root, file string) string {
	if names := n[root]; len(names) > 0 {
		if rel, err := filepath.Rel(filepath.Dir(root), file); err == nil && names[rel] != "" {
			return names[rel]
		}
	}
	return filepath.Base(file)
}
func draftMemberName(rel string, aliases map[string]string) string {
	parent, leaf := filepath.Split(rel)
	if name := aliases[rel]; name != "" {
		leaf = name
	}
	if parent == "" {
		return leaf
	}
	return filepath.Join(draftMemberName(filepath.Clean(parent), aliases), leaf)
}

func (a *app) renameSource(id int, name string) {
	s, b := a.sources, a.b
	parent := b.tree.parents[id]
	for _, i := range b.tree.dirs[parent].children {
		if i != id && strings.EqualFold(b.items[i].name, name) {
			a.status(errNameTaken.Error(), true)
			return
		}
	}
	root, file := s.rootPath(b, id), s.paths[id]
	rel, err := filepath.Rel(filepath.Dir(root), file)
	if err != nil || !filepath.IsLocal(rel) {
		a.status(errRenameStale.Error(), true)
		return
	}
	a.stop()
	// Wait for any in-flight decoder before changing its entry metadata.
	a.run("正在重命名…", func(ctx context.Context, _ progress) (func(), error) {
		return func() {
			d := s.draft
			if name == filepath.Base(file) {
				delete(d.names[root], rel)
				if len(d.names[root]) == 0 {
					delete(d.names, root)
				}
			} else {
				if d.names == nil {
					d.names = draftNames{}
				}
				if d.names[root] == nil {
					d.names[root] = map[string]string{}
				}
				d.names[root][rel] = name
			}
			e := &b.items[id]
			e.name = name
			e.leafBytes = 0
			e.picture = !e.dir && picture(name)
			b.sortPhotos()
			d.tab.dirty = true
			d.result = ""
			a.visit++
			a.v.Visit = a.visit
			a.nav.cachedOrder = nil
			a.orderEntries()
			if i := slices.Index(a.order, id); i >= 0 {
				a.nav.offset = min(max(0, i-10), max(0, len(a.order)-pageSize))
			} else {
				a.resetSelection()
				a.anchor = -1
			}
			a.treeRows()
			a.rows()
			a.refreshPreview()
			a.status("更改尚未保存 · Ctrl+S 保存压缩包", false)
		}, ctx.Err()
	})
}
