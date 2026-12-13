//go:build !portable

package main

import "math"

type splitterDrag struct {
	key        string
	start      float32
	width      int
	tree, peek int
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
	if d := m.splitter; d != nil {
		tree, peek = d.tree, d.peek
	}
	changed := false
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

func (m *listMouse) beginSplitter(x, y float32, double bool) bool {
	if !m.enabled() {
		return false
	}
	for _, s := range []struct {
		id, key string
		hidden  bool
	}{{"treeGrip", "treeWidth", m.a.cfg.HideTree}, {"previewGrip", "previewWidth", m.a.cfg.HidePreview}} {
		if s.hidden {
			continue
		}
		r := m.rect(m.find(s.id))
		if x < r.l-4 || x > r.r+4 || y < r.t || y >= r.b || r.r <= r.l {
			continue
		}
		if double {
			m.enqueue(command{Op: "pref", Text: s.key})
			return true
		}
		d := &splitterDrag{key: s.key, start: x}
		t, p := m.rect(m.find("directory")), m.rect(m.find("inspector"))
		if !m.a.cfg.HideTree {
			d.tree = int(t.r - t.l)
		}
		if !m.a.cfg.HidePreview {
			d.peek = int(p.r - p.l)
		}
		d.width = d.tree
		if s.key == "previewWidth" {
			d.width = d.peek
		}
		m.splitter = d
		if visible, _, _ := user.NewProc("IsWindowVisible").Call(owner); visible != 0 {
			user.NewProc("SetCapture").Call(owner)
		}
		return true
	}
	return false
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

// Consume both halves of XBUTTON to stop DefWindowProc from turning the same
// click into a second browser command. Some drivers send only WM_APPCOMMAND.
func (m *listMouse) historyButton(msg, wp, lp uintptr) bool {
	if !m.enabled() || m.gesture != nil || m.splitter != nil {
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
		if wp != 0xa6 && wp != 0xa7 {
			return false
		}
		button = wp - 0xa5
	default:
		return false
	}
	switch button {
	case 1:
		if m.a.v.CanBack {
			m.enqueue(command{Op: "backDir"})
		}
	case 2:
		if m.a.v.CanForward {
			m.enqueue(command{Op: "forwardDir"})
		}
	default:
		return false
	}
	return true
}
