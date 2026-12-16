//go:build !portable

package main

func (m *listMouse) inTree(x, y float32) bool {
	return !m.expanded && !m.a.cfg.HideTree && within(m.rect(m.find("directory")), x, y)
}

func (m *listMouse) beginRootDrag(x, y float32) bool {
	id := m.rootAt(x, y)
	if id == 0 || x < m.treeStart().l+20 || x >= m.rect(m.find("treeScroll")).r-12 {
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

// Reorder workbench tabs. Files always use the system drag source.
func (m *listMouse) trackTreeDrag(x, y float32) {
	g := m.gesture
	if !g.dragging && abs32(g.x-x) < 4 && abs32(g.y-y) < 4 {
		return
	}
	g.dragging = true
	g.pointerX, g.pointerY = x, y
	wasOver := g.target != 0 || g.shelf != 0
	g.target, g.shelf = 0, 0
	w, h := dragViewport()
	m.paintGhost(g, x, y, w, h)
	inTree := m.inTree(x, y)
	// A tab dropped in the middle of a shelf row sends the saved archive.
	// Preserve the insertion strips on both edges for tab reordering.
	if m.a.tab(g.root) != nil {
		if inTree {
			if id := m.rootAt(x, y); id > shelfBase && m.a.cfg.acceptsFiles(id-shelfBase) {
				r := m.treeRowBounds(y)
				if y >= r.t+6 && y < r.b-6 {
					g.shelf = id
					m.paintTreeDrop(r)
					return
				}
			}
		} else if m.a.v.Shelf != 0 && m.a.canReceive(m.a.v.Shelf) && within(m.rect(m.find("grid")), x, y) {
			g.shelf = shelfBase + m.a.v.Shelf
			m.paintTreeDrop(m.rect(m.find("grid")))
			return
		}
	}
	if !inTree {
		if wasOver {
			m.hideDrop()
		}
		return
	}
	clip := m.rect(m.find("treeScroll"))
	paint := bounds{clip.l + 4, clip.t + 2, clip.r - 8, clip.b - 2}
	first := m.treeStart()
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
	m.paintTreeDrop(paint)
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
		top := m.treeStart().t
		m.ui("debug_scroll_set", scroll, dip(max(0, clip.t+7-top+delta)))
		m.trackTreeDrag(g.pointerX, g.pointerY)
	}
}

func (m *listMouse) endTreeDrag(g *gesture) {
	switch {
	case !g.dragging:
		if g.focused {
			m.enqueue(command{Op: "dir", Index: g.id})
		} else {
			m.enqueue(command{Op: "switchRoot", Index: g.root})
		}
	case g.shelf > 0:
		m.enqueue(command{Op: "dropRoot", Index: g.root, End: g.shelf})
	case g.target > 0 && g.root != g.target:
		c := command{Op: "moveRoot", Index: g.root, End: g.target}
		if g.after {
			c.Mode = "after"
		}
		m.enqueue(c)
	}
}
