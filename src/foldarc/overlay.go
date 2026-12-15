package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Flatten every edit back to the original index. A rename of a replacement,
// for example, edits its virtual name without touching either source.
type projection struct {
	base     *book
	plan     changes
	original []int
}

func (p *projection) each(ctx context.Context, b *book, ids map[int]bool, v visitor) error {
	index := make(map[int]int)
	wanted := make(map[int]bool)
	for i, j := range p.original {
		if ids == nil || ids[i] {
			index[j] = i
			wanted[j] = true
		}
	}
	if len(wanted) > 0 {
		err := p.base.each(ctx, wanted, func(j int, _ entry, r io.Reader) error {
			i := index[j]
			return v(i, b.items[i], r)
		})
		if err != nil {
			return err
		}
	}
	for k, in := range p.plan.add {
		i := len(p.original) + k
		if ids != nil && !ids[i] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if in.info.IsDir() {
			if err := v(i, b.items[i], nil); err != nil {
				return err
			}
			continue
		}
		f, err := os.Open(in.file)
		if err != nil {
			return err
		}
		fi, err := f.Stat()
		if err == nil && !sameVersion(fi, in.info) {
			err = fmt.Errorf("来源文件已改变 · %s", in.name)
		}
		if err == nil {
			err = v(i, b.items[i], f)
		}
		x := f.Close()
		if err != nil {
			return err
		}
		if x != nil {
			return x
		}
	}
	return nil
}
func project(ctx context.Context, old *book, c changes) (*book, error) {
	base := old
	if old.projection != nil {
		base = old.projection.base
	}
	if err := base.unchanged(); err != nil {
		return nil, err
	}
	p := &projection{base: base, plan: changes{drop: map[int]bool{}, rename: map[int]string{}}}
	b := &book{tab: base.tab, kind: base.kind, file: base.file, snapshot: base.snapshot, encrypted: base.encrypted, projection: p}
	// Keep the original physical order. Existing synthetic folders are rebuilt.
	index := 0
	for j := 0; j < base.tree.raw; j++ {
		if j%1024 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if old.projection != nil && old.projection.plan.drop[j] {
			p.plan.drop[j] = true
			continue
		}
		i := index
		index++
		if c.drop[i] {
			p.plan.drop[j] = true
			continue
		}
		e := old.items[i]
		e.name = c.newName(i, e)
		if e.name != base.items[j].name {
			p.plan.rename[j] = strings.TrimSuffix(e.name, "/")
		}
		if e.dir {
			e.size = 0
		}
		if err := b.add(e); err != nil {
			return nil, err
		}
		p.original = append(p.original, j)
	}
	if old.projection != nil {
		for k, in := range old.projection.plan.add {
			i := index + k
			if c.drop[i] {
				continue
			}
			if name, ok := c.rename[i]; ok {
				in.name = name
			}
			p.plan.add = append(p.plan.add, in)
		}
	}
	p.plan.add = append(p.plan.add, c.add...)
	for _, in := range p.plan.add {
		e := entry{name: in.name, dir: in.info.IsDir(), mod: in.info.ModTime(), packed: -1}
		if e.dir {
			e.name += "/"
		} else {
			e.size = in.info.Size()
		}
		if err := b.add(e); err != nil {
			return nil, err
		}
	}
	b.sortPhotos()
	if err := b.buildTree(ctx); err != nil {
		return nil, err
	}
	return b, nil
}
func (a *app) stageEdit(c changes, done func()) {
	if a.denyWrite() || a.b == nil || !a.v.HasArchive {
		return
	}
	old := a.b
	t := old.tab
	if t == nil || t.locked {
		return
	}
	dir := ""
	if a.nav.dir >= 0 {
		dir = path.Clean(old.items[a.nav.dir].name)
	}
	a.stop()
	a.run("正在更新目录…", func(ctx context.Context, _ progress) (func(), error) {
		for _, in := range c.add {
			if in.digest != nil && !in.matches(ctx) {
				return nil, fmt.Errorf("文件仍在修改，请保存后重试")
			}
		}
		next, err := project(ctx, old, c)
		if err != nil {
			return nil, err
		}
		return func() {
			t.base, t.pending, t.plan, t.dirty = next.projection.base, next, next.projection.plan, true
			if len(a.edit.copies) > 0 {
				// Keep modified files as immutable inputs until the user saves or
				// explicitly discards the root. Unchanged copies may be retired now.
				for id := range a.edit.copies {
					if c.drop[id] {
						delete(a.edit.copies, id)
					}
				}
				t.copies = append(t.copies, c.add...)
				a.retireCopies(nil)
			}
			a.replaceVisible(next, dir)
			a.status("更改尚未保存 · Ctrl+S 保存压缩包", false)
			if done != nil {
				done()
			}
		}, nil
	})
}
func (a *app) replaceVisible(b *book, dir string) {
	a.site.close()
	a.site = nil
	a.b = b
	a.visit++
	a.cache = frames{}
	a.current = nil
	a.pos, a.page = 0, 0
	a.initNav()
	if dir != "" {
		if id, ok := a.findFolder(dir); ok {
			a.nav.dir = id
			for id >= 0 {
				a.nav.expanded[id] = true
				id = b.tree.parents[id]
			}
		}
	}
	a.list()
}
func (b *book) protectTemp(ctx context.Context, root string) error {
	if !b.nested && (b.tab == nil || !b.tab.locked) {
		return nil
	}
	return filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.Type().IsRegular() {
			return os.Chmod(p, 0400)
		}
		return nil
	})
}
func (a *app) cleanReadCopies() {
	for _, in := range a.readCopies {
		info, err := os.Lstat(in.file)
		if err == nil && sameVersion(info, in.info) && !heldByEditor(in.file) {
			_ = os.Chmod(in.file, 0600)
			if os.Remove(in.file) == nil {
				_ = os.Remove(filepath.Dir(in.file))
			}
		}
	}
	a.readCopies = nil
}
func (a *app) bookmark(p location) {
	// A caption switch resumes the last list on each side even after Back,
	// Forward or Home. Archive tabs already own their mutable drafts.
	switch {
	case p.screen == "workspace":
		a.history.workspace = p
	case p.local && p.screen == "list":
		if f := a.folderRoot(p.folderID); f != nil {
			f.last = p
			a.history.workspace = p
		} else if p.folderID == 0 {
			a.history.manager = p
		}
	}
	if t := a.tab(p.tabID); t != nil && p.settings == 0 {
		if len(p.members) == 0 {
			t.last = p
		}
		if p.screen == "list" {
			a.history.workspace = location{tabID: t.id}
			if len(p.members) != 0 {
				a.history.workspace = p
			}
		}
	}
}
func (a *app) releaseReader(b *book) {
	if b != nil && b.tab != nil && b.tab.pending == b {
		return
	}
	b.Close()
}
func (a *app) resumePending(t *archiveTab, inside string) {
	a.stop()
	a.run("正在切换压缩包…", func(ctx context.Context, _ progress) (func(), error) {
		return func() {
			a.remember()
			a.closeBooks()
			a.replaceVisible(t.pending, t.last.dir)
			if a.history.moving != nil {
				a.resumeVisit()
			} else if inside != "" {
				a.jumpInside(inside)
			} else {
				a.restoreRows(t.last, func() {})
			}
		}, ctx.Err()
	})
}
func (a *app) uniqueDraftName(d *sourceDraft) {
	original := d.options.Destination
	ext := "." + createFormats[d.options.Format]
	for i := 2; slices.ContainsFunc(a.tabs, func(t *archiveTab) bool {
		return t.form != d && fileKey(t.form.options.Destination) == fileKey(d.options.Destination)
	}); i++ {
		d.options.Destination = unusedWithSuffix(fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(original, ext), i, ext), ext)
	}
	d.suggested = d.options.Destination
}
func (t *archiveTab) clearCopies() {
	for _, in := range t.copies {
		if in.matches(context.Background()) {
			_ = os.Remove(in.file)
			_ = os.Remove(filepath.Dir(in.file))
		}
	}
	t.copies = nil
}
func (a *app) saveOptions(d decision, c changes, done func()) {
	if a.denyWrite() {
		return
	}
	d.Secondary = ""
	d.Note = joinNote(d.Note, "更改将在保存压缩包时写入。")
	a.ask(d, func(choice int, _ string) {
		if choice == 3 {
			a.keepCopies(done)
			return
		}
		a.stageEdit(c, done)
	})
}
func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "  " + b
}
