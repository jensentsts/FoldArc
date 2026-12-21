//go:build !portable

package main

import (
	"runtime"
	"strconv"
	"unsafe"
)

// Folder tabs are independent of file drag and drop.
// Keep only the stable tab ID: rebuilding the caption can replace UI handles.
type tabDrag struct {
	id        int
	tab, body bounds
	press     bounds
	x, y      float32
	moved     bool
	last      tabHint
}

type tabHint struct {
	Side       string
	Mark       bool
	L, T, W, H float32
}

// Compare normalized distances so tall and wide file areas have the same
// four targets. The center and the surrounding UI are cancellation zones.
func dockAt(r bounds, x, y float32) (string, bounds) {
	if !within(r, x, y) {
		return "", bounds{}
	}
	dx, dy := (x-r.l)/(r.r-r.l)-.5, (y-r.t)/(r.b-r.t)-.5
	if max(abs32(dx), abs32(dy)) < .14 {
		return "", bounds{}
	}
	if abs32(dx) > abs32(dy) {
		mid := (r.l + r.r) / 2
		if dx < 0 {
			r.r = mid
			return "left", r
		}
		r.l = mid
		return "right", r
	}
	mid := (r.t + r.b) / 2
	if dy < 0 {
		r.b = mid
		return "top", r
	}
	r.t = mid
	return "bottom", r
}

func (m *listMouse) tabsReady() bool {
	return m.enabled() && m.a.managerVisible() && !m.finder.Pane && !m.picker.open && !m.volumeOpen
}

// The tab and its preview are sampled from the same rendered controls.
// The previous primary is retained only if it is about to become hidden.
func (m *listMouse) rememberTab(previous, next *paneView) {
	if !previous.Open || !next.Open || m.expanded || m.finder.Pane {
		return
	}
	for _, old := range previous.Items {
		if !old.Active {
			continue
		}
		for _, t := range next.Items {
			if t.ID == old.ID && !t.Active && !t.Peer {
				box := m.rect(m.find("grid"))
				m.ui("foldarc_tab_remember", owner, uintptr(t.ID), uintptr(unsafe.Pointer(&box)))
				runtime.KeepAlive(&box)
				return
			}
		}
		return
	}
}

func (m *listMouse) tabPane(tab *managerTab) bounds {
	if m.expanded {
		if tab == m.a.panes.active {
			return m.rect(m.find("inspector"))
		}
		return bounds{}
	}
	switch tab {
	case m.a.panes.active:
		return m.rect(m.find("grid"))
	case m.a.panes.peerTab():
		return m.rect(m.find("peer" + m.a.panes.peerSide()))
	}
	return bounds{}
}

func (m *listMouse) endTabDrag() {
	drag := m.tabDrag
	if drag == nil {
		return
	}
	m.tabDrag = nil
	if drag.moved {
		m.ui("foldarc_tab_preview", owner, 0, 0, 0, 0)
		m.setField("tabDrag", tabHint{})
		m.ui("window_invalidate", m.win)
	}
	if grab, _, _ := user.NewProc("GetCapture").Call(); grab == owner {
		user.NewProc("ReleaseCapture").Call()
	}
}

// Use the midpoint of each unit, including both halves of a split.
func (m *listMouse) tabGap(x, y float32) (int, float32) {
	strip := m.rect(m.find("folderTabs"))
	tabs := &m.a.panes
	if y < 0 || y >= 36 || x < 0 || x > strip.r+24 || len(tabs.tabs) == 0 {
		return -1, 0
	}
	width := (strip.r - strip.l - 27) / float32(len(tabs.tabs))
	for i, t := range tabs.tabs {
		pair := tabs.pair(t)
		if pair.second == t {
			continue
		}
		mid := float32(i) + 0.5
		if pair.first == t {
			mid += 0.5
		}
		if x < strip.l+mid*width {
			return i, strip.l + float32(i)*width - 1
		}
	}
	return len(tabs.tabs), strip.r - 28
}

func (m *listMouse) tabEvent(msg, wp, lp uintptr) bool {
	d := m.tabDrag
	if d == nil && msg != 0x201 && msg != 0x203 {
		return false
	}
	if d != nil {
		switch msg {
		case 0x1f, 0x215, 8, 0x104, 0x02e0, 5, 0x82, 0x204:
			m.endTabDrag()
			return msg == 0x204
		case 0x100:
			if wp == 27 {
				m.endTabDrag()
			}
			return true
		case 0x200, 0x202:
			if msg == 0x200 && wp&1 == 0 || !m.tabsReady() {
				m.endTabDrag()
				return true
			}
		case 0x201, 0x203, 0x205, 0x20a:
			return true
		default:
			return false
		}
	}
	scale := scaleFor(owner)
	x, y := float32(int16(lp))*scale, float32(int16(lp>>16))*scale
	if d == nil {
		if y >= 36 || !m.tabsReady() {
			return false
		}
		strip := m.find("folderTabs")
		if !within(m.rect(strip), x, y) || !within(m.rect(m.find("tabViewport")), x, y) {
			return false
		}
		for i, tab := range m.a.panes.tabs {
			box := m.childRect(strip, "folderTab"+strconv.Itoa(i))
			if !within(box, x, y) {
				continue
			}
			m.tabDrag = &tabDrag{id: tab.id, press: box, x: x, y: y,
				tab: m.childRect(strip, "tabBody"+strconv.Itoa(i)), body: m.tabPane(tab)}
			if visible, _, _ := user.NewProc("IsWindowVisible").Call(owner); visible != 0 {
				user.NewProc("SetCapture").Call(owner)
			}
			return true
		}
		return false
	}
	d.moved = d.moved || abs32(x-d.x) >= 5 || abs32(y-d.y) >= 5
	var side string
	var rect bounds
	if !m.expanded {
		side, rect = dockAt(m.rect(m.find("paneArea")), x, y)
	}
	gap, line := m.tabGap(x, y)
	if msg == 0x202 {
		m.endTabDrag()
		if d.moved && gap >= 0 {
			m.enqueue(command{Op: "paneMove", Index: d.id, Text: strconv.Itoa(gap)})
		} else if d.moved && side != "" {
			m.enqueue(command{Op: "paneDock", Index: d.id, Text: side})
		} else if d.moved {
			m.offerTab(d.id, lp)
		} else if within(d.press, x, y) && d.id != m.a.panes.active.id {
			m.enqueue(command{Op: "paneSelect", Index: d.id})
		}
		return true
	}
	if d.moved {
		m.ui("foldarc_tab_preview", owner, lp, uintptr(d.id), uintptr(unsafe.Pointer(&d.tab)), uintptr(unsafe.Pointer(&d.body)))
		runtime.KeepAlive(d)
		hint := tabHint{Side: side}
		if gap >= 0 {
			hint.Mark = true
			hint.L = line
		}
		if side != "" {
			hint.L, hint.T = rect.l+4, rect.t+4
			hint.W, hint.H = rect.r-rect.l-8, rect.b-rect.t-8
		}
		if hint != d.last {
			d.last = hint
			m.setField("tabDrag", hint)
			m.ui("window_invalidate", m.win)
		}
	}
	return true
}
