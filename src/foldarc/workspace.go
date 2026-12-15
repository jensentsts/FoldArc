package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// An inactive, clean archive keeps only a navigation bookmark and a small
// directory signature. Uncommitted edits retain their original reader.
type archiveTab struct {
	id                       int
	file                     string
	identity                 os.FileInfo
	form                     *sourceDraft
	locked, confirmed, dirty bool
	hasSecret                bool
	saves                    int
	initial                  creationOptions
	last                     location
	signature                []string
	base, pending            *book
	plan                     changes
	copies                   []addition
}
type workspace struct {
	adding          *archiveTab
	tabs            []*archiveTab
	serial, menuTab int
	batchNote       string
	readCopies      []addition
}

func (a *app) tab(id int) *archiveTab {
	for _, t := range a.tabs {
		if t.id == id {
			return t
		}
	}
	return nil
}
func (a *app) activeTab() *archiveTab {
	if a.b == nil {
		return nil
	}
	if len(a.parents) > 0 {
		return a.parents[0].b.tab
	}
	return a.b.tab
}
func fileKey(name string) string {
	p := filepath.Clean(name)
	if runtime.GOOS == "windows" {
		return strings.ToLower(p)
	}
	return p
}
func (a *app) tabAt(file string) *archiveTab {
	key := fileKey(file)
	for _, t := range a.tabs {
		if t.file != "" && fileKey(t.file) == key {
			return t
		}
	}
	return nil
}
func (t *archiveTab) title() string {
	if t.file != "" && (t.form.options.Destination == t.initial.Destination || t.form.options.Destination == "") {
		return filepath.Base(t.file)
	}
	if dest := t.form.options.Destination; dest != "" {
		return filepath.Base(dest)
	}
	return "新建压缩包"
}
func (t *archiveTab) unsaved() bool {
	return t.dirty || t.hasSecret || t.file != "" && t.form.options != t.initial
}
func (a *app) unsavedCount() int {
	n := 0
	for _, t := range a.tabs {
		if t.unsaved() {
			n++
		}
	}
	return n
}
func (a *app) newTab(file string, d *sourceDraft) *archiveTab {
	a.serial++
	t := &archiveTab{id: a.serial, file: file, form: d, locked: file != ""}
	d.tab = t
	a.tabs = append(a.tabs, t)
	return t
}
func (a *app) registerBook(b *book) *archiveTab {
	if b.tab != nil {
		return b.tab
	}
	t := a.tabAt(b.file)
	if t == nil {
		d := &sourceDraft{pinned: true}
		t = a.newTab(b.file, d)
	}
	if t.identity != nil && !sameVersion(t.identity, b.snapshot) {
		// Consent to overwrite never carries over to another version of a file.
		t.locked, t.confirmed, t.signature = true, false, nil
		if !t.unsaved() {
			t.resetForm(b, a.cfg.Level)
		}
	}
	t.identity = b.snapshot
	if t.form.options.Destination == "" {
		t.resetForm(b, a.cfg.Level)
	}
	if t.signature == nil {
		t.signature = signature(b)
	}
	b.tab = t
	return t
}
func (t *archiveTab) resetForm(b *book, level int) {
	format := slices.Index(createFormats, b.kind)
	if format < 0 {
		format = slices.Index(createFormats, archiveKinds[b.kind])
	}
	if format < 0 || singleFormat(createFormats[format]) {
		format = 0
	}
	dest := b.file
	if b.formatForUpdate() == "" || createFormats[format] != b.kind {
		dest = unused(filepath.Join(filepath.Dir(b.file), stem(b.file)+"."+createFormats[format]))
	}
	t.form.options = creationOptions{Destination: dest, Format: format, Level: level, StreamLevel: min(2, level), VolumeSize: "100"}
	t.form.suggested = dest
	t.initial = t.form.options
}
func (a *app) workspaceView() {
	v := &a.v
	t := a.activeTab()
	if t == nil || !v.listing() {
		return
	}
	v.TabID = t.id
	v.Saves = t.saves
	v.ReadOnly = t.locked || len(a.parents) > 0 || a.b.mountOnly
	v.FixedLock = len(a.parents) > 0 || a.b.mountOnly
	v.Dirty = t.unsaved()
	v.Options = nil
	if !v.ReadOnly {
		v.Options = &t.form.options
		v.CanAdd = a.sources == nil || len(a.files) > 0
	}
	if t.file == "" || !v.FixedLock {
		v.Title = t.title()
	}
}
func (a *app) tabTree() {
	t := a.activeTab()
	if t == nil || len(a.v.Tree) == 0 {
		return
	}
	rows := make([]nodeView, 0, len(a.v.Tree)+len(a.tabs)-1)
	for _, other := range a.tabs {
		r := nodeView{TabID: other.id, ID: -2000000 - other.id, Name: other.title(), Hint: other.file, Dirty: other.unsaved(), Indent: "indent0"}
		if other == t {
			active := a.v.Tree[0]
			active.TabID, active.Hint, active.Dirty = t.id, t.file, r.Dirty
			active.Focused = true
			if len(a.parents) == 0 {
				active.Name = r.Name
			}
			rows = append(rows, active)
			rows = append(rows, a.v.Tree[1:]...)
		} else {
			rows = append(rows, r)
		}
	}
	a.v.Tree = rows
}

// The caption switches workspaces. Only explicit New actions add another root.
func (a *app) showArchives() {
	if !a.v.listing() {
		return
	}
	if t := a.activeTab(); t != nil {
		if a.cfg.HideTree {
			a.act(command{Op: "pref", Text: "tree"})
		}
		a.rootAction(command{Op: "switchRoot", Index: t.id})
		return
	}
	for i := len(a.history.past) - 1; i >= 0; i-- {
		if t := a.tab(a.history.past[i].tabID); t != nil {
			a.rootAction(command{Op: "switchRoot", Index: t.id})
			return
		}
	}
	if len(a.tabs) > 0 {
		a.rootAction(command{Op: "switchRoot", Index: a.tabs[0].id})
		return
	}
	a.act(command{Op: "new"})
}

func (a *app) rootAction(c command) {
	if c.Index < 0 {
		c.Index = a.menuTab
	}
	t := a.tab(c.Index)
	if t == nil {
		return
	}
	if len(a.edit.copies) > 0 {
		a.review(func() { a.rootAction(c) })
		return
	}
	if c.Op == "closeRoot" {
		if t.unsaved() {
			a.ask(decision{Title: "放弃未保存的改动？", Detail: t.title(), Primary: "放弃并关闭"}, func(_ int, _ string) { a.closeTab(t) })
			return
		}
		a.closeTab(t)
		return
	}
	if c.Op == "renameRoot" {
		if t.locked {
			a.status("请先关闭此压缩包的只读开关", true)
			return
		}
		d := t.form
		ext := createFormats[d.options.Format]
		a.ask(decision{Title: "命名压缩包", Detail: "保存时使用新文件名，已有原包会保留。", Input: true, Name: stem(d.options.Destination), Primary: "确定"}, func(_ int, name string) {
			if !validLeaf(name) {
				a.status("请输入有效的文件名", true)
				return
			}
			d.options.Destination = filepath.Join(filepath.Dir(d.options.Destination), withExtension(name, ext))
			d.pinned = true
			a.treeRows()
		})
		return
	}
	if t == a.activeTab() && a.v.listing() {
		a.browse(rootID, true)
		return
	}
	if !a.v.listing() {
		return
	}
	p := t.last
	if p.screen == "" {
		p = location{screen: "list", file: t.file, tabID: t.id}
	}
	if t.file == "" {
		p.draft = t.form
		p.screen = "list"
	}
	// A tab activation is a new branch. Reuse history restoration so failed
	// opens, encrypted archives and lazy draft folders follow the same path.
	a.switchTo(p, nil)
}
func (a *app) closeTab(t *archiveTab) {
	pos := slices.Index(a.tabs, t)
	if pos < 0 {
		return
	}
	active := t == a.activeTab()
	if active {
		a.stop()
		if !a.worker.TryLock() {
			a.run("正在关闭压缩包…", func(ctx context.Context, _ progress) (func(), error) { return func() { a.closeTab(t) }, ctx.Err() })
			return
		}
		a.worker.Unlock()
		a.closeBooks()
	}
	// The draft may have been opened from an inner archive. Retire its
	// entire previous chain when the corresponding outer tab is closed.
	if s := a.sources; s != nil && s.previous.b != nil {
		outer := s.previous.b
		if len(s.parents) != 0 {
			outer = s.parents[0].b
		}
		if outer.tab == t {
			s.previous.b.Close()
			for i := len(s.parents) - 1; i >= 0; i-- {
				s.parents[i].b.Close()
			}
			s.previous, s.parents = archiveLevel{}, nil
			a.v.HasBook = false
		}
	}
	if a.adding == t {
		a.adding = nil
	}
	if a.history.draft == t.form {
		a.history.draft = nil
	}
	t.form.pastes.clear()
	t.clearCopies()
	t.base.Close()
	a.tabs = slices.Delete(a.tabs, pos, pos+1)
	match := func(p location) bool { return p.tabID == t.id || p.draft == t.form }
	a.history.past = slices.DeleteFunc(a.history.past, match)
	a.history.future = slices.DeleteFunc(a.history.future, match)
	if !active {
		a.treeRows()
		return
	}
	a.home()
	if len(a.tabs) > 0 {
		next := a.tabs[min(pos, len(a.tabs)-1)]
		p := next.last
		if p.screen == "" {
			p = location{screen: "list", file: next.file, tabID: next.id}
		}
		if next.file == "" {
			p.draft = next.form
		}
		a.switchTo(p, nil)
	}
}
func (a *app) toggleLock() {
	t := a.activeTab()
	if t == nil || !a.v.listing() || a.v.FixedLock {
		return
	}
	if len(a.edit.copies) > 0 {
		a.review(a.toggleLock)
		return
	}
	t.locked = !t.locked
	a.b.albumDir = ""
	t.confirmed = false
	a.treeRows()
	a.rows()
	if t.locked {
		a.status("只读 · 已暂停编辑", false)
	} else {
		a.status("已允许编辑 · Ctrl+S 保存压缩包", false)
	}
}
func (a *app) workspaceAction(c command) bool {
	switch c.Op {
	case "toggleLock":
		a.toggleLock()
	case "switchRoot", "renameRoot", "closeRoot":
		a.rootAction(c)
	case "enter":
		if c.Index >= 0 || a.b == nil || !a.b.local || len(a.selection) < 2 {
			return false
		}
		fallthrough
	case "openSelected":
		if a.b != nil && a.b.local {
			var paths []string
			for _, id := range a.order {
				if a.selection[id] && !a.b.items[id].dir && nestedArchive(a.b.items[id].name) {
					paths = append(paths, filepath.Join(a.b.file, a.b.items[id].name))
				}
			}
			if len(paths) == 0 {
				a.status("请选择压缩包", true)
			} else {
				a.openMany(paths, "")
			}
		}
	case "quit":
		if n := a.unsavedCount(); n > 0 {
			a.ask(decision{Title: "还有未保存的压缩包", Detail: fmt.Sprintf("%d 个压缩包的修改尚未保存。", n), Primary: "放弃并退出"}, func(_ int, _ string) { a.edit.exit = true })
		} else {
			a.edit.exit = true
		}
	default:
		return false
	}
	return true
}
func requiresWrite(op string) bool {
	switch op {
	case "newEmptyZip", "insert", "insertDir", "save", "replace", "rename", "delete", "paste", "removeSources", "remove", "add", "adddir", "pickSources", "browseSources", "chooseOutput":
		return true
	}
	return false
}
func (a *app) denyWrite() bool {
	if a.v.ReadOnly {
		a.status("此压缩包为只读，请先解锁", true)
		return true
	}
	return false
}

// Keep a bounded, deterministic sample of relative folder paths. Ignore a
// single enclosing release directory, e.g. project-1.0/src vs project-2/src.
func signature(b *book) []string {
	if b.tree == nil {
		return nil
	}
	root := b.tree.dirs[rootID]
	prefix := ""
	if len(root.dirs) == 1 && len(root.children) == 1 && len(b.tree.dirs[root.dirs[0]].dirs) > 0 {
		prefix = strings.TrimSuffix(b.items[root.dirs[0]].name, "/") + "/"
	}
	var sig []string
	for i := 0; i < len(b.items) && len(sig) < 256; i++ {
		if !b.items[i].dir {
			continue
		}
		n := strings.TrimSuffix(strings.TrimPrefix(b.items[i].name, prefix), "/")
		if n != "" && n+"/" != prefix {
			sig = append(sig, strings.ToLower(n))
		}
	}
	slices.Sort(sig)
	return slices.Compact(sig)
}
func similarity(a, b []string) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	common := 0
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch strings.Compare(a[i], b[j]) {
		case -1:
			i++
		case 1:
			j++
		default:
			common++
			i++
			j++
		}
	}
	return common * 100 / (len(a) + len(b) - common)
}
func (a *app) groupTab(t *archiveTab) {
	pos := slices.Index(a.tabs, t)
	best, near := 69, -1
	for i, other := range a.tabs[:pos] {
		if score := similarity(other.signature, t.signature); score >= best && score >= 70 {
			best = score
			near = i
		}
	}
	if near >= 0 && near+1 < pos {
		copy(a.tabs[near+2:pos+1], a.tabs[near+1:pos])
		a.tabs[near+1] = t
	}
}
func allArchives(paths []string) bool {
	if len(paths) < 2 {
		return false
	}
	for _, p := range paths {
		if !nestedArchive(p) {
			return false
		}
	}
	return true
}
func (a *app) openMany(paths []string, pw string) {
	if len(paths) == 0 {
		return
	}
	if len(paths) == 1 {
		a.open(paths[0], pw)
		return
	}
	if !allArchives(paths) {
		a.status("批量打开时请只选择压缩包", true)
		return
	}
	if len(a.edit.copies) > 0 {
		a.review(func() { a.openMany(paths, pw) })
		return
	}
	type result struct {
		file string
		sig  []string
	}
	a.showOpening(paths[0])
	a.run("正在读取压缩包目录…", func(ctx context.Context, notify progress) (func(), error) {
		var list []result
		var focus string
		var skipped []string
		seen := make(map[string]bool)
		for i, p := range paths {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			key := fileKey(p)
			if seen[key] {
				continue
			}
			seen[key] = true
			notify(int64(i+1), int64(len(paths)), p)
			b, err := openBook(ctx, p, pw)
			if err == nil {
				err = b.buildTree(ctx)
			}
			if err == nil {
				if focus == "" {
					focus = b.file
				}
				list = append(list, result{b.file, signature(b)})
			} else if needsPassword(err) {
				list = append(list, result{p, nil})
			} else {
				skipped = append(skipped, filepath.Base(p))
			}
			b.Close()
		}
		return func() {
			for _, r := range list {
				if a.tabAt(r.file) != nil {
					continue
				}
				t := a.newTab(r.file, &sourceDraft{pinned: true})
				t.signature = r.sig
				a.groupTab(t)
			}
			if len(list) > 0 {
				if focus == "" {
					focus = list[0].file
				}
				a.open(focus, pw)
			}
			if len(skipped) > 0 {
				a.batchNote = fmt.Sprintf("%d 个压缩包读取失败 · %s", len(skipped), skipped[0])
				if len(list) == 0 {
					if a.v.Opening {
						a.home()
					}
					a.status(a.batchNote, true)
					a.batchNote = ""
				}
			}
		}, ctx.Err()
	})
}
