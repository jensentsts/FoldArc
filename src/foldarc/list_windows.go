//go:build !portable

package main

import (
	"errors"
	"maps"
	"math"
	"path"
	"runtime"
	"slices"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

type bounds struct{ l, t, r, b float32 }
type gesture struct {
	root, target, shelf              int
	focused, dragging, after         bool
	parent, openOnRelease, locations bool
	pointerX, pointerY               float32
	x, y, top, h                     float32
	id                               int
	ctrl, shift, check, boxing       bool
	original                         map[int]bool
	lastLo, lastHi                   int
}

const wakeInput = 0x8000 + 0x5af // WM_APP

type listMouse struct {
	finder                            fileFinder
	reading                           *readPane
	input                             inputHint
	captionDrag                       captionDrag
	pendingDrag                       func()
	dragOrigin                        *dragSource
	dragConsumed                      bool
	demo                              demoState
	hoverDir                          folderHover
	dropFolder                        string
	ghost                             uintptr
	dragCard                          *dragCard
	flushInput                        func()
	undoBin                           []binReceipt
	menuMember                        int
	menuLeft, menuTop                 int
	menuVisit                         uint64
	menuPane                          int
	menuPath                          string
	menuX, menuY                      int32
	accentChanged, scanningDevices    bool
	look                              quickLook
	devicesChanged                    time.Time
	dropTree, dropPeer, dropTab       bool
	dropShelf                         int
	treeHint                          string
	treeFocused                       bool
	glow                              homeGlow
	glide                             scrollLayer
	picker                            viewPicker
	assets                            *desktopAssets
	hoverFile                         int
	fastRows                          bool
	toolbar                           toolbarMetrics
	lastTurn                          time.Time
	textStep                          int
	geometry, peerGeometry            tableGeometry
	peerSpan                          int
	resizeTrace                       *resizeTrace
	sizingWindow                      bool
	resizeWake                        time.Time
	tabDrag                           *tabDrag
	tabInbox                          tabEnvelope
	tabSent                           tabSnapshot
	column                            *columnDrag
	pathBar                           pathBar
	treeGrip, peekGrip                uintptr
	gallery, creating                 func() bool
	sourceInput                       uintptr
	volumeOpen                        bool
	menus                             map[string]uintptr
	textTarget                        uintptr
	setField                          func(string, any)
	lastTree, lastPeek                int
	expanded, minimized               bool
	splitter                          *splitterDrag
	hotGrip                           int
	captionOpen                       bool
	captionChanged                    func()
	a                                 *app
	ui                                uiCall
	win, page, overlay, scroll, query uintptr
	find                              func(string) uintptr
	enqueue                           func(command)
	enabled                           func() bool
	gesture                           *gesture
	typing, queryFocused              bool
}

func (m *listMouse) rect(w uintptr) bounds {
	if m.finder.Pane && w == m.scroll {
		return bounds{}
	}
	// The Win64 ABI passes a hidden output buffer for a 16-byte structure.
	var b bounds
	m.ui("widget_get_rect", uintptr(unsafe.Pointer(&b)), w)
	runtime.KeepAlive(&b)
	return b
}

// Dynamic children are short lived. Looking them up as API handles would
// retain detached rows after changing folders, filtering or toggling views.
func (m *listMouse) childRect(parent uintptr, name string) bounds {
	if !m.fastRows {
		return m.rect(m.find(name))
	}
	var b bounds
	id := cstr(name)
	m.ui("foldarc_child_rect", uintptr(unsafe.Pointer(&b)), parent, uintptr(unsafe.Pointer(id)))
	runtime.KeepAlive(id)
	runtime.KeepAlive(&b)
	return b
}

func (m *listMouse) treeStart() bounds {
	return m.childRect(m.find("treeScroll"), "treeNode")
}

func (m *listMouse) finish(cancel bool) {
	m.endHeader(cancel)
	m.endSplitter(cancel)
	g := m.gesture
	if g == nil {
		return
	}
	m.gesture = nil
	if g.root > 0 {
		m.clearGhost()
		m.watchFolder("")
		m.hideDrop()
	}
	if g.boxing {
		m.ui("widget_set_visible", m.overlay, 0)
		m.ui("window_invalidate", m.win)
		if cancel && g.locations {
			if m.a.v.Collection {
				m.a.markLocations(g.original, g.id)
				m.a.revision++
			}
		} else if cancel {
			m.a.selection = g.original
			m.a.rows()
			m.a.revision++
		}
	}
	if hwnd, _, _ := user.NewProc("GetCapture").Call(); hwnd == owner {
		user.NewProc("ReleaseCapture").Call()
	}
}

func (m *listMouse) press(x, y float32, flags uintptr, double bool) bool {
	if !m.enabled() || m.expanded {
		return false
	}
	if m.beginSplitter(x, y, double) || m.pressHeader(x, y, double) || m.beginRootDrag(x, y) {
		return true
	}
	a := m.a
	if a.v.Collection {
		clip := m.rect(m.find("driveScroll"))
		grid := m.geometry.Drive
		if !within(clip, x, y) || x >= clip.r-12 || grid.Columns < 1 || grid.Tile < 1 || grid.Height < 1 || len(a.v.Locations) == 0 {
			return false
		}
		first := m.rect(m.find("driveTile"))
		id := m.driveAt(x, y)
		check := id >= 0 && grid.onCheck(x-first.l-float32(id%grid.Columns*grid.Tile), y-first.t-float32(id/grid.Columns*grid.Height))
		m.ui("window_focus_widget", m.win, 0)
		return m.captureList(&gesture{x: x, y: y, id: id, locations: true, top: first.t, h: float32(grid.Height), ctrl: flags&8 != 0, shift: flags&4 != 0, check: check, lastLo: -2, lastHi: -2, openOnRelease: double && id >= 0 && !check})
	}
	clip := m.rect(m.scroll)
	if x < clip.l || y < clip.t || y >= clip.b || x >= clip.r-12 || len(a.v.Rows) == 0 && a.v.mountedLead() == 0 {
		return false
	}
	first := m.firstRect()
	h := first.b - first.t
	if h <= 0 {
		return false
	}
	m.ui("window_focus_widget", m.win, 0)
	id := -1
	n := m.rowAt(x, y, first)
	if n == parentSlot && double {
		m.enqueue(command{Op: "up"})
		return true
	}
	if n >= 0 && n < len(a.v.Rows) {
		id = a.v.Rows[n].ID
	}
	check := x-clip.l <= 37 && m.geometry.Mode < 2
	if id >= 0 && m.geometry.Mode >= 2 {
		slot := n + a.v.mountedLead()
		dx := x - first.l - float32(slot%m.across()*m.geometry.Tile)
		dy := y - first.t - float32(slot/m.across())*h
		check = dx >= 0 && dx <= 27 && dy >= 0 && dy <= 27
	}
	m.gesture = &gesture{x: x, y: y, id: id, top: first.t - float32(a.v.firstSlot()/m.across())*h, h: h, ctrl: flags&8 != 0, shift: flags&4 != 0, check: check, lastLo: -2, lastHi: -2}
	m.gesture.parent = n == parentSlot
	// A quick second press may become a drag. Only open on a click.
	m.gesture.openOnRelease = double && id >= 0 && !check
	return m.captureList(m.gesture)
}
func (m *listMouse) captureList(g *gesture) bool {
	m.gesture = g
	if visible, _, _ := user.NewProc("IsWindowVisible").Call(owner); visible != 0 {
		user.NewProc("SetCapture").Call(owner)
	}
	return true
}
func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// Resolve the gesture at the row where the button went down. A selected
// row can carry the whole selection, including from its checkbox or padding.
// Keep the unused space on other rows available for marquee selection.
func (m *listMouse) canDragRow(g *gesture, clip bounds, x, y float32) bool {
	a := m.a
	if g.id < 0 || g.ctrl || g.shift || a.b == nil || g.id >= len(a.b.items) {
		return false
	}
	if a.selection[g.id] {
		return true
	}
	if g.check {
		return false
	}
	if m.geometry.Mode >= 2 && (abs32(x-g.x) >= abs32(y-g.y) || m.inTree(x, y)) {
		return true
	}
	left := clip.l
	for _, slot := range m.geometry.Slots {
		if slot.Key == "name" {
			break
		}
		left += float32(slot.Width)
	}
	right := left + 74
	for _, ch := range path.Base(a.b.items[g.id].name) {
		if ch > 127 {
			right += 14
		} else {
			right += 8
		}
	}
	return g.x >= left && g.x <= min(clip.r-12, right)
}

func (m *listMouse) move(x, y float32) {
	if m.column != nil {
		m.moveHeader(x)
		return
	}
	if m.splitter != nil {
		m.dragSplitter(x, y)
		return
	}
	g := m.gesture
	if g == nil {
		return
	}
	if !m.enabled() {
		m.finish(true)
		return
	}
	if g.root > 0 {
		m.trackTreeDrag(x, y)
		return
	}
	a := m.a
	clip := m.rect(m.scroll)
	if g.locations {
		if !a.v.Collection {
			m.finish(false)
			return
		}
		clip = m.rect(m.find("driveScroll"))
	}
	if !g.boxing {
		dx, dy := abs32(x-g.x), abs32(y-g.y)
		if dx < 4 && dy < 4 {
			return
		}
		if !g.locations && m.canDragRow(g, clip, x, y) {
			if !a.selection[g.id] {
				a.act(command{Op: "select", Index: g.id})
			}
			// Release the list capture before the Shell takes ownership. The
			// same OLE drag crosses folders, title buttons and other windows.
			m.finish(false)
			m.enqueue(command{Op: "dragFiles", Index: g.id, dragVisit: a.v.Visit})
			return
		}
		g.boxing = true
		a.v.ParentFocus = false
		if g.locations {
			g.original = a.v.locationSet()
		} else {
			g.original = a.selection
		}
		m.ui("widget_set_visible", m.overlay, 1)
	}
	g.pointerX, g.pointerY = x, y
	x = min(clip.r, max(clip.l, x))
	top := clip.t
	y = min(clip.b, max(top, y))
	box := bounds{min(x, g.x), min(y, g.y), max(x, g.x), max(y, g.y)}
	box.r = max(box.l+1, box.r)
	box.b = max(box.t+1, box.b)
	paint := box
	paint.t = max(top, paint.t)
	paint.b = min(clip.b, paint.b)
	m.ui("widget_set_rect", m.overlay, uintptr(unsafe.Pointer(&paint)))
	runtime.KeepAlive(&paint)
	m.ui("window_invalidate", m.win)
	cols, tile, count, lead, left0 := m.across(), m.geometry.Tile, len(a.order), a.v.leadingSlots(), clip.l
	if g.locations {
		d := m.geometry.Drive
		cols, tile, count, lead, left0 = max(1, d.Columns), d.Tile, len(a.v.Locations), 0, m.rect(m.find("driveTile")).l
	}
	lo, hi := g.hits(y, clip.t, count, cols, lead)
	if !g.locations && cols == 1 && lo == g.lastLo && hi == g.lastHi {
		return
	}
	g.lastLo, g.lastHi = lo, hi
	set := map[int]bool{}
	if g.ctrl || g.shift {
		maps.Copy(set, g.original)
	}
	for i := lo; i < hi; i++ {
		if cols > 1 || g.locations {
			left := left0 + float32((i+lead)%cols*tile)
			if left >= box.r || left+float32(tile) <= box.l {
				continue
			}
		}
		id := i
		if !g.locations {
			id = a.order[i]
		}
		if g.ctrl && set[id] {
			delete(set, id)
		} else {
			set[id] = true
		}
	}
	if g.locations {
		if !maps.Equal(set, a.v.locationSet()) {
			a.markLocations(set, lo)
			a.revision++
		}
		return
	}
	a.selection = set
	a.rows()
	a.revision++
}

func (g *gesture) hits(y, first float32, count, cols, lead int) (int, int) {
	end := max(first, y)
	lo := int(math.Floor(float64((min(g.y, end) - g.top) / g.h)))
	hi := int(math.Ceil(float64((max(g.y, end) - g.top) / g.h)))
	return min(count, max(0, lo*cols-lead)), min(count, max(0, hi*cols-lead))
}

// Core UI exposes direct scroll positioning in its debug API. Keep the
// anchor in content coordinates even while the viewport moves.
func (m *listMouse) autoScroll() {
	g := m.gesture
	if g != nil && g.root > 0 && g.dragging && g.target > 0 {
		m.scrollRoots(g)
		return
	}
	if g == nil || !g.boxing {
		return
	}
	if !m.enabled() {
		m.finish(true)
		return
	}
	scroll := m.scroll
	if g.locations {
		scroll = m.find("driveScroll")
	}
	clip := m.rect(scroll)
	delta := float32(0)
	if g.pointerY > clip.b-10 {
		delta = 12
	} else if g.pointerY < clip.t+10 {
		delta = -12
	}
	if delta == 0 {
		return
	}
	offset := float32(0)
	first := func() float32 {
		if g.locations {
			return m.rect(m.find("driveArea")).t
		}
		return m.firstRect().t
	}
	if !g.locations {
		offset = float32(m.a.v.firstSlot()/m.across()) * g.h
	}
	y := first()
	m.ui("debug_scroll_set", scroll, uintptr(math.Float32bits(max(0, clip.t-y+offset+delta))))
	top := first()
	if top != y {
		g.y += top - y
		g.top += top - y
		m.move(g.pointerX, g.pointerY)
	}
}

func (m *listMouse) release() {
	if m.column != nil {
		m.endHeader(false)
		return
	}
	if m.splitter != nil {
		m.endSplitter(false)
		return
	}
	g := m.gesture
	if g == nil {
		return
	}
	m.finish(false)
	if g.root > 0 {
		if m.enabled() {
			m.endTreeDrag(g)
		}
		return
	}
	if g.locations && g.boxing {
		if m.a.v.Collection {
			m.a.v.driveAnchor = m.a.v.LocationPicked
		}
		return
	}
	if g.boxing {
		m.a.refreshPreview()
		m.a.revision++
	}
	if !m.enabled() {
		return
	}
	if g.boxing {
		if g.lastLo >= 0 && g.lastLo < g.lastHi && g.lastLo < len(m.a.order) {
			m.a.anchor = m.a.order[g.lastLo]
		}
		return
	}
	if g.openOnRelease {
		if g.locations {
			m.enqueue(command{Op: "dir", Index: g.id})
		} else {
			m.enqueue(command{Op: "enter", Index: g.id})
		}
		return
	}
	if g.parent {
		if !g.ctrl && !g.shift {
			m.a.act(command{Op: "focusParent"})
		}
		return
	}
	if g.id < 0 {
		if !g.ctrl && !g.shift {
			m.a.act(command{Op: "none"})
		}
		return
	}
	mode := ""
	switch {
	case g.ctrl && g.shift:
		mode = "addRange"
	case g.shift:
		mode = "range"
	case g.check || g.ctrl:
		mode = "toggle"
	}
	if g.locations {
		m.a.act(command{Op: "pickLocation", Index: g.id, Mode: mode})
		return
	}
	// A second plain click must not restart a decoder or reset playback.
	if mode == "" && len(m.a.selection) == 1 && m.a.selection[g.id] && m.a.v.Preview.Note == "" && !m.a.v.Failed {
		m.a.anchor = g.id
		return
	}
	m.a.act(command{Op: "select", Index: g.id, Mode: mode})
}

func (m *listMouse) context(x, y float32) bool {
	if m.gallery != nil && m.gallery() {
		r := m.rect(m.find("canvas"))
		return x >= r.l && y >= r.t && x < r.r && y < r.b && m.popup("galleryMenu", x, y)
	}
	if !m.enabled() || m.splitter != nil || m.gesture != nil {
		return false
	}
	if m.tabsReady() && within(m.rect(m.find("tabViewport")), x, y) {
		strip := m.find("folderTabs")
		for i, tab := range m.a.panes.tabs {
			if within(m.childRect(strip, "folderTab"+strconv.Itoa(i)), x, y) {
				m.menuPane, m.menuPath = tab.id, m.a.tabLocation(tab)
				return m.popup("tabMenu", x, y)
			}
		}
		return false
	}
	if !m.a.cfg.HideTree && !m.expanded && within(m.rect(m.find("treeScroll")), x, y) {
		return m.popup(m.treeMenuFor(m.treeAt(x, y)), x, y)
	}
	if m.a.v.Collection {
		if !m.a.previewHidden() && within(m.rect(m.find("inspector")), x, y) && m.a.v.LocationPicked > 0 {
			return m.driveMenuAt(m.a.v.LocationPicked-1, x, y)
		}
		if m.expanded || !within(m.rect(m.find("driveScroll")), x, y) {
			return false
		}
		return m.driveMenuAt(m.driveAt(x, y), x, y)
	}
	if !m.a.previewHidden() && len(m.a.selection) > 0 {
		side := m.rect(m.find("inspector"))
		if within(side, x, y) && y >= m.rect(m.find("previewBar")).b {
			for id := range m.a.selection {
				return m.popup(m.a.menuFor(id), x, y)
			}
		}
	}
	if within(m.rect(m.find("tableHead")), x, y) {
		m.enqueue(command{Op: "viewMenu", Text: "header", Index: int(x), End: int(y)})
		return true
	}
	grid := m.rect(m.find("listBody"))
	if !within(grid, x, y) {
		return false
	}
	id := -1
	if x < grid.r-listGutter && (len(m.a.v.Rows) > 0 || m.a.v.mountedLead() > 0) {
		first := m.firstRect()
		if first.b > first.t {
			i := m.contextRowAt(x, y, first)
			if i == parentSlot {
				return m.popup("parentMenu", x, y)
			}
			if i >= 0 && i < len(m.a.v.Rows) {
				id = m.a.v.Rows[i].ID
			}
		}
	}
	return m.popup(m.a.menuFor(id), x, y)
}

func keyDown(k uintptr) bool {
	state, _, _ := user.NewProc("GetKeyState").Call(k)
	return state&0x8000 != 0
}

func (m *listMouse) shortcut(k uintptr, ctrl, shift, alt bool) bool {
	if k == 0x24 && alt && !ctrl && !shift && m.a.v.Dialog == nil && !m.a.v.Busy {
		m.enqueue(command{Op: "home"})
		return true
	}
	if m.finder.Active && m.enabled() && !m.pathBar.focused && !m.expanded {
		if k == 27 {
			m.enqueue(command{Op: "search"})
			m.ui("window_focus_widget", m.win, 0)
			return true
		}
		if m.finder.Pane && !m.typing && !m.treeFocused && !alt {
			switch {
			case ctrl && k == 'C':
				m.enqueue(command{Op: "lookupCopy", Index: m.finder.Pick})
				return true
			case !ctrl && k == 13:
				m.enqueue(command{Op: "lookupOpen", Index: m.finder.Pick})
				return true
			case !ctrl && (k == 38 || k == 40 || k == 33 || k == 34 || k == 36 || k == 35):
				m.enqueue(command{Op: "lookupMove", Index: int(k)})
				return true
			case k == 46 || k == 0x71 || k == 0x5d || ctrl && (k == 'A' || k == 'X' || k == 'V' || k == 'I' || k == 'Z'):
				return true
			}
		}
	}
	if (m.enabled() || m.gallery != nil && m.gallery()) && !m.typing && !m.pathBar.focused && m.sourceInput == 0 && !ctrl {
		if k == 13 && alt && !shift {
			m.enqueue(command{Op: "properties"})
			return true
		}
		if k == 0x79 && shift && !alt && m.a.b != nil && m.a.b.local && m.a.b.shelf == nil && (!m.a.v.Collection || m.a.v.LocationPicked > 0) {
			m.keyboardShell()
			return true
		}
	}
	if !alt && m.tabsReady() {
		p := &m.a.panes
		switch {
		case ctrl && !shift && k >= '1' && k <= '9':
			i := int(k - '1')
			if k == '9' && len(p.tabs) > 0 {
				i = len(p.tabs) - 1
			}
			if i < len(p.tabs) {
				m.enqueue(command{Op: "paneSelect", Index: p.tabs[i].id})
			}
			return true
		case ctrl && k == 'T' && !shift:
			m.enqueue(command{Op: "paneNew"})
			return true
		case ctrl && k == 'W' && !shift && len(p.tabs) > 1:
			m.enqueue(command{Op: "paneClose", Index: p.active.id})
			return true
		case ctrl && k == 9 && len(p.tabs) > 1:
			step := 1
			if shift {
				step = -1
			}
			m.enqueue(command{Op: "paneCycle", Index: step})
			return true
		case !ctrl && !shift && k == 0x75 && !m.expanded && p.peerTab() != nil:
			m.enqueue(command{Op: "paneActivate"})
			return true
		}
	}
	if m.expanded && m.enabled() {
		if k == 27 || alt && k == 'P' {
			m.enqueue(command{Op: "collapsePeek"})
			return true
		}
		if m.typing {
			return false
		}
		if !ctrl && !shift && !alt {
			if m.lookKey(k) {
				return true
			}
			if k == 13 && m.a.v.LocationPicked > 0 {
				m.enqueue(command{Op: "dir", Index: m.a.v.LocationPicked - 1})
				return true
			}
		}
		// A hidden list must not receive destructive operations or focus.
		if !(ctrl && k == 'C' || !ctrl && !alt && (k == 13 || k == 32)) {
			return false
		}
	}
	if ctrl && !alt && m.enabled() {
		switch k {
		case 'S':
			if m.a.v.TabID != 0 {
				m.enqueue(command{Op: "save"})
				return true
			}
		case 'W':
			if m.a.v.TabID != 0 {
				m.enqueue(command{Op: "closeRoot", Index: m.a.v.TabID})
				return true
			}
		}
	}
	if m.enabled() && (ctrl && k == 'L' || k == 0x73 && !alt || alt && k == 'D') {
		m.enqueue(command{Op: "editAddress"})
		return true
	}
	if m.pathBar.focused {
		if k == 27 {
			m.enqueue(command{Op: "endAddress"})
			return true
		}
		if !ctrl || k != 'F' {
			return false
		}
	}
	if m.creating != nil && m.creating() && (m.typing || m.sourceInput != 0) {
		return false
	}
	if k == 46 && !ctrl && !alt && m.creating != nil && m.creating() && m.a.sources != nil {
		m.enqueue(command{Op: "removeSources"})
		return true
	}
	if k == 'V' && ctrl && !alt && m.creating != nil && m.creating() {
		if m.sourceInput != 0 && m.ui("debug_widget_is_visible", m.sourceInput) != 0 {
			return false
		}
		m.enqueue(command{Op: "paste"})
		return true
	}
	if k == 0x5d || k == 0x79 && shift {
		return m.keyboardMenu()
	}
	if m.gallery != nil && m.gallery() && ctrl && (k == 'C' || k == 'E') {
		op := "copyFiles"
		if k == 'E' {
			op = "extract"
		}
		m.enqueue(command{Op: op})
		return true
	}
	if !m.enabled() {
		return false
	}
	if ctrl && k == 'C' && !alt && !m.typing && m.a.v.pickedVolume() != "" {
		m.enqueue(command{Op: "copyDrive"})
		return true
	}
	if ctrl && k == 'C' && shift && !m.typing {
		if m.a.v.Local && len(m.a.selection) > 0 {
			m.enqueue(command{Op: "copyPaths"})
		} else {
			m.enqueue(command{Op: "copyAddress"})
		}
		return true
	}
	if !ctrl && !shift && !alt && !m.typing {
		if m.a.v.Collection {
			switch k {
			case 37, 38, 39, 40, 33, 34, 35, 36:
				m.moveDrive(k)
				return true
			case 13:
				if i := m.a.v.LocationPicked; i > 0 {
					m.enqueue(command{Op: "dir", Index: i - 1})
				}
				return true
			}
		}
	}
	if (m.pathBar.focused || m.sourceInput != 0) && (k == 0x2e || ctrl && k == 'Z') {
		return false
	}
	op := ""
	if !m.a.v.Vacant && (ctrl && k == 'F' || !ctrl && !alt && !shift && !m.typing && k == 0x72) {
		m.ui("window_focus_widget", m.win, m.query)
		m.ui("text_input_select_all", m.query)
		return true
	}
	if ctrl {
		if m.typing {
			return false
		}
		switch k {
		case 'Z':
			if !shift && !alt && m.a.v.Local && m.a.v.Shelf == 0 && len(m.undoBin) > 0 {
				op = "undoBin"
			}
		case 'A':
			if shift {
				op = "none"
			} else {
				op = "all"
			}
		case 'C':
			op = "copyFiles"
			if m.a.v.ShelfTop && m.a.v.Shelf == clipID && m.a.v.Selected == 1 {
				op = "shelfRestore"
			}
		case 'X':
			if m.a.v.Local && !m.a.v.Collection {
				op = "cutFiles"
			}
		case 'V':
			if m.a.v.HasArchive || m.a.v.Local {
				op = "paste"
			}
		case 'I':
			op = "invert"
		case 'N':
			if shift && (m.a.v.Local || m.a.v.Options != nil) {
				op = "newFolder"
			} else {
				op = "new"
			}
		case 'E':
			if m.a.v.HasArchive {
				op = "extract"
			}
		}
	} else {
		if m.typing && k != 27 {
			return false
		}
		switch k {
		case 27:
			if m.gesture != nil || m.splitter != nil {
				m.finish(true)
				return true
			}
			if m.typing {
				if m.queryFocused {
					m.enqueue(command{Op: "search"})
				}
				m.ui("window_focus_widget", m.win, 0)
				return true
			}
			op = "none"
		case 8:
			op = "up"
		case 13:
			op = "enter"
		case 32:
			if !m.a.previewHidden() && (m.a.v.Preview.Kind == "audio" || m.a.v.Preview.Kind == "video") {
				op = "playMedia"
			} else if m.expanded {
				op = "collapsePeek"
			} else if !m.a.v.Vacant && !m.finder.Pane {
				op = "expandPeek"
			}
		case 0x74:
			if m.a.v.Local {
				op = "refreshDir"
			}
		case 0x71:
			op = "rename"
		case 0x2e:
			if alt || m.a.v.Collection || m.a.v.Vacant || len(m.a.selection) == 0 {
				return false
			}
			switch {
			case m.a.v.ShelfTop:
				op = "shelfDelete"
			case m.a.v.Shelf != 0:
				return false
			case m.a.v.Local:
				if m.a.cfg.DisableDeleteKeys {
					return false
				}
				op = "deleteLocal"
				if shift {
					op = "deleteForever"
				}
			default:
				op = "delete"
			}
		case 38, 40, 36, 35, 33, 34:
			m.moveFocus(k, shift)
			return true
		case 37, 39:
			if !alt && m.geometry.Mode >= 2 {
				m.moveFocus(k, shift)
				return true
			}
			if !alt {
				return false
			}
			if k == 37 {
				op = "backDir"
			} else {
				op = "forwardDir"
			}
		case 'P':
			if alt {
				m.enqueue(command{Op: "pref", Text: "preview"})
				return true
			}
		}
	}
	if op == "" {
		return false
	}
	m.enqueue(command{Op: op, Index: -1})
	return true
}

var windowDPI = user.NewProc("GetDpiForWindow")

func scaleFor(hwnd uintptr) float32 {
	d, _, _ := windowDPI.Call(hwnd)
	return 96 / float32(max(96, d))
}

// Only subclass our own window. Leave the native scroll thumb, text fields,
// controls, nonclient region and other windows to their default handlers.
func installListMouse(a *app, ui uiCall, win uintptr, find func(string) uintptr, enabled func() bool, enqueue func(command)) (*listMouse, error) {
	m := &listMouse{hoverFile: outsideRows, a: a, ui: ui, win: win, find: find, scroll: find("scroll"), overlay: find("marquee"), query: find("query"), enabled: enabled, enqueue: enqueue}
	m.treeGrip, m.peekGrip = find("treeGrip"), find("previewGrip")
	ui("widget_set_visible", m.overlay, 0)
	ui("widget_set_layout_pinned", m.overlay, 1)
	m.installDragCard()
	for _, id := range []string{"plainPreview", "readQuery", "readBody", "settingsQuery"} {
		text := find(id)
		ui("widget_on_focus", text, syscall.NewCallback(func(_, _ uintptr) uintptr { m.typing = true; return 0 }), 0)
		ui("widget_on_blur", text, syscall.NewCallback(func(_, _ uintptr) uintptr { m.typing = false; return 0 }), 0)
	}
	pageNumber := find("previewNumber")
	ui("widget_on_focus", pageNumber, syscall.NewCallback(func(_, _ uintptr) uintptr { m.typing = true; ui("text_input_select_all", pageNumber); return 0 }), 0)
	ui("widget_on_blur", pageNumber, syscall.NewCallback(func(_, _ uintptr) uintptr { m.typing = false; return 0 }), 0)
	ui("widget_on_focus", m.query, syscall.NewCallback(func(_, _ uintptr) uintptr {
		m.typing, m.queryFocused = true, true
		if m.setField != nil {
			m.setField("queryFocus", true)
		}
		return 0
	}), 0)
	ui("widget_on_blur", m.query, syscall.NewCallback(func(_, _ uintptr) uintptr {
		m.typing, m.queryFocused = false, false
		if m.setField != nil {
			m.setField("queryFocus", false)
		}
		return 0
	}), 0)
	comctl := syscall.NewLazyDLL("comctl32.dll")
	next := comctl.NewProc("DefSubclassProc")
	getPos := user.NewProc("GetCursorPos")
	client := user.NewProc("ScreenToClient")
	setCursor := user.NewProc("SetCursor")
	resizeCursor, _, _ := user.NewProc("LoadCursorW").Call(0, 32644) // IDC_SIZEWE
	rowCursor, _, _ := user.NewProc("LoadCursorW").Call(0, 32645)
	setGripCursor := func(key string) {
		if key == "splitY" {
			setCursor.Call(rowCursor)
		} else {
			setCursor.Call(resizeCursor)
		}
	}
	atSplitter := func(hwnd uintptr) string {
		if m.splitter != nil {
			return m.splitter.key
		}
		if m.column != nil && m.column.resize {
			return "column"
		}
		if m.volumeOpen || m.picker.open || !m.enabled() || m.gesture != nil {
			return ""
		}
		var pt [2]int32
		if ok, _, _ := getPos.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
			return ""
		}
		if ok, _, _ := client.Call(hwnd, uintptr(unsafe.Pointer(&pt))); ok == 0 {
			return ""
		}
		scale := scaleFor(hwnd)
		x, y := float32(pt[0])*scale, float32(pt[1])*scale
		_, edge, _ := m.headerAt(x, y)
		if key := m.splitterAt(x, y); key != "" {
			return key
		}
		if edge {
			return "column"
		}
		return ""
	}
	var proc, consumedScan uintptr
	proc = syscall.NewCallback(func(hwnd, msg, wp, lp, id, _ uintptr) uintptr {
		// Core UI calls TranslateMessage before this subclass. Keep the
		// corresponding WM_CHAR out of the editor when a tip moves focus.
		const scanMask = 0x1ff0000
		switch msg {
		case 0x100, 0x104, 8:
			consumedScan = 0
		case 0x102, 0x106:
			if consumedScan != 0 && consumedScan == lp&scanMask {
				consumedScan = 0
				return 0
			}
		}
		if m.resizeTrace != nil {
			if done := m.resizeTrace.message(msg); done != nil {
				defer done()
			}
		}
		if msg == 0x200 && (m.captionOpen || int16(lp>>16) < 160) {
			scale := scaleFor(hwnd)
			m.captionPoint(float32(int16(lp))*scale, float32(int16(lp>>16))*scale)
		} else if m.captionOpen && (msg == 0x2a3 || msg == 8 || msg == 0xA0) {
			m.captionPoint(-1, -1)
		}
		if (msg == 0x2a3 || msg == 8) && m.splitter == nil {
			m.setHotGrip("")
		}
		if msg == tabOffer || msg == tabAccepted {
			if m.tabInbox.msg == 0 {
				m.tabInbox = tabEnvelope{msg, wp, lp}
			}
			return 0
		}
		// Give the active overlay first refusal. IME character messages
		// still flow through Core UI's text editor.
		switch msg {
		case 0x100, 0x101, 0x104, 0x105, 0x201, 0x204, 0xA1, 0x20A, 8, 0x1c, 0x1f:
			if m.page != 0 {
				var flags uintptr
				if keyDown(17) {
					flags |= 1
				}
				if keyDown(16) {
					flags |= 2
				}
				if keyDown(18) {
					flags |= 4
				}
				if m.a.v.Dialog != nil || m.picker.open || m.volumeOpen || m.a.v.Busy {
					flags |= 8
				}
				if m.expanded {
					flags |= 16
				}
				if m.picker.open && !m.picker.creating {
					flags |= 32
				}
				switch m.ui("foldarc_keyboard", m.win, m.page, msg, wp, lp, flags) {
				case 3:
					m.enqueue(command{Op: "paneActivate"})
					return 0
				case 1:
					if msg == 0x100 || msg == 0x104 {
						consumedScan = lp & scanMask
					}
					return 0
				case 2:
					return 0
				}
			}
		}
		if m.tabEvent(msg, wp, lp) {
			return 0
		}
		if msg == wakeInput {
			if m.flushInput != nil {
				m.flushInput()
			}
			return 0
		}
		if (msg == 0x1c && wp == 0) || msg == 0x82 || (msg == 0x0005 && wp == 1) {
			m.input.release()
		} else if !m.minimized && !m.a.v.Busy && (msg >= 0x200 && msg <= 0x20e || msg == 0x100 || msg == 0x104) {
			m.input.touch(hwnd)
		}
		// Windows runs its own nested message loop while the frame is
		// dragged. Low-priority WM_TIMER can starve behind resize messages.
		// Queue one geometry update ahead of Core UI's posted render, never
		// run bindings recursively inside WM_SIZE. Always commit the last size.
		switch msg {
		case 0x0231: // WM_ENTERSIZEMOVE
			m.sizingWindow = true
			m.resizeWake = time.Time{}
		case 0x0232: // WM_EXITSIZEMOVE
			m.sizingWindow = false
			if !m.resizeWake.IsZero() && !m.minimized && m.a.wake != nil {
				m.a.wake()
			}
			m.resizeWake = time.Time{}
		}
		if msg == 0x0005 { // WM_SIZE
			m.minimized = wp == 1 // SIZE_MINIMIZED
			if m.minimized {
				// Keep the last frame and layout. A zero-size resize discards
				// the list geometry, including its scroll and preview anchors.
				return 0
			}
			if m.sizingWindow && m.a.wake != nil {
				if now := time.Now(); !now.Before(m.resizeWake) {
					m.resizeWake = now.Add(12 * time.Millisecond)
					if !m.a.v.Busy {
						m.input.touch(hwnd)
					}
					m.a.wake()
				}
			}
		}
		if m.glow.enabled && (m.glow.roll.down || m.aboutVisible()) && m.aboutInput(hwnd, msg, lp) {
			return 0
		}
		if (m.a.v.Screen == "home" || m.a.v.Settings != 0) && m.a.v.Dialog == nil {
			if msg == 0x200 {
				scale := scaleFor(hwnd)
				m.homeMove(float32(int16(lp))*scale, float32(int16(lp>>16))*scale)
			}
			if msg == 0x2a3 || msg == 8 {
				m.homeMove(-1, -1)
			}
		}
		if m.a.v.Dialog != nil && msg >= 0x201 && msg <= 0x20e {
			if msg >= 0x20a {
				return 0
			}
			scale := scaleFor(hwnd)
			x, y := float32(int16(lp))*scale, float32(int16(lp>>16))*scale
			b := m.rect(m.find("modalBox"))
			if y >= 36 && (x < b.l || x >= b.r || y < b.t || y >= b.b) {
				return 0
			}
		}
		if msg == 0x100 && !m.picker.open && m.readingKey(wp) {
			return 0
		}
		if !m.picker.open && m.textContext(hwnd, msg, wp, lp) {
			return 0
		}
		if m.volumeOpen {
			switch msg {
			case 5, 0x1f, 0x02:
				m.closeVolume()
			case 0x1c, 0x06:
				if uint16(wp) == 0 {
					m.closeVolume()
				}
			case 0x100, 0x104:
				if wp == 27 || wp == 13 {
					m.closeVolume()
					return 0
				}
			case 0x20a, 0x20e, 0x7b, 0x204, 0x205, 0x207, 0x208:
				return 0
			case 0x201, 0x203, 0x200, 0x202:
				scale := scaleFor(hwnd)
				if (msg == 0x201 || msg == 0x203) && !within(m.rect(m.find("volumeBox")), float32(int16(lp))*scale, float32(int16(lp>>16))*scale) {
					m.closeVolume()
					return 0
				}
				ret, _, _ := next.Call(hwnd, msg, wp, lp)
				return ret
			}
		}
		if m.picker.open {
			switch msg {
			case 5, 0x1f, 0x02:
				m.closeViewPicker()
			case 0x1c, 0x06:
				if uint16(wp) == 0 {
					m.closeViewPicker()
				}
			case 0x100, 0x104:
				if m.pickerKey(wp) {
					return 0
				}
				m.closeViewPicker()
			case 0x20a, 0x20e, 0x7b, 0x204, 0x205, 0x207, 0x208:
				return 0
			case 0x201, 0x203, 0x200, 0x202:
				scale := scaleFor(hwnd)
				x, y := float32(int16(lp))*scale, float32(int16(lp>>16))*scale
				if m.picker.creating {
					// The panel overlaps the scrollable tree and the splitter.
					// Own the entire row, including the label and shortcut.
					focus := -1
					var action command
					for _, row := range m.picker.items {
						if within(row.area, x, y) {
							focus, action = row.focus, row.action
							break
						}
					}
					if msg == 0x200 && m.picker.focus != focus {
						m.picker.focus = focus
						m.setField("viewFocus", focus)
						m.ui("window_invalidate", m.win)
					}
					if msg == 0x201 || msg == 0x203 {
						if focus >= 0 {
							m.enqueue(action)
						} else if !within(m.rect(m.find("newBox")), x, y) {
							m.closeViewPicker()
						}
					}
					return 0
				}
				if msg == 0x201 || msg == 0x203 {
					if !within(m.rect(m.find("viewBox")), x, y) {
						m.closeViewPicker()
						return 0
					}
					// The custom canvases own pointer input in Core UI. Route clicks
					// on the entire card, including its graphic, to the same action.
					for i := 0; i < 4; i++ {
						if within(m.rect(m.find("viewCard"+string(rune('0'+i)))), x, y) {
							m.enqueue(command{Op: "pref", Text: "mode", Index: i})
							return 0
						}
					}
				}
				ret, _, _ := next.Call(hwnd, msg, wp, lp)
				return ret
			}
		}
		if m.historyButton(msg, wp, lp) {
			return 1
		}
		switch msg {
		case 0x031a, 0x0320, 0x001a: // WM_THEMECHANGED, WM_DWMCOLORIZATIONCOLORCHANGED, WM_SETTINGCHANGE
			m.accentChanged = true
		case 0x0219: // WM_DEVICECHANGE: coalesce the burst of arrival/removal notifications.
			if wp == 7 || wp == 0x8000 || wp == 0x8004 {
				m.devicesChanged = time.Now().Add(300 * time.Millisecond)
			}
		case 0x233: // WM_DROPFILES, before Core UI consumes the HDROP
			var pt [2]int32
			ok, _, _ := shell.NewProc("DragQueryPoint").Call(wp, uintptr(unsafe.Pointer(&pt[0])))
			k := scaleFor(hwnd)
			_, m.dropTab = m.tabDropArea(float32(pt[0])*k, float32(pt[1])*k)
			m.dropTab = m.dropTab && ok != 0
			m.dropTree = ok != 0 && m.enabled() && m.inTree(float32(pt[0])*k, float32(pt[1])*k)
			m.dropShelf = 0
			if m.dropTree {
				m.dropShelf = max(0, m.rootAt(float32(pt[0])*k, float32(pt[1])*k)-shelfBase)
			}
			m.dropFolder = m.pointFolder(float32(pt[0])*k, float32(pt[1])*k)
			m.dropPeer = false
			if ok != 0 && !m.dropTree {
				if dir, _, peer := m.peerDropTarget(float32(pt[0])*k, float32(pt[1])*k); peer {
					m.dropFolder, m.dropPeer = dir, true
				}
			}
		case 0x20: // WM_SETCURSOR, only override HTCLIENT in our own window.
			if key := atSplitter(hwnd); wp == hwnd && uint16(lp) == 1 && resizeCursor != 0 && key != "" {
				setGripCursor(key)
				return 1
			}
		case 0x7b: // WM_CONTEXTMENU from a keyboard or touch driver
			if int32(lp) == -1 {
				if m.keyboardMenu() {
					return 0
				}
			} else {
				pt := [2]int32{int32(int16(lp)), int32(int16(lp >> 16))}
				user.NewProc("ScreenToClient").Call(hwnd, uintptr(unsafe.Pointer(&pt[0])))
				scale := scaleFor(hwnd)
				if m.context(float32(pt[0])*scale, float32(pt[1])*scale) {
					return 0
				}
			}
		case 0x1c: // WM_ACTIVATEAPP
			if wp == 0 {
				m.enqueue(command{Op: "maskPasswords"})
			} else if m.a.v.Settings == 5 || m.a.v.Settings == 6 {
				m.enqueue(command{Op: "refreshPreviewOptions"})
			}
		case 0x82: // WM_NCDESTROY
			comctl.NewProc("RemoveWindowSubclass").Call(hwnd, proc, id)
		case 0x1f, 0x215, 5:
			if m.pathBar.pressingGo {
				m.pathBar.pressingGo = false
				m.enqueue(command{Op: "endAddress"})
			}
			m.finish(true)
		case 0x20a:
			pt := [2]int32{int32(int16(lp)), int32(int16(lp >> 16))}
			if ok, _, _ := client.Call(hwnd, uintptr(unsafe.Pointer(&pt))); ok != 0 {
				scale := scaleFor(hwnd)
				if m.gesture == nil && m.wheel(float32(pt[0])*scale, float32(pt[1])*scale, float32(int16(wp>>16))/120, wp&8 != 0) {
					return 0
				}
			}
			if m.gesture != nil {
				return 0
			}
		case 0x100, 0x104:
			if wp == 13 && msg == 0x104 && lp&(1<<30) != 0 {
				return 0
			}
			if wp == 32 && lp&(1<<30) != 0 && !m.typing && !m.pathBar.focused && m.sourceInput == 0 && m.enabled() && !keyDown(18) {
				return 0 // Do not toggle repeatedly when Space is held.
			}
			if m.shortcut(wp, keyDown(17), keyDown(16), keyDown(18)) {
				return 0
			}
		case 0x2a3: // WM_MOUSELEAVE
			m.hover(-1, -1)
		case 0x201, 0x203, 0x200, 0x202, 0x205:
			if m.a.v.Failed && m.gesture == nil && m.splitter == nil && m.column == nil {
				scale := scaleFor(hwnd)
				if within(m.rect(m.find("errorBanner")), float32(int16(lp))*scale, float32(int16(lp>>16))*scale) {
					break // Let the notice own clicks even over the file list.
				}
			}
			// Clicking Go blurs the input on mouse-down. Keep the draft and
			// button alive through mouse-up even when a frame runs in between.
			if m.pathBar.editing && (msg == 0x201 || msg == 0x203 || msg == 0x202 && m.pathBar.pressingGo) {
				scale := scaleFor(hwnd)
				inside := within(m.rect(m.find("goAddress")), float32(int16(lp))*scale, float32(int16(lp>>16))*scale)
				m.pathBar.pressingGo = msg != 0x202 && inside
				if msg == 0x202 && !inside {
					m.enqueue(command{Op: "endAddress"})
				}
			}
			if msg == 0x200 && m.gesture == nil {
				factor := scaleFor(hwnd)
				if m.splitter == nil {
					m.setHotGrip(m.splitterAt(float32(int16(lp))*factor, float32(int16(lp>>16))*factor))
				}
				m.hoverRoot(float32(int16(lp))*factor, float32(int16(lp>>16))*factor)
				m.hover(float32(int16(lp))*factor, float32(int16(lp>>16))*factor)
			}
			if m.gesture == nil && m.column == nil && m.splitter == nil && (msg == 0x200 || msg == 0x202) {
				break
			}
			scale := scaleFor(hwnd)
			x, y := float32(int16(lp))*scale, float32(int16(lp>>16))*scale
			// Result rows are UIX controls. Do not hit test the hidden grid
			// or start a selection rectangle underneath them.
			if m.finder.Pane && m.gesture == nil && m.splitter == nil && within(m.rect(m.find("lookupPane")), x, y) {
				if msg == 0x201 {
					m.treeFocused = false
				}
				break
			}
			if m.enabled() && (msg == 0x201 || msg == 0x203 || msg == 0x205) {
				switch {
				case !m.a.cfg.HideTree && !m.expanded && within(m.rect(m.find("directory")), x, y):
					m.treeFocused = true
				case within(m.rect(m.find("grid")), x, y):
					m.treeFocused = false
				}
			}
			switch msg {
			case 0x205:
				if m.context(x, y) {
					return 0
				}
			case 0x201, 0x203:
				if m.press(x, y, wp, msg == 0x203) {
					if m.splitter != nil && resizeCursor != 0 {
						setGripCursor(m.splitter.key)
					}
					return 0
				}
			case 0x200:
				if wp&1 != 0 {
					m.move(x, y)
					// Captured mouse moves do not send WM_SETCURSOR.
					if m.splitter != nil && resizeCursor != 0 {
						setGripCursor(m.splitter.key)
					}
				} else {
					m.finish(true)
				}
				return 0
			case 0x202:
				resizing := m.splitter != nil
				if g := m.gesture; g != nil && g.root > 0 {
					m.trackTreeDrag(x, y)
				}
				before := m.a.revision
				m.release()
				if before != m.a.revision && m.a.wake != nil {
					m.a.wake()
				}
				if resizing {
					m.setHotGrip(m.splitterAt(x, y))
				}
				if resizing && m.splitterAt(x, y) == "" {
					// Capture suppresses WM_SETCURSOR. Restore the control's
					// usual cursor if the drag stopped at a width limit.
					next.Call(hwnd, 0x20, hwnd, 1)
				}
				return 0
			}
		}
		ret, _, _ := next.Call(hwnd, msg, wp, lp)
		return ret
	})
	ok, _, _ := comctl.NewProc("SetWindowSubclass").Call(owner, proc, 0x475a, 0)
	if ok == 0 {
		return nil, errors.New("无法初始化列表鼠标操作")
	}
	return m, nil
}

func (m *listMouse) rowHeight() float32 {
	if m.geometry.Height > 0 && m.a.v.listing() {
		return float32(m.geometry.Height)
	}
	height, _ := m.a.cfg.listRowMetrics()
	return float32(height)
}
func (m *listMouse) setPadding() {
	a := m.a
	top, bottom := 0, 0
	if a.v.listing() {
		cols := m.across()
		top = a.v.firstSlot() / cols
		mounted := (len(a.v.Rows) + a.v.mountedLead() + cols - 1) / cols
		bottom = max(0, (len(a.order)+a.v.leadingSlots()+cols-1)/cols-top-mounted)
		if p := m.hoverDir.preview; p != nil {
			top, bottom = 0, 0
			mounted = (len(p.Rows) + p.mountedLead() + cols - 1) / cols
		}
		if m.geometry.Mode >= 2 {
			m.setField("tileRows", mounted)
		}
	}
	set := func(id string, n int) {
		w := m.find(id)
		if n == 0 {
			m.ui("widget_set_visible", w, 0)
			return
		}
		m.ui("widget_set_visible", w, 1)
		m.ui("widget_set_height", w, uintptr(math.Float32bits(float32(n)*m.rowHeight())))
	}
	set("topGap", top)
	set("endGap", bottom)
	m.ui("window_relayout", m.win)
}
func (m *listMouse) scrollPosition() float32 {
	return max(0, m.rect(m.scroll).t-m.firstRect().t+float32(m.a.v.firstSlot()/m.across())*m.rowHeight())
}
func (m *listMouse) updateWindow() {
	if m.hoverDir.preview != nil || m.hoverDir.restoring {
		return
	}
	a := m.a
	if !m.enabled() || m.expanded || len(a.order) <= pageSize {
		return
	}
	y := m.scrollPosition()
	cols := m.across()
	first := int(y/m.rowHeight())*cols - a.v.leadingSlots()
	if first >= a.v.Offset+max(6, cols) && first < a.v.Offset+m.a.rowCapacity()-max(32, cols*3) {
		return
	}
	start := a.windowStart(first - max(10, cols*2))
	if start == a.v.Offset {
		return
	}
	if a.cfg.Table.Mode >= 2 && abs32(float32(start-a.v.Offset)) >= float32(a.rowCapacity()/2) {
		a.stopTiles()
		a.tiles.resume = time.Now().Add(70 * time.Millisecond)
	}
	a.act(command{Op: "scroll", Index: start})
}
func (m *listMouse) moveFocus(k uintptr, shift bool) {
	a := m.a
	clip := m.rect(m.scroll)
	h := m.rowHeight()
	idx := slices.Index(a.order, a.anchor)
	cols := m.across()
	// The cell before the first member is a navigation target. Route
	// through the same command as a click, never add it to selection.
	if !shift && a.v.leadingSlots() != 0 && (k == 38 && idx < cols || k == 37 && idx <= 0 || len(a.order) == 0) {
		if a.v.Offset != 0 {
			a.act(command{Op: "scroll", Index: 0})
		}
		m.ui("debug_scroll_set", m.scroll, 0)
		a.act(command{Op: "focusParent"})
		return
	}
	if len(a.order) == 0 {
		return
	}
	if idx < 0 && !a.v.ParentFocus && k == 40 {
		idx = -cols
	}
	step := max(1, int((clip.b-clip.t)/h)-1) * cols
	switch k {
	case 36:
		idx = 0
	case 35:
		idx = len(a.order) - 1
	case 37:
		idx--
	case 39:
		idx++
	case 38:
		idx -= cols
	case 40:
		idx += cols
	case 33:
		idx -= step
	case 34:
		idx += step
	}
	idx = min(max(0, idx), len(a.order)-1)
	mode := ""
	if shift {
		mode = "range"
	}
	a.act(command{Op: "select", Mode: mode, Index: a.order[idx]})
	y := m.scrollPosition()
	idx = (idx + a.v.leadingSlots()) / cols
	if k == 36 {
		y = 0
	}
	if float32(idx)*h < y {
		y = float32(idx) * h
	}
	if float32(idx+1)*h > y+clip.b-clip.t {
		y = float32(idx+1)*h - (clip.b - clip.t)
	}
	m.ui("debug_scroll_set", m.scroll, uintptr(math.Float32bits(max(0, y))))
	m.updateWindow()
}

// Keep the hit target fixed while the check glyph appears and disappears.
func (m *listMouse) hover(x, y float32) {
	if m.setField == nil {
		return
	}
	id := outsideRows
	if x >= 0 && m.enabled() && !m.expanded && (len(m.a.v.Rows) > 0 || m.a.v.mountedLead() > 0) {
		if b := m.rect(m.scroll); x >= b.l && x < b.r-listGutter && y >= b.t && y < b.b {
			if i := m.rowAt(x, y, m.firstRect()); i == parentSlot {
				id = parentSlot
			} else if i >= 0 && i < len(m.a.v.Rows) {
				id = m.a.v.Rows[i].ID
			}
		}
	}
	if id != m.hoverFile {
		previous := m.hoverFile
		m.hoverFile = id
		if m.fastRows {
			// Only the parent row uses a reactive class. File checkmarks
			// must not wake every mounted row's script on each crossing.
			if id == parentSlot || previous == parentSlot {
				parent := outsideRows
				if id == parentSlot {
					parent = parentSlot
				}
				m.setField("hoverFile", parent)
			}
			m.paintHover(previous, id)
		} else {
			m.setField("hoverFile", id)
		}
		m.ui("window_invalidate", m.win)
	}
}

func (m *listMouse) paintHover(previous, current int) {
	if m.fastRows && (previous >= 0 || current >= 0) {
		m.ui("foldarc_row_hover", m.glide.steady, uintptr(previous), uintptr(current))
	}
}
