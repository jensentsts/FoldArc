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

const workspaceTitle = "文件工作台"

// An inactive, clean archive keeps only a navigation bookmark and a small
// directory signature. Uncommitted edits retain their original reader.
type archiveTab struct {
	id                       int
	file                     string
	identity                 os.FileInfo
	volumes                  []string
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
	rootOrder       []int
	treeCopies      []treeCopy
	folders         []*folderRoot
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
	if t.dirty || t.hasSecret {
		return true
	}
	options := t.form.options
	// A generated destination follows the sources. Only an explicit change
	// of name or settings makes an otherwise empty draft worth preserving.
	if t.file == "" && !t.form.pinned && options.Destination == t.form.suggested {
		options.Destination = t.initial.Destination
	}
	return options != t.initial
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
	t := &archiveTab{id: a.serial, file: file, form: d, initial: d.options, locked: file != ""}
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
	t.volumes = b.volumePaths()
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
	v := &a.v
	if a.cfg.HideTree || !v.Vacant && (len(v.Tree) == 0 || t == nil && (!v.Local || len(a.folders) == 0 && len(a.tabs) == 0 && !a.cfg.hasShelves())) {
		return
	}
	// Inactive roots use a different ID range from disk.nodes and crumbs.
	rows := make([]nodeView, 0, len(v.Tree)+len(a.tabs)+len(a.folders))
	appendRoot := func(r nodeView, active bool) {
		if !active {
			rows = append(rows, r)
			return
		}
		n := v.Tree[0]
		n.TabID, n.Hint, n.Dirty, n.Focused = r.TabID, r.Hint, r.Dirty, true
		if len(a.parents) == 0 {
			n.Name = r.Name
			if r.TabID > shelfBase {
				n.Icon = r.Icon
				n.Thumb = ""
			}
		}
		rows = append(rows, n)
		rows = append(rows, v.Tree[1:]...)
	}
	roots := make([]nodeView, 0, len(a.tabs)+len(a.folders)+2)
	for _, other := range a.tabs {
		roots = append(roots, nodeView{TabID: other.id, ID: -4000000 - other.id, Name: other.title(), Hint: other.file, Dirty: other.unsaved(), Indent: "indent0"})
	}
	for _, f := range a.folders {
		roots = append(roots, nodeView{TabID: f.id, ID: -4000000 - f.id, Icon: "folder", Name: folderLabel(f.dir), Hint: f.dir, Indent: "indent0"})
	}
	providers := []int{clipID, stationID}
	if a.cfg.StationFirst {
		slices.Reverse(providers)
	}
	for id := len(shelves); id < a.cfg.providerCount(); id++ {
		if a.cfg.enabled(id) {
			providers = append(providers, id)
		}
	}
	for _, id := range providers {
		if f := a.shelfRoot(id); f != nil {
			m := a.cfg.provider(id)
			roots = append(roots, nodeView{TabID: f.id, ID: -4000000 - f.id, Icon: m.Icon, Name: m.Name, Hint: f.dir, Indent: "indent0"})
		}
	}
	for _, r := range a.orderedRoots(roots) {
		appendRoot(r, t != nil && t.id == r.TabID || r.TabID == v.FolderID)
	}
	if v.Local && v.FolderID == 0 {
		rows = append(rows, v.Tree...)
	}
	v.Tree = rows
}

func (a *app) emptyWorkspace() {
	a.stop()
	a.closeBooks()
	a.adding = nil
	// Give the shared list a real, empty tree, with no filesystem target
	// and no draft. Only New or an explicit file drop creates a tab.
	a.b = &book{kind: "workspace"}
	a.visit++
	a.list()
}

// Pinned folders and plugin shelves are local files with a workspace tree.
func (v *view) inWorkspace() bool {
	return v.listing() && (!v.Local || v.FolderID != 0)
}

// The caption switches workspaces. Only explicit New actions add another root.
func (a *app) showArchives() {
	if a.v.Vacant || !a.v.listing() && a.v.Screen != "home" {
		return
	}
	if t := a.activeTab(); t != nil {
		if a.cfg.HideTree {
			a.act(command{Op: "pref", Text: "tree"})
		}
		a.rootAction(command{Op: "switchRoot", Index: t.id})
		return
	}
	if !a.v.inWorkspace() {
		p := a.history.workspace
		switch {
		case p.screen == "workspace":
			a.switchTo(p, nil)
			return
		case p.folderID != 0:
			if f := a.containingFolder(p.file); f != nil && f.id == p.folderID {
				a.switchTo(p, nil)
				return
			}
		case a.tab(p.tabID) != nil:
			if len(p.members) != 0 {
				a.switchTo(p, nil)
			} else {
				a.rootAction(command{Op: "switchRoot", Index: p.tabID})
			}
			return
		}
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
	a.switchTo(location{screen: "workspace"}, nil)
}

func (a *app) rootAction(c command) {
	if c.Index < 0 {
		c.Index = a.menuTab
	}
	if len(a.edit.copies) > 0 {
		a.review(func() { a.rootAction(c) })
		return
	}
	if c.Index > shelfBase {
		if c.Op == "switchRoot" || c.Op == "folderHome" {
			a.openShelf(c.Index - shelfBase)
		}
		return
	}
	if f := a.folderRoot(c.Index); f != nil {
		a.folderAction(f, c.Op)
		return
	}
	t := a.tab(c.Index)
	if t == nil {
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
	if !a.v.listing() && a.v.Screen != "home" {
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
	// Retire the closed reader immediately. The next tab may still need
	// disk I/O or a password. Never publish Home as an intermediate frame.
	a.emptyWorkspace()
	if len(a.tabs) > 0 {
		next := a.tabs[min(pos, len(a.tabs)-1)]
		p := next.last
		if p.screen == "" {
			p = location{screen: "list", file: next.file, tabID: next.id}
		}
		if next.file == "" {
			p.draft = next.form
		} else {
			// Keep the root strip and the adjacent archive's own title even
			// when a slow volume or password prompt delays the actual rows.
			v := openingFrame(next.file)
			v.Visit, v.Tree = a.v.Visit, a.v.Tree
			for i := range v.Tree {
				if v.Tree[i].TabID == next.id {
					v.Tree[i].Active = true
					break
				}
			}
			a.v = v
		}
		a.history.moving = &journey{to: p, replace: true}
		a.resumeVisit()
	}
}
func (a *app) toggleLock() { a.requestLock("") }

func (a *app) requestLock(password string) {
	t := a.activeTab()
	if t == nil || !a.v.listing() || a.v.FixedLock {
		return
	}
	if len(a.edit.copies) > 0 {
		a.review(func() { a.requestLock(password) })
		return
	}
	if !t.locked && t.unsaved() {
		d := decision{Lock: true, Title: "切换为只读", Detail: t.title(), Primary: "保存", Secondary: "仅锁定", Other: "另存为…"}
		if t.file != "" {
			d.Secondary, d.CanHold = "放弃修改", true
		}
		a.ask(d, func(choice int, _ string) {
			if t != a.activeTab() || t.locked {
				return
			}
			switch choice {
			case 1, 3:
				if t.hasSecret && password == "" {
					a.status("请重新输入密码后再保存", true)
					return
				}
				if t.hasSecret && t.form.options.saveCommand(password).Password == "" {
					a.status("当前格式不支持密码，请更换格式或清空密码", true)
					return
				}
				if choice == 3 {
					if !a.chooseOutput() {
						return
					}
					a.treeRows()
					if t.file != "" && fileKey(t.form.options.Destination) == fileKey(t.file) {
						a.status("另存为请选择其他文件名", true)
						return
					}
				}
				a.act(command{Op: "save", Password: password, lockAfterSave: true})
			case 2:
				if t.file != "" {
					a.discardAndLock(t)
					return
				}
				fallthrough
			case 4:
				a.setLock(t, true)
				a.status("已锁定 · 未保存的更改保留至本次退出", false)
			}
		})
		return
	}
	a.setLock(t, !t.locked)
}

func (a *app) discardAndLock(t *archiveTab) {
	base := t.base
	if base == nil {
		base = a.b
	}
	dir := a.location().dir
	a.stop()
	// Wait for the last preview to release any staged file before removing it.
	a.run("正在恢复压缩包…", func(ctx context.Context, _ progress) (func(), error) {
		if err := base.unchanged(); err != nil {
			return nil, err
		}
		return func() {
			t.clearCopies()
			t.form.pastes.clear()
			t.base, t.pending, t.plan = nil, nil, changes{}
			t.locked, t.confirmed, t.dirty, t.hasSecret = true, false, false, false
			t.saves++ // Invalidate the previous form's password in both front ends.
			t.form = &sourceDraft{tab: t, pinned: true, options: t.initial, suggested: t.initial.Destination}
			base.albumDir = ""
			a.replaceVisible(base, dir)
			a.status("已放弃修改并切换为只读", false)
		}, ctx.Err()
	})
}

func (a *app) setLock(t *archiveTab, locked bool) {
	t.locked = locked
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
		a.requestLock(c.Password)
	case "moveRoot":
		a.moveRoot(c.Index, c.End, c.Mode == "after")
	case "treeDrop":
		a.dropSelectionOnTree()
	case "openFolderRoot":
		if a.v.listing() {
			if p := a.pick("folder", ""); len(p) > 0 {
				a.explore(p[0], "", "pin")
			}
		}
	case "pinFolder":
		if a.v.Local && !a.v.Collection && a.v.listing() {
			a.pinFolder(a.b.file)
			a.treeRows()
		}
	case "switchRoot", "renameRoot", "closeRoot", "removeFolderRoot", "folderHome":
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
					p := a.checkedLocal(a.b.items[id].name)
					if p == "" {
						return true
					}
					paths = append(paths, p)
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
	case "newEmptyZip", "newFile", "newFolder", "insert", "insertDir", "save", "replace", "rename", "delete", "paste", "removeSources", "remove", "add", "adddir", "pickSources", "browseSources", "chooseOutput":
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
		file    string
		sig     []string
		volumes []string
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
				list = append(list, result{b.file, signature(b), b.volumePaths()})
			} else if needsPassword(err) {
				list = append(list, result{file: p})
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
				t.volumes = r.volumes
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
					a.recoverOpening()
					a.status(a.batchNote, true)
					a.batchNote = ""
				}
			}
		}, ctx.Err()
	})
}
