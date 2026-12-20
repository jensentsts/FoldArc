package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
)

// Keep identifiers only. In particular, history must not keep open archive
// readers, passwords, preview buffers or clipboard snapshots alive.
type location struct {
	visit                                         uint64 // identify the page covered by a settings overlay
	folderID, shelfDays, shelfKind                int
	tabID                                         int
	screen, file, dir, query, sort, photo, anchor string
	places                                        locationSelection
	scroll                                        float64
	local, descending                             bool
	settings, top                                 int
	members, folders                              []string
	selected                                      map[string]bool
	draft                                         *sourceDraft
}

type journey struct {
	branch   bool
	replace  bool // closing a tab must not push its placeholder into history
	inputs   []string
	from, to location
	forward  bool
}

type navigationHistory struct {
	manager, workspace location
	past, future       []location
	draft              *sourceDraft
	moving             *journey
	position           int
	launching          bool
}

func (a *app) itemKey(id int) string {
	if a.sources != nil {
		return a.sources.paths[id]
	}
	return a.b.items[id].name
}

func (a *app) location() location {
	p := location{screen: a.v.Screen, settings: a.v.Settings, visit: a.v.Visit}
	if a.v.Vacant && p.settings == 0 {
		return location{screen: "workspace", visit: a.v.Visit}
	}
	if a.v.Opening {
		return location{screen: "home"}
	}
	if p.settings != 0 || p.screen == "home" || a.b == nil {
		return p
	}
	if t := a.activeTab(); t != nil {
		p.tabID = t.id
	}
	p.file, p.local = a.b.outputFile(), a.b.local
	p.folderID, p.shelfDays, p.shelfKind = a.v.FolderID, a.v.ShelfDays, a.v.ShelfKind
	p.places = a.v.rememberLocations()
	p.scroll = a.nav.scroll
	p.query, p.sort, p.descending = a.query, a.sortBy, a.descending
	p.top = max(a.nav.offset, a.nav.top)
	for _, l := range a.parents {
		p.members = append(p.members, l.b.items[l.member].name)
	}
	if a.sources != nil {
		p.draft = a.sources.draft
		for id := a.nav.dir; id != rootID; id = a.b.tree.parents[id] {
			p.folders = append(p.folders, a.itemKey(id))
		}
		slices.Reverse(p.folders)
	} else if a.nav.dir != rootID {
		p.dir = a.itemKey(a.nav.dir)
	}
	if p.screen == "gallery" && a.pos < len(a.b.photos) {
		p.photo = a.itemKey(a.b.photos[a.pos])
	}
	if a.selection[a.anchor] {
		p.anchor = a.itemKey(a.anchor)
	}
	// Bound the cost of navigating after selecting a very large directory.
	if n := len(a.selection); n > 0 && n <= 512 {
		p.selected = make(map[string]bool, n)
		for id := range a.selection {
			p.selected[a.itemKey(id)] = true
		}
	}
	return p
}

func (a *app) historyFlags() {
	h := &a.history
	a.v.CanBack = len(h.past) > 0 || a.v.Screen == "list" && a.b != nil && a.b.kind != "folder" && !a.v.Vacant
	a.v.CanForward = len(h.future) > 0 || a.v.Screen == "list" && a.nav.reenter != 0 && a.v.Settings == 0
	a.v.HistoryPos = h.position
	a.v.HasDraft = a.adding != nil || h.draft != nil && !h.draft.tab.locked && h.draft.result == "" && a.sources == nil
}

// Called immediately before a successful transition, never on an attempted
// open, a refresh, or a selection change. A new branch replaces forward only.
func (a *app) remember() {
	h := &a.history
	if h.moving != nil {
		return
	}
	if h.launching {
		h.launching = false
		return
	}
	if len(h.past) >= 128 {
		h.past = slices.Delete(h.past, 0, 1)
	}
	p := a.location()
	a.bookmark(p)
	h.past = append(h.past, p)
	h.future = nil
	h.position++
	a.nav.reenter = 0
}

func (a *app) switchTo(p location, inputs []string) {
	from := a.location()
	a.bookmark(from)
	a.history.moving = &journey{from: from, to: p, forward: true, branch: true, inputs: inputs}
	a.resumeVisit()
}
func (a *app) travel(forward bool) {
	h := &a.history
	if h.moving != nil {
		return
	}
	stack := h.past
	if forward {
		stack = h.future
	}
	if len(stack) == 0 {
		if a.v.Screen == "list" {
			if forward && a.nav.reenter > 0 {
				if a.b.local {
					a.enterLocal(a.nav.reenter - 1)
				} else {
					a.openMember(a.nav.reenter - 1)
				}
			} else if !forward && a.v.CanBack {
				a.upFromRoot()
			}
		}
		return
	}
	to := stack[len(stack)-1]
	if len(a.edit.copies) > 0 && a.v.Settings == 0 && to.settings == 0 {
		a.review(func() { a.travel(forward) })
		return
	}
	from := a.location()
	a.bookmark(from)
	h.moving = &journey{from: from, to: to, forward: forward}
	a.resumeVisit()
}

// A deleted target must not block access to the rest of the stack. Other
// failures (in particular password prompts and cancellation) are retryable.
func (a *app) abortVisit(err error) {
	h := &a.history
	if h.moving != nil && !h.moving.branch && !h.moving.replace && errors.Is(err, os.ErrNotExist) {
		src := &h.past
		if h.moving.forward {
			src = &h.future
		}
		*src = slices.Delete(*src, len(*src)-1, len(*src))
		a.historyFlags()
	}
	h.moving = nil
	h.launching = false
}

// Commit only after the target is ready, including any asynchronous reads
// or password retries. Reuse the existing book while it is still open.
func (a *app) resumeVisit() {
	h := &a.history
	move := h.moving
	p := move.to
	// Dismiss an overlay in place only when it still covers the requested
	// page. Opening a file from Settings can change the underlying document.
	covered := p.visit == a.v.Visit && (p.screen == a.v.Screen || p.screen == "workspace" && a.v.Vacant)
	if move.from.settings != 0 || p.settings != 0 {
		a.noticeID, a.changeID = 0, 0
	}
	switch {
	case p.settings != 0 || move.from.settings != 0 && covered:
		a.v.Settings = p.settings
		if p.settings == 4 || p.settings == 6 {
			a.pluginPanel()
		}
	case p.screen == "workspace":
		a.emptyWorkspace()
	case p.screen == "home":
		a.stop()
		a.home()
	default:
		if !a.restoreBook(p) {
			return
		}
		if p.local && p.anchor == "" && len(p.selected) == 0 && filepath.Dir(move.from.file) == p.file {
			p.anchor = filepath.Base(move.from.file)
		}
		a.restoreRows(p, a.resumeVisit)
		if a.v.Busy {
			return
		}
	}
	a.v.Settings = p.settings
	if move.replace {
		h.moving = nil
		a.historyFlags()
		a.revision++
		return
	}
	src, dst := &h.past, &h.future
	if move.forward {
		src, dst = dst, src
		h.position++
	} else {
		h.position--
	}
	if move.branch {
		*src = nil
	} else {
		*src = slices.Delete(*src, len(*src)-1, len(*src))
	}
	if len(*dst) >= 128 {
		*dst = slices.Delete(*dst, 0, 1)
	}
	*dst = append(*dst, move.from)
	h.moving = nil
	a.historyFlags()
	a.revision++
	if len(move.inputs) > 0 && a.v.TabID == p.tabID {
		a.addToBook(move.inputs)
	}
}

func (a *app) restoreBook(p location) bool {
	if p.draft != nil {
		if a.sources == nil || a.sources.draft != p.draft {
			a.leaveSources()
			a.startDraft(p.draft)
			a.loadSources()
		}
		return true
	}
	b := a.b
	if a.sources != nil {
		b = a.sources.previous.b
	}
	if b == nil || b.local != p.local || b.outputFile() != p.file {
		if p.local {
			a.explore(p.file, "", "history")
		} else {
			a.openInput(&archiveInput{file: p.file, member: -1}, "")
		}
		return false
	}
	if a.sources != nil || a.v.Screen != "list" {
		a.list()
	}
	common := 0
	for common < min(len(a.parents), len(p.members)) {
		l := a.parents[common]
		if l.b.items[l.member].name != p.members[common] {
			break
		}
		common++
	}
	if common < len(a.parents) {
		a.returnTo(common)
		return false
	}
	if common < len(p.members) {
		for i, e := range a.b.items {
			if !e.dir && e.name == p.members[common] {
				a.openMember(i)
				return false
			}
		}
		a.abortVisit(os.ErrNotExist)
		a.status("找不到包内压缩包", true)
		return false
	}
	return true
}

func (a *app) restoreRows(p location, resume func()) {
	dir := rootID
	if p.draft != nil {
		for _, folder := range p.folders {
			id := rootID
			for _, child := range a.b.tree.dirs[dir].dirs {
				if a.itemKey(child) == folder {
					id = child
					break
				}
			}
			if id == rootID {
				break
			}
			if !a.loadSourceChildren(id, resume) {
				return
			}
			dir = id
		}
	} else if p.dir != "" {
		if id, ok := a.findFolder(p.dir); ok {
			dir = id
		}
	}
	reorder := a.order == nil || a.nav.dir != dir || a.query != p.query || a.sortBy != p.sort || a.descending != p.descending
	if s := a.b.shelf; s != nil && (s.days != p.shelfDays || s.kind != p.shelfKind) {
		s.days, s.kind = p.shelfDays, p.shelfKind
		reorder = true
	}
	a.nav.dir, a.nav.reenter = dir, 0
	if a.v.Failed {
		a.status("就绪", false)
	}
	for id := dir; id != rootID; id = a.b.tree.parents[id] {
		a.nav.expanded[id] = true
	}
	a.query, a.sortBy, a.descending = p.query, p.sort, p.descending
	a.anchor = -1
	a.resetSelection()
	a.visit++
	a.v.Visit = a.visit
	if reorder {
		a.orderEntries()
	}
	a.treeRows()
	if p.anchor != "" || len(p.selected) != 0 {
		for _, id := range a.order {
			name := a.itemKey(id)
			if name == p.anchor || p.selected[name] {
				a.selection[id] = true
				if name == p.anchor {
					a.anchor = id
				}
			}
		}
	}
	a.nav.top = min(p.top, max(0, len(a.order)-1))
	a.nav.scroll = p.scroll
	a.nav.offset = a.windowStart(a.nav.top - 10)
	a.rows()
	a.v.ScrollRow = a.nav.top
	a.v.ScrollDIP = a.nav.scroll
	if a.v.Collection {
		a.v.restoreLocations(p.places)
		a.nav.top = min(p.top, max(0, len(a.v.Locations)-1))
		a.v.ScrollRow = a.nav.top
		a.selectionSummary()
	}
	a.refreshPreview()
	if p.screen == "gallery" {
		for pos, id := range a.b.photos {
			if a.itemKey(id) == p.photo {
				a.show(pos)
				break
			}
		}
	}
}
