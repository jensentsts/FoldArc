package main

import (
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"time"
)

const panePageSize = 64
const maxManagerTabs = 8

type paneItem struct {
	ID           int
	Title        string
	Active, Peer bool
	Icon         string
	Part         int // 1 and 2 are the two consecutive halves of a group
	Stacked      bool
}
type paneRow struct {
	row
	Dir, Selected bool
}
type paneContents struct {
	Collection, CanUp, AllSelected, SortDescending bool
	SortKey, Query                                 string
	Selected, Offset                               int
	Locations                                      []locationTile
	Local                                          bool
}

type paneView struct {
	Ratio                          int
	PeerID                         int
	PeerView                       paneContents
	PeerScroll                     float64
	Open, Split, PeerLeft, Stacked bool
	Items                          []paneItem
	PeerSide, PeerTitle            string
	PeerRows                       []paneRow
	PeerPage, PeerPages            int
}

// Park only names and metadata. Readers, preview workers, drafts and file
// operations always belong to the live engine.
type paneEntry struct {
	name     string
	picture  bool
	dir      bool
	bytes    int64
	modified time.Time
}
type managerTab struct {
	quickLook    bool
	id           int
	at           location
	past, future []location
	position     int
	entries      []paneEntry
	locations    []locationTile
	page         int
}
type managerPanes struct {
	tabs   []*managerTab
	active *managerTab
	serial int
	groups []panePair
}

// Groups bind two stable tab identities, independently of which one is
// currently being browsed. First means left in a row and top in a column.
type panePair struct {
	first, second *managerTab
	stacked       bool
	ratio         int // Left/top share in thousandths, independent of the focused tab.
}

func (p *managerPanes) pair(t *managerTab) panePair {
	for _, pair := range p.groups {
		if pair.first == t || pair.second == t {
			return pair
		}
	}
	return panePair{}
}

func (p *managerPanes) peerTab() *managerTab {
	pair := p.pair(p.active)
	if pair.first == p.active {
		return pair.second
	}
	return pair.first
}

func (p *managerPanes) peerFirst() bool {
	return p.active != nil && p.pair(p.active).second == p.active
}

func (p *managerPanes) peerSide() string {
	pair := p.pair(p.active)
	if pair.first == nil {
		return ""
	}
	if pair.stacked {
		if pair.second == p.active {
			return "Top"
		}
		return "Bottom"
	}
	if pair.second == p.active {
		return "Left"
	}
	return "Right"
}

func (p *managerPanes) detach(t *managerTab) {
	p.groups = slices.DeleteFunc(p.groups, func(pair panePair) bool { return pair.first == t || pair.second == t })
}

func (p *managerPanes) bind(t, other *managerTab, side string) {
	p.detach(t)
	p.detach(other)
	if side == "right" || side == "bottom" {
		t, other = other, t
	}
	p.groups = append(p.groups, panePair{first: t, second: other, stacked: side == "top" || side == "bottom", ratio: 500})
	// Keep the same order when ungrouping and when cycling with Ctrl+Tab.
	i, j := slices.Index(p.tabs, t), slices.Index(p.tabs, other)
	if i > j {
		i, j = j, i
	}
	copy(p.tabs[i+2:j+1], p.tabs[i+1:j])
	p.tabs[i], p.tabs[i+1] = t, other
}

// move inserts at a gap in the original strip. Split partners travel as one
// unit and may not be separated by an incoming tab.
func (p *managerPanes) move(t *managerTab, gap int) {
	if t == nil || gap < 0 || gap > len(p.tabs) {
		return
	}
	if gap < len(p.tabs) && p.pair(p.tabs[gap]).second == p.tabs[gap] {
		return
	}
	first, n := t, 1
	if group := p.pair(t); group.first != nil {
		first, n = group.first, 2
	}
	from := slices.Index(p.tabs, first)
	if from < 0 || gap >= from && gap <= from+n {
		return
	}
	unit := slices.Clone(p.tabs[from : from+n])
	p.tabs = slices.Delete(p.tabs, from, from+n)
	if gap > from {
		gap -= n
	}
	p.tabs = slices.Insert(p.tabs, gap, unit...)
}

func (a *app) managerVisible() bool {
	return a.v.listing() && a.v.Local && !a.v.inWorkspace() && !a.v.Opening && a.b != nil && a.b.local && a.b.shelf == nil && a.sources == nil
}

func (p *managerPanes) add(at location) *managerTab {
	p.serial++
	t := &managerTab{id: p.serial, at: at}
	p.tabs = append(p.tabs, t)
	return t
}
func (p *managerPanes) init() {
	if p.active == nil {
		p.active = p.add(location{})
	}
}

func (a *app) tabSnapshot(id int) (managerTab, bool) {
	for _, t := range a.panes.tabs {
		if t.id == id {
			if t == a.panes.active {
				return a.liveTab(), true
			}
			return *t, true
		}
	}
	return managerTab{}, false
}

func (a *app) liveTab() managerTab {
	h := &a.history
	t := managerTab{id: a.panes.active.id, quickLook: a.panes.active.quickLook, at: a.location(), past: h.past, future: h.future, position: h.position}
	// The history stack bounds selections, but a live tab must retain all.
	if len(a.selection) > 512 {
		t.at.selected = make(map[string]bool, len(a.selection))
		for id := range a.selection {
			t.at.selected[a.itemKey(id)] = true
		}
	}
	return t
}

func (a *app) parkPane() managerTab {
	t := a.liveTab()
	if a.v.Collection {
		t.locations = slices.Clone(a.v.Locations)
		for _, d := range t.locations {
			t.entries = append(t.entries, paneEntry{name: d.Name, dir: true})
		}
		return t
	}
	t.entries = make([]paneEntry, len(a.order))
	for i, id := range a.order {
		e := &a.b.items[id]
		t.entries[i] = paneEntry{name: e.name, dir: e.dir, bytes: e.size, modified: e.mod, picture: e.picture}
	}
	t.page = min(t.at.top/panePageSize, max(0, len(t.entries)-1)/panePageSize)
	return t
}

func (a *app) tabLocation(t *managerTab) string {
	if t == a.panes.active {
		return a.b.file
	}
	return t.at.file
}

func (a *app) paneModel() paneView {
	v := paneView{Open: a.managerVisible(), Items: []paneItem{}, PeerRows: []paneRow{}}
	if !v.Open {
		return v
	}
	p := &a.panes
	p.init()
	for _, t := range p.tabs {
		path := a.tabLocation(t)
		pair := p.pair(t)
		part := 0
		if t == pair.first {
			part = 1
		} else if t == pair.second {
			part = 2
		}
		v.Items = append(v.Items, paneItem{ID: t.id, Title: folderLabel(path), Icon: describeLocation(path).displayIcon(), Active: t == p.active, Peer: t == p.peerTab(), Part: part, Stacked: pair.stacked})
	}
	t := p.peerTab()
	if t == nil {
		return v
	}
	v.Split, v.PeerLeft, v.PeerTitle = true, p.peerFirst(), t.at.file
	v.PeerID, v.PeerSide = t.id, p.peerSide()
	group := p.pair(p.active)
	v.Stacked, v.Ratio = group.stacked, group.ratio
	v.PeerScroll = t.at.scroll
	at := t.at
	content := &v.PeerView
	content.Local = true
	content.Collection = describeLocation(at.file).collection()
	content.CanUp = !content.Collection
	content.Query = at.query
	content.SortKey, content.SortDescending = at.sort, at.descending
	if content.SortKey == "" {
		content.SortKey = "name"
	}
	if content.Collection {
		v.PeerTitle = folderLabel(at.file)
		content.Locations = slices.Clone(t.locations)
		for i, d := range content.Locations {
			content.Locations[i].ID = i
			content.Locations[i].Picked = at.places.paths[d.Name]
			v.PeerRows = append(v.PeerRows, paneRow{row: row{ID: i + 1, Name: d.Title, Icon: "drive", Size: d.Info}, Dir: true, Selected: content.Locations[i].Picked})
		}
		return v
	}
	v.PeerPage, v.PeerPages = t.page+1, max(1, (len(t.entries)+panePageSize-1)/panePageSize)
	content.Offset = t.page * panePageSize
	content.Selected = len(at.selected)
	content.AllSelected = content.Selected > 0 && content.Selected == len(t.entries)
	for i := content.Offset; i < min(len(t.entries), content.Offset+panePageSize); i++ {
		e := t.entries[i]
		r := describeRow(i+1, entry{name: e.name, dir: e.dir, disk: true, picture: e.picture, size: e.bytes, mod: e.modified}, at.query != "", true, true)
		selected := at.selected[e.name]
		if selected {
			r.Mark = "✓"
		}
		v.PeerRows = append(v.PeerRows, paneRow{row: r, Dir: e.dir, Selected: selected})
	}
	return v
}

// Only the visible, bounded window of rows participates in model comparison.
func (v *paneView) changed(old *paneView) bool {
	if v.Open != old.Open || v.Split != old.Split || !slices.Equal(v.Items, old.Items) {
		return true
	}
	return v.Split && !reflect.DeepEqual(v, old)
}

func (p *managerPanes) remove(t *managerTab) {
	p.detach(t)
	p.tabs = slices.DeleteFunc(p.tabs, func(x *managerTab) bool { return x == t })
}

// A queued event belongs to the tab that drew the control. It must never
// run in a different folder if focus or the split changes during a read.
func (a *app) routeTabCommand(c command) {
	peer := a.panes.peerTab()
	if peer == nil || peer.id != c.TabID || a.v.Dialog != nil || a.edit.exit {
		return
	}
	c.TabID = 0
	switch c.Op {
	case "all", "none", "sort", "focusParent":
		a.changePane(command{Op: "paneActivate"}, func() {
			if a.panes.active == peer {
				a.act(c)
			}
		})
	case "panePick", "paneOpen", "paneUp", "paneActivate", "panePrev", "paneNext":
		a.act(c)
	}
}

func (a *app) paneAction(c command) {
	a.changePane(c, nil)
}

func (a *app) changePane(c command, after func()) {
	if !a.managerVisible() || a.v.Settings != 0 || a.history.moving != nil || len(a.edit.copies) > 0 || a.v.Editing != 0 {
		return
	}
	p := &a.panes
	p.init()
	var target *managerTab
	for _, t := range p.tabs {
		if t.id == c.Index {
			target = t
			break
		}
	}
	peer := p.peerTab()
	var open *paneEntry
	switch c.Op {
	case "paneResize":
		ratio, err := strconv.Atoi(c.Text)
		if err == nil && ratio > 0 && ratio < 1000 && peer != nil && peer == target {
			for i, group := range p.groups {
				if group.first == p.active || group.second == p.active {
					p.groups[i].ratio = ratio
					break
				}
			}
		}
		return
	case "paneMove":
		if gap, err := strconv.Atoi(c.Text); err == nil {
			p.move(target, gap)
		}
		return
	case "paneSplit", "paneDock":
		side := c.Text
		if c.Op == "paneSplit" {
			if peer != nil {
				p.detach(p.active)
				return
			}
			target = p.active
			side = "left"
		}
		if target == nil || (side != "left" && side != "right" && side != "top" && side != "bottom") {
			return
		}
		other := p.active
		if target == p.active {
			other = peer
			if other == nil {
				if len(p.tabs) >= maxManagerTabs {
					a.status("最多可打开 8 个文件夹标签", false)
					return
				}
				saved := a.parkPane()
				other = p.add(location{file: a.b.file, local: true, screen: "list"})
				other.entries, other.locations = saved.entries, saved.locations
				other.at.sort, other.at.descending, other.at.query = saved.at.sort, saved.at.descending, saved.at.query
			}
		}
		p.bind(target, other, side)
		return
	case "paneNew", "paneImport":
		if len(p.tabs) >= maxManagerTabs {
			a.status("最多可打开 8 个文件夹标签", false)
			return
		}
		path := a.b.file
		if c.Op == "paneImport" {
			if !describeLocation(c.Text).transferable() {
				return
			}
			path = c.Text
		} else if a.cfg.NewTabRoot {
			path = systemRoot().address
		}
		target = &managerTab{at: location{file: path, local: true, screen: "list"}}
	case "paneDetach":
		if target != nil {
			p.detach(target)
		}
		return
	case "paneKeep":
		if target == nil {
			return
		}
		// Activate before closing anything. A missing directory leaves the old deck intact.
		keep := func() {
			if p.active == target {
				p.tabs = []*managerTab{target}
				p.groups = nil
			}
		}
		if target == p.active {
			keep()
		} else {
			a.changePane(command{Op: "paneSelect", Index: target.id}, keep)
		}
		return
	case "paneClose":
		if len(p.tabs) == 1 || target == nil {
			return
		}
		if target != p.active {
			p.remove(target)
			return
		}
		target = peer
		if target == nil {
			target = p.tabs[(slices.Index(p.tabs, p.active)+1)%len(p.tabs)]
		}
	case "paneCycle":
		if c.Index != 1 && c.Index != -1 {
			return
		}
		target = p.tabs[(slices.Index(p.tabs, p.active)+c.Index+len(p.tabs))%len(p.tabs)]
	case "paneSelect":
	case "paneActivate", "paneUp":
		target = peer
	case "panePrev", "paneNext":
		if peer != nil {
			if c.Op == "panePrev" {
				peer.page = max(0, peer.page-1)
			} else if (peer.page+1)*panePageSize < len(peer.entries) {
				peer.page++
			}
			peer.at.top = peer.page * panePageSize
			peer.at.scroll = 0
		}
		return
	case "panePick", "paneOpen":
		if peer == nil || c.Index < 1 || c.Index > len(peer.entries) || len(peer.locations) == 0 && (c.Index-1)/panePageSize != peer.page {
			return
		}
		open = &peer.entries[c.Index-1]
		if c.Op == "panePick" {
			// Activate and restore first. Apply the gesture against the live
			// listing so selection, toggles and ranges share one implementation.
			item := *open
			open = nil
			if c.Text == "toggle" {
				c.Mode = "toggle"
			}
			after = func() {
				if a.v.Collection {
					for i, d := range a.v.Locations {
						if d.Name == item.name {
							a.act(command{Op: "pickLocation", Index: i, Mode: c.Mode})
							return
						}
					}
				} else {
					for _, id := range a.order {
						if item.matches(&a.b.items[id]) {
							a.act(command{Op: "select", Index: id, Mode: c.Mode})
							return
						}
					}
				}
				a.status("项目已更改或移除，请重新选择", true)
			}
		}
		target = peer
	default:
		return
	}
	if target == nil || target == p.active {
		return
	}
	saved := a.parkPane()
	// Commit only after a successful read. Cancellation and missing paths
	// leave the old tab, its history and the left/right arrangement intact.
	a.exploreThen(target.at.file, "", "pane", func() {
		old := p.active
		if c.Op == "paneNew" || c.Op == "paneImport" {
			target = p.add(target.at)
		}
		*old = saved
		p.active = target
		if c.Op == "paneClose" {
			p.remove(old)
		}
		h := &a.history
		h.past, h.future, h.position = target.past, target.future, target.position
		at := target.at
		// Sorting and directory changes can renumber every row. Match the parked
		// selection by name and reject entries whose kind or file stamp changed.
		if !a.v.Collection && len(at.selected) > 0 {
			want := make(map[string]paneEntry, len(at.selected))
			for _, e := range target.entries {
				if at.selected[e.name] {
					want[e.name] = e
				}
			}
			at.selected = make(map[string]bool, len(want))
			for i := range a.b.items {
				e := &a.b.items[i]
				if snapshot, ok := want[e.name]; ok && snapshot.matches(e) {
					at.selected[e.name] = true
				}
			}
			if !at.selected[at.anchor] {
				at.anchor = ""
			}
		}
		*target = managerTab{id: target.id, quickLook: target.quickLook}
		a.restoreRows(at, nil)
		h.manager = at
		a.historyFlags()
		if c.Op == "paneUp" && a.v.CanUp {
			a.navigateDisk(command{Op: "up"})
		}
		if open != nil {
			a.openPaneEntry(*open)
		}
		if after != nil {
			after()
		}
	})
}

func (a *app) openPaneEntry(item paneEntry) {
	if a.v.Collection {
		for i, d := range a.v.Locations {
			if d.Name == item.name {
				a.navigateDisk(command{Op: "dir", Index: i})
				return
			}
		}
	} else {
		for _, id := range a.order {
			e := &a.b.items[id]
			if item.matches(e) {
				a.enterLocal(id)
				return
			}
		}
	}
	a.status("项目已更改或移除，请重新选择", true)
}

func (item paneEntry) matches(e *entry) bool {
	return e.name == item.name && e.dir == item.dir && (e.dir || e.size == item.bytes && e.mod.Equal(item.modified))
}

// Explicit destinations bypass the preference used by the empty + button.
// The normal pane loader commits a tab only after reading the directory.
func (a *app) openFolderTab(path string) {
	if describeLocation(path).transferable() {
		a.changePane(command{Op: "paneImport", Text: path}, nil)
	}
}

// Compression reads only the visible pair. Destructive commands deliberately
// continue to use the active pane. Keep visual order independent of focus.
func (a *app) selectedPeer() *managerTab {
	if !a.managerVisible() {
		return nil
	}
	peer := a.panes.peerTab()
	if peer == nil || len(peer.at.selected) == 0 || !describeLocation(peer.at.file).filesystem() {
		return nil
	}
	return peer
}

func (a *app) compressionInputs(active []string) []string {
	peer := a.selectedPeer()
	if peer == nil {
		return active
	}
	other := make([]string, 0, len(peer.at.selected))
	for _, e := range peer.entries {
		if peer.at.selected[e.name] {
			other = append(other, filepath.Join(peer.at.file, e.name))
		}
	}
	if a.panes.peerFirst() {
		active, other = other, active
	}
	var inputs []string
	seen := make(map[string]bool)
	for _, group := range [][]string{active, other} {
		for _, p := range group {
			k := fileKey(p)
			if !seen[k] {
				inputs = append(inputs, p)
				seen[k] = true
			}
		}
	}
	return inputs
}
