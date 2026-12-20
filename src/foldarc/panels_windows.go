//go:build !portable

package main

import "math"

type splitterDrag struct {
	key        string
	start      float32
	width      int
	tree, peek int
}

// Core UI text inputs keep a default width even in a flex row. Match the
// measured slot so the toolbar stays aligned at every DPI and language.
func (m *listMouse) sizeInput(id string) {
	slot := m.rect(m.find(id + "Slot"))
	if w := slot.r - slot.l; w > 0 {
		input := m.find(id)
		r := m.rect(input)
		if abs32(r.r-r.l-w) > 0.6 {
			m.ui("widget_set_width", input, uintptr(math.Float32bits(w)))
			m.ui("window_relayout", m.win)
			m.ui("window_invalidate", m.win)
		}
	}
}

func (m *listMouse) setExpanded(on bool) {
	if m.expanded == on {
		return
	}
	m.finish(true)
	if on {
		m.beginLook()
	} else {
		m.look.returning = true
	}
	m.expanded = on
	a := m.a
	if a.cfg.HidePreview && on {
		a.peek.temporary = true
		a.refreshPreview()
	} else if !on && a.peek.temporary {
		a.peek.temporary = false
		if a.cfg.HidePreview {
			a.cancelPreview()
		}
	}
	a.revision++
	m.setField("peekExpanded", on)
	m.ui("window_relayout", m.win)
	m.sizePanels()
}

func (m *listMouse) sizePanels() {
	if !m.enabled() {
		return
	}
	r := m.rect(m.find("browser"))
	if r.r <= r.l {
		return
	}
	tree, peek := panelWidths(int(r.r-r.l), m.a.cfg, "")
	if m.expanded {
		tree, peek = 0, int(r.r-r.l)
	} else if d := m.splitter; d != nil {
		tree, peek = d.tree, d.peek
	}
	bar := toolbarSize(int(r.r-r.l), peek, m.a.lang)
	changed := false
	if bar != m.toolbar {
		m.toolbar = bar
		m.setField("barSize", bar)
		changed = true
	}
	if tree > 0 && m.lastTree != tree {
		m.setField("treeWidth", tree)
		m.lastTree = tree
		changed = true
	}
	if peek > 0 && m.lastPeek != peek {
		m.setField("peekWidth", peek)
		m.lastPeek = peek
		changed = true
	}
	size := func(id string, w int) {
		if w < 1 {
			return
		}
		widget := m.find(id)
		current := m.rect(widget)
		if abs32(current.r-current.l-float32(w)) < 0.6 {
			return
		}
		m.ui("widget_set_width", widget, uintptr(math.Float32bits(float32(w))))
		changed = true
	}
	size("directory", tree)
	size("inspector", peek)
	if changed {
		m.ui("window_relayout", m.win)
		m.ui("window_invalidate", m.win)
	}
}

func (r bounds) onSplitter(x, y float32) bool {
	return r.r > r.l && x >= r.l-4 && x <= r.r+4 && y >= r.t && y < r.b
}

// Treat the four DIP on either side of the hairline as part of the grip.
// The cursor and the button-down handler must always use the same test.
func (m *listMouse) splitterAt(x, y float32) string {
	if !m.enabled() || m.expanded || m.gesture != nil {
		return ""
	}
	for _, s := range []struct {
		widget uintptr
		key    string
		hidden bool
	}{{m.treeGrip, "treeWidth", m.a.cfg.HideTree}, {m.peekGrip, "previewWidth", m.a.cfg.HidePreview || m.finder.Pane}} {
		if s.hidden || s.widget == 0 {
			continue
		}
		if m.rect(s.widget).onSplitter(x, y) {
			return s.key
		}
	}
	return ""
}

// The visible divider is a hairline, but its highlight covers the entire grab area.
func (m *listMouse) setHotGrip(key string) {
	var next int
	switch key {
	case "treeWidth":
		next = 1
	case "previewWidth":
		next = 2
	}
	if next != m.hotGrip && m.setField != nil {
		m.hotGrip = next
		m.setField("gripHot", next)
		m.ui("window_invalidate", m.win)
	}
}

func (m *listMouse) beginSplitter(x, y float32, double bool) bool {
	key := m.splitterAt(x, y)
	if key == "" {
		return false
	}
	if double {
		m.enqueue(command{Op: "pref", Text: key})
		return true
	}
	d := &splitterDrag{key: key, start: x}
	if !m.a.cfg.HideTree {
		r := m.rect(m.find("directory"))
		d.tree = int(r.r - r.l)
	}
	if !m.a.cfg.HidePreview {
		r := m.rect(m.find("inspector"))
		d.peek = int(r.r - r.l)
	}
	d.width = d.tree
	if key == "previewWidth" {
		d.width = d.peek
	}
	m.splitter = d
	m.setHotGrip(key)
	if visible, _, _ := user.NewProc("IsWindowVisible").Call(owner); visible != 0 {
		user.NewProc("SetCapture").Call(owner)
	}
	return true
}
func (m *listMouse) dragSplitter(x float32) {
	d := m.splitter
	if d == nil {
		return
	}
	cfg := m.a.cfg
	cfg.TreeWidth, cfg.PreviewWidth = d.tree, d.peek
	delta := int(math.Round(float64(x - d.start)))
	if d.key == "treeWidth" {
		cfg.TreeWidth = min(maxTree, max(minTree, d.width+delta))
	} else {
		cfg.PreviewWidth = min(maxPeek, max(minPeek, d.width-delta))
	}
	r := m.rect(m.find("browser"))
	d.tree, d.peek = panelWidths(int(r.r-r.l), cfg, d.key)
	m.sizePanels()
}
func (m *listMouse) endSplitter(cancel bool) {
	d := m.splitter
	if d == nil {
		return
	}
	m.splitter = nil
	if cancel {
		m.setHotGrip("")
	}
	if hwnd, _, _ := user.NewProc("GetCapture").Call(); hwnd == owner {
		user.NewProc("ReleaseCapture").Call()
	}
	width := d.tree
	if d.key == "previewWidth" {
		width = d.peek
	}
	if !cancel && width != d.width {
		m.a.act(command{Op: "pref", Text: d.key, Index: width})
	}
	m.sizePanels()
}

func (m *listMouse) historyKey(forward bool) {
	if forward && m.a.v.CanForward {
		m.enqueue(command{Op: "forwardDir"})
	}
	if !forward && m.a.v.CanBack {
		m.enqueue(command{Op: "backDir"})
	}
}

// Consume both halves of XBUTTON to stop DefWindowProc from turning the same
// click into a second browser command. Some drivers send only WM_APPCOMMAND.
func (m *listMouse) historyButton(msg, wp, lp uintptr) bool {
	if m.a.v.Dialog != nil || m.a.v.Busy || (!m.enabled() && m.a.v.listing() && m.a.v.Settings == 0) || m.gesture != nil || m.splitter != nil {
		return false
	}
	var button uintptr
	switch msg {
	case 0x20b, 0x20c, 0x20d:
		button = (wp >> 16) & 0xffff
		if msg != 0x20c {
			return button == 1 || button == 2
		}
	case 0x319:
		button = (lp >> 16) & 0xfff
	case 0x100, 0x104:
		if (wp == 37 || wp == 39) && (lp&(1<<29) != 0 || keyDown(18)) {
			m.historyKey(wp == 39)
			return true
		}
		if wp != 0xa6 && wp != 0xa7 {
			return false
		}
		button = wp - 0xa5
	default:
		return false
	}
	if button != 1 && button != 2 {
		return false
	}
	m.historyKey(button == 2)
	return true
}
