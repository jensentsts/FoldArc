//go:build !portable

package main

import (
	"runtime"
	"unsafe"
)

func (m *listMouse) inTree(x, y float32) bool {
	return !m.expanded && !m.a.cfg.HideTree && within(m.rect(m.find("directory")), x, y)
}

func (m *listMouse) beginRootDrag(x, y float32) bool {
	id := m.rootAt(x, y)
	if id == 0 || x < m.rect(m.find("treeNode")).l+20 || x >= m.rect(m.find("treeScroll")).r-12 {
		return false
	}
	for _, n := range m.a.v.Tree {
		if n.TabID != id {
			continue
		}
		m.gesture = &gesture{root: id, id: n.ID, focused: n.Focused, x: x, y: y}
		m.ui("window_focus_widget", m.win, 0)
		if visible, _, _ := user.NewProc("IsWindowVisible").Call(owner); visible != 0 {
			user.NewProc("SetCapture").Call(owner)
		}
		return true
	}
	return false
}

func (m *listMouse) hideDrop() {
	m.ui("widget_set_visible", m.overlay, 0)
	m.ui("window_invalidate", m.win)
}

// Keep internal drags in the window. Only start an external transfer (which
// may have to unpack the files) when the pointer actually leaves it.
func (m *listMouse) trackTreeDrag(x, y float32, releasing bool) {
	g := m.gesture
	if !g.dragging && abs32(g.x-x) < 4 && abs32(g.y-y) < 4 {
		return
	}
	g.dragging = true
	g.pointerX, g.pointerY = x, y
	wasOver := g.target != 0
	g.target = 0
	if !m.inTree(x, y) {
		if wasOver {
			m.hideDrop()
		}
		if g.files && !releasing {
			var rc [4]int32
			user.NewProc("GetClientRect").Call(owner, uintptr(unsafe.Pointer(&rc[0])))
			dpi, _, _ := user.NewProc("GetDpiForWindow").Call(owner)
			k := float32(96) / float32(max(96, dpi))
			if x < 0 || y < 0 || x >= float32(rc[2])*k || y >= float32(rc[3])*k {
				m.gesture = nil
				m.enqueue(command{Op: "dragFiles"})
			}
		}
		return
	}
	clip := m.rect(m.find("treeScroll"))
	paint := bounds{clip.l + 4, clip.t + 2, clip.r - 8, clip.b - 2}
	if g.files {
		g.target = -1
		if wasOver {
			return
		}
	} else {
		first := m.rect(m.find("treeNode"))
		step := first.b - first.t + 2
		var line float32
		for i, n := range m.a.v.Tree {
			top := first.t + float32(i)*step
			if n.TabID <= 0 {
				if g.target != 0 {
					line = top + step - 1
				}
				continue
			}
			if y < top+step/2 {
				g.target, g.after, line = n.TabID, false, top-1
				break
			}
			g.target, g.after, line = n.TabID, true, top+step-1
		}
		if g.target == 0 {
			m.hideDrop()
			return
		}
		line = max(clip.t+2, min(clip.b-2, line))
		paint.t, paint.b = line-1.5, line+1.5
	}
	m.ui("widget_set_visible", m.overlay, 1)
	m.ui("widget_set_rect", m.overlay, uintptr(unsafe.Pointer(&paint)))
	runtime.KeepAlive(&paint)
	m.ui("window_invalidate", m.win)
}

func (m *listMouse) scrollRoots(g *gesture) {
	scroll := m.find("treeScroll")
	clip := m.rect(scroll)
	delta := float32(0)
	if g.pointerY < clip.t+14 {
		delta = -10
	} else if g.pointerY > clip.b-14 {
		delta = 10
	}
	if delta != 0 {
		top := m.rect(m.find("treeNode")).t
		m.ui("debug_scroll_set", scroll, dip(max(0, clip.t+7-top+delta)))
		m.trackTreeDrag(g.pointerX, g.pointerY, false)
	}
}

func (m *listMouse) endTreeDrag(g *gesture) {
	switch {
	case g.files:
		if g.target != 0 {
			m.enqueue(command{Op: "treeDrop"})
		}
	case !g.dragging:
		if g.focused {
			m.enqueue(command{Op: "dir", Index: g.id})
		} else {
			m.enqueue(command{Op: "switchRoot", Index: g.root})
		}
	case g.target > 0 && g.root != g.target:
		c := command{Op: "moveRoot", Index: g.root, End: g.target}
		if g.after {
			c.Mode = "after"
		}
		m.enqueue(c)
	}
}
