package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
)

const recyclePath = "shell:RecycleBinFolder"
const pcPath = "shell:MyComputerFolder"

type shortcut struct {
	dir, label, icon string
}

type diskNavigation struct {
	volumes   []driveView
	shortcuts []shortcut
	folders   map[string]*folderBranch
	nodes     map[int]string
	pcClosed  bool

	places []string
	last   string
}

// Read only this level. Local entries identify actual files, never
// synthesized archive directories.
func readDirectory(ctx context.Context, dir string) (*book, error) {
	if dir == pcPath {
		b := &book{file: dir, kind: "folder", local: true}
		b.drives = scanDrives(ctx)
		return b, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := &book{file: dir, kind: "folder", local: true}
	if err = scanDirectory(ctx, f, b); err != nil {
		return nil, err
	}
	// buildDiskTree produces the photo index and display order together.
	b.flat = true
	return b, nil
}

func folderLabel(dir string) string {
	if dir == pcPath {
		return "此电脑"
	}
	if filepath.Dir(dir) == dir {
		return dir
	}
	return filepath.Base(dir)
}

// Prefer the exact list that supplied this draft, including its selection
// and filter. Shell-created drafts do not have a previous list.
func (a *app) browseSources() {
	if a.v.HasArchive && !a.v.ReadOnly {
		if len(a.edit.copies) > 0 {
			a.review(a.browseSources)
			return
		}
		a.adding = a.activeTab()
		a.explore(filepath.Dir(a.b.outputFile()), "", "start")
		return
	}
	if a.sources == nil {
		return
	}
	a.sources.draft.result, a.v.Result = "", ""
	if prev := a.sources.previous.b; prev != nil && prev.local {
		a.act(command{Op: "list"})
		return
	}
	dir := a.disk.last
	if len(a.files) > 0 {
		for _, f := range a.files {
			if _, temp := a.pasted[f]; !temp {
				dir = filepath.Dir(f)
				break
			}
		}
	}
	if dir == "" {
		if runtime.GOOS == "windows" {
			dir = pcPath
		} else {
			var err error
			dir, err = os.UserHomeDir()
			if err != nil {
				a.status(err.Error(), true)
				return
			}
		}
	}
	a.explore(dir, "", "start")
}

func (a *app) managerStart() {
	if runtime.GOOS == "windows" {
		a.explore(pcPath, "", "start")
		return
	}
	dir, err := os.UserHomeDir()
	if err != nil {
		a.status(err.Error(), true)
		return
	}
	a.explore(dir, "", "start")
}

func (a *app) showManager() {
	if !a.v.inWorkspace() || a.v.Settings != 0 {
		return
	}
	p := a.history.manager
	if !p.local || a.containingFolder(p.file) != nil {
		a.managerStart()
		return
	}
	// Re-read the directory before restoring selection by name. The draft
	// may still hold an older listing, or the drive may have been removed.
	a.exploreThen(p.file, "", "manager", func() { a.restoreRows(p, nil) })
}

func (a *app) fileManager(op string) {
	b := a.b
	if op == "explore" {
		if runtime.GOOS == "windows" && a.v.Screen == "home" {
			a.managerStart()
			return
		}
		folder, err := os.UserHomeDir()
		if a.disk.last != "" {
			folder = a.disk.last
			err = nil
		}
		if b != nil {
			folder = b.outputFile()
			if b.kind != "folder" {
				folder = filepath.Dir(folder)
			}
			err = nil
		}
		if err != nil {
			a.status(err.Error(), true)
			return
		}
		a.explore(folder, "", "start")
		return
	}
	if b == nil || !b.local || a.v.Screen != "list" {
		return
	}
	switch op {
	case "systemFolder":
		target := b.file
		if drive := a.v.pickedVolume(); drive != "" {
			target = drive
		}
		if err := launch(target); err != nil {
			a.status(err.Error(), true)
		}
	case "refreshDir":
		a.explore(b.file, "", "refresh")
	case "packSelection", "joinDraft":
		if a.hasReferences() {
			a.transferToWorkspace(op)
			return
		}
		var inputs []string
		for _, id := range a.order {
			if a.selection[id] {
				inputs = append(inputs, filepath.Join(b.file, b.items[id].name))
			}
		}
		a.useInputs(op, inputs)
	}
}

func (a *app) useInputs(op string, inputs []string) {
	if op == "joinDraft" {
		if a.adding != nil {
			a.switchTo(a.adding.last, inputs)
		} else if d := a.history.draft; d != nil && !d.tab.locked && d.result == "" {
			a.joinSources(d, inputs)
		}
	} else if len(inputs) > 0 {
		a.stage(inputs)
	}
}

func (a *app) explore(dir, focus, op string) {
	a.exploreThen(dir, focus, op, nil)
}

func (a *app) exploreThen(dir, focus, op string, done func()) {
	if len(a.edit.copies) > 0 {
		a.review(func() { a.explore(dir, focus, op) })
		return
	}
	// Publish a list shell before the first paint of a directory launch.
	if a.b == nil && a.v.Screen == "home" && a.v.Settings == 0 {
		a.showOpening(dir)
		if a.v.Opening {
			a.v.Local, a.v.HasArchive = true, false
			a.v.Title, a.v.Kind = folderLabel(dir), "本地文件"
			a.v.Crumbs[0].Name = a.v.Title
		}
	}
	old := a.b
	// Only explicit folder opens from an archive attach a new root. Walking a
	// subfolder, going up or restoring history must not create more roots.
	pin := op == "pin" || old != nil && !old.local && (op == "address" || op == "dir")
	shortcuts := a.disk.shortcuts
	picked := a.v.pickedVolume()
	cfg := a.cfg
	a.run("正在读取目录…", func(ctx context.Context, _ progress) (func(), error) {
		var err error
		if dir != pcPath {
			dir, err = filepath.Abs(dir)
		}
		if err != nil {
			return nil, err
		}
		if op == "address" && dir == pcPath {
			op = "dir"
		}
		if op == "address" {
			info, err := os.Stat(dir)
			if err != nil {
				if input := archiveAncestor(dir); input != nil {
					return func() { a.openInput(input, "") }, nil
				}
				return nil, err
			}
			if !info.IsDir() {
				if !info.Mode().IsRegular() {
					return nil, errors.New("路径无效")
				}
				if nestedArchive(dir) {
					return func() { a.open(dir, "") }, nil
				}
				dir, focus = filepath.Dir(dir), filepath.Base(dir)
			}
			op = "dir"
		}
		b, err := readDirectory(ctx, dir)
		if err != nil && op == "manager" && ctx.Err() == nil {
			return a.managerStart, nil
		}
		if err != nil {
			return nil, err
		}
		b.managerDrop = op == "managerDrop" || op == "refresh" && old != nil && old.managerDrop
		if s, ok := cfg.shelfAt(dir); ok && fileKey(s.files) == fileKey(dir) {
			if b.managerDrop {
				return nil, errors.New("请从工作台打开此插件")
			}
			if err = s.load(ctx, b); err != nil {
				return nil, err
			}
			if old != nil && old.shelf != nil && op == "refresh" {
				b.shelf.days, b.shelf.kind = old.shelf.days, old.shelf.kind
			}
		}
		if err = b.buildTree(ctx); err != nil {
			return nil, err
		}
		if shortcuts == nil || op == "refresh" {
			shortcuts = folderShortcuts()
		}
		return func() {
			d := &a.disk
			d.shortcuts = shortcuts
			if dir == pcPath {
				d.volumes = b.drives
			} else if op == "refresh" {
				d.volumes = nil
			}
			if op != "refresh" && (op != "archive" || len(a.history.past) > 0) && (a.v.Screen != "list" || old == nil || !old.local || old.file != dir) {
				a.remember()
			}
			if old != nil && old.local && old.file != dir && filepath.Dir(old.file) == dir && focus == "" {
				focus = filepath.Base(old.file)
			}
			if pin && focus == "" && (op == "pin" || a.containingFolder(dir) == nil) {
				a.pinFolder(dir)
			}
			if root := a.containingFolder(dir); root != nil && !b.managerDrop {
				d.rememberBelow(b, root.dir)
			} else {
				d.last = dir
				if dir == pcPath {
					d.pcClosed = false
				} else {
					d.remember(b)
				}
			}
			query, sortBy, descending := a.query, a.sortBy, a.descending
			top := a.nav.top
			a.closeBooks()
			a.initNav()
			a.b = b
			a.visit++
			a.sortBy, a.descending = "", false
			if op == "refresh" && old != nil && old.local && fileKey(old.file) == fileKey(dir) {
				a.sortBy, a.descending = sortBy, descending
				if focus != "" || dir == pcPath || done != nil {
					a.query = query
				}
			}
			a.page, a.pos, a.current = 0, 0, nil
			a.cache = frames{}
			settings := a.v.Settings
			a.list()
			if op == "refresh" && dir == pcPath {
				a.restoreDrive(picked)
			} else if done != nil && op == "refresh" && focus == "" && top > 0 && len(a.order) > 0 && old != nil && fileKey(old.file) == fileKey(dir) {
				// Keep the visible neighborhood after file operations, including
				// in icon mode where a row spans several entries.
				a.nav.top = min(top, len(a.order)-1)
				a.nav.offset = a.windowStart(a.nav.top - a.rowCapacity()/4)
				a.page = a.nav.offset / pageSize
				a.renderRows(true)
				a.v.ScrollRow = a.nav.top
			}
			if op == "refresh" && settings == 6 {
				a.v.Settings = 6
				a.pluginPanel()
			}
			if a.history.moving != nil {
				a.resumeVisit()
				return
			}
			if focus != "" {
				for i, id := range a.order {
					if b.items[id].name != focus {
						continue
					}
					a.nav.offset = min(max(0, i-10), max(0, len(a.order)-pageSize))
					if nestedArchive(focus) {
						a.nav.reenter = id + 1
					}
					a.selectEntries(command{Op: "select", Index: id})
					a.treeRows()
					break
				}
			}
			if done != nil {
				done()
			}
		}, nil
	})
}

// Directories are read lazily. A partial sum would imply their contents
// were included in the total.
func (a *app) localSelectionSize() int64 {
	if a.b.shelf == nil && a.b.tree != nil && len(a.selection) == len(a.b.items) {
		if len(a.b.tree.dirs[rootID].dirs) > 0 {
			return -1
		}
		return a.b.total
	}
	var n int64
	for id := range a.selection {
		e := a.b.items[id]
		if e.dir && a.b.shelf == nil {
			return -1
		}
		n += e.size
	}
	return n
}

func (a *app) localRows() {
	v, b, d := &a.v, a.b, &a.disk
	v.CanUp = b.file != pcPath
	v.Computer = b.file == pcPath
	var top string
	if v.FolderID > shelfBase {
		v.Shelf = v.FolderID - shelfBase
		top = a.folderRoot(v.FolderID).dir
		if p := b.shelf; p != nil {
			v.ShelfTop = true
			v.CanUp = a.query != ""
			v.Title = a.cfg.provider(v.Shelf).Name
			v.Kind = v.Title
			v.ShelfUsage = p.usage
			v.ShelfDays = p.days
			v.ShelfKind = p.kind
			v.Description = fmt.Sprintf("%d 项", len(b.items))
			if len(a.order) != len(b.items) {
				v.Description = fmt.Sprintf("%d / %d 项", len(a.order), len(b.items))
			}
		}
	}
	if v.Computer {
		v.CanUp = a.query != ""
		picked := v.pickedVolume()
		v.Drives = a.displayDrives(b.drives)
		v.selectVolume(picked)
	}

	v.MoreDirs = false
	d.places = nil
	place := func(p string) int {
		if p == b.file {
			return rootID
		}
		i := slices.Index(d.places, p)
		if i < 0 {
			i = len(d.places)
			d.places = append(d.places, p)
		}
		return -2 - i
	}
	if v.Computer {
		v.Crumbs = []nodeView{{ID: rootID, Name: a.translate("此电脑"), Icon: "pc", Active: true}}
		if !a.cfg.HideTree {
			v.Tree = a.folderRows("")
		}
		return
	}
	for p := b.file; ; p = filepath.Dir(p) {
		v.Crumbs = append(v.Crumbs, nodeView{ID: place(p), Name: folderLabel(p), Active: p == b.file})
		if top != "" && fileKey(top) == fileKey(p) {
			v.Crumbs[len(v.Crumbs)-1].Name = a.cfg.provider(v.Shelf).Name
			break
		}
		if p == filepath.Dir(p) {
			if len(p) == 3 && p[1] == ':' {
				v.Crumbs[len(v.Crumbs)-1].Icon = "drive"
			}
			break
		}
	}
	slices.Reverse(v.Crumbs)
	if a.cfg.HideTree {
		return
	}
	v.Tree = a.folderRows(b.file)

}

func (a *app) navigateDisk(c command) bool {
	d, b := &a.disk, a.b
	switch c.Op {
	case "up":
		if a.query != "" {
			a.browse(rootID, false)
		} else if a.v.ShelfTop {
			return true
		} else if up := filepath.Dir(b.file); up != b.file {
			a.explore(up, "", c.Op)
		} else if b.file != pcPath {
			a.explore(pcPath, "", "up")
		}
	case "dir":
		if b.file == pcPath && c.Index >= 0 && c.Index < len(a.v.Drives) {
			a.explore(a.v.Drives[c.Index].Name, "", "dir")
			return true
		}
		if c.Index == rootID {
			a.browse(rootID, false)
		} else if c.Index <= -2 && c.Index >= -1-len(d.places) {
			a.explore(d.places[-2-c.Index], "", c.Op)
		} else if c.Index >= 0 && c.Index < len(b.items) && b.items[c.Index].dir {
			a.enterLocal(c.Index)
		}
	default:
		return false
	}
	return true
}

func (a *app) enterLocal(id int) {
	b := a.b
	if id < 0 || id >= len(b.items) {
		return
	}
	e := b.items[id]
	p := a.checkedLocal(e.name)
	if p == "" {
		return
	}
	switch {
	case e.dir:
		a.explore(p, "", "enter")
	case localProgram(e.name):
		a.launchProgram(p, e.size)
	case nestedArchive(e.name):
		a.open(p, "")
	case canChooseEditor(e.name):
		if err := openAssociated(p, false, a.edit.launch, a.edit.choose); err != nil {
			a.status(err.Error(), !errors.Is(err, errOpenCanceled))
		}
	default:
		a.status("请在系统文件管理器中打开此文件", false)
	}
}
