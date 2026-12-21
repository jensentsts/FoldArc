//go:build !portable

package main

import "slices"

// A quick look follows the sorted/filtered order without creating any file
// entries or history visits. Only retain the index and viewport, not a book.
type quickLook struct {
	tab                *managerTab
	visit              uint64
	dir, index, count  int
	y                  float32
	changed, returning bool
}

func (m *listMouse) beginLook() {
	a := m.a
	q := quickLook{visit: a.v.Visit, dir: a.v.Dir, index: -1}
	switch {
	case a.v.Collection && a.v.LocationPicked > 0:
		q.index, q.count = a.v.LocationPicked-1, len(a.v.Locations)
	case a.v.Selected == 1:
		for id := range a.selection {
			q.index = slices.Index(a.order, id)
		}
		if q.index >= 0 {
			q.count = len(a.order)
		}
	}
	if len(a.v.Rows) > 0 {
		q.y = m.scrollPosition()
	}
	m.look = q
	m.setField("lookIndex", q.index)
	m.setField("lookCount", q.count)
}

func (m *listMouse) lookKey(k uintptr) bool {
	switch k {
	case 37, 38, 33:
		m.stepLook(-1)
	case 39, 40, 34:
		m.stepLook(1)
	case 35:
		m.stepLook(m.look.count)
	case 36:
		m.stepLook(-m.look.count)
	default:
		return false
	}
	return true
}

func (m *listMouse) stepLook(delta int) {
	q, a := &m.look, m.a
	if q.count < 2 || !m.expanded || q.visit != a.v.Visit || q.dir != a.v.Dir {
		return
	}
	i := min(q.count-1, max(0, q.index+delta))
	if i == q.index {
		return
	}
	if a.v.Collection {
		if len(a.v.Locations) != q.count {
			return
		}
		a.act(command{Op: "pickLocation", Index: i})
	} else {
		if len(a.order) != q.count || a.v.Selected != 1 {
			return
		}
		if i < a.v.Offset || i >= a.v.Offset+len(a.v.Rows) {
			a.nav.offset = a.windowStart(i - a.rowCapacity()/2)
		}
		a.act(command{Op: "select", Index: a.order[i]})
	}
	q.index, q.changed = i, true
	m.setField("lookIndex", i)
}

// Do this only *after* the row template and restored widths have been laid
// out. Keep the old offset unless the newly selected entry lies outside it.
func (m *listMouse) restoreList() {
	q, a := &m.look, m.a
	if !q.returning || !m.enabled() {
		return
	}
	q.returning = false
	if q.visit != a.v.Visit || q.dir != a.v.Dir {
		return
	}
	if a.v.Collection {
		if q.changed {
			m.showDrive()
		}
		return
	}
	if len(a.v.Rows) == 0 {
		return
	}
	y := q.y
	if q.changed && q.index >= 0 {
		rect := m.rect(m.scroll)
		top := float32((q.index+a.v.leadingSlots())/m.across()) * m.rowHeight()
		y = min(top, max(y, top+m.rowHeight()-(rect.b-rect.t)))
	}
	m.ui("debug_scroll_set", m.scroll, dip(max(0, y)))
}

func (m *listMouse) moveDrive(key uintptr) {
	v := &m.a.v
	if len(v.Locations) == 0 {
		return
	}
	i := v.LocationPicked - 1
	cols := max(1, m.geometry.Drive.Columns)
	switch key {
	case 36, 33:
		i = 0
	case 35, 34:
		i = len(v.Locations) - 1
	case 37:
		i--
	case 39:
		i++
	case 38:
		i -= cols
	case 40:
		if i < 0 {
			i = 0
		} else {
			i += cols
		}
	}
	i = max(0, min(i, len(v.Locations)-1))
	m.a.act(command{Op: "pickLocation", Index: i})
	m.showDrive()
}

func (m *listMouse) showDrive() {
	i := m.a.v.LocationPicked - 1
	g := m.geometry.Drive
	if i < 0 || g.Columns < 1 {
		return
	}
	scroll := m.find("driveScroll")
	clip := m.rect(scroll)
	first := m.rect(m.find("driveTile"))
	if first.b <= first.t {
		return
	}
	top := first.t + float32(i/g.Columns*g.Height)
	dy := min(0, top-clip.t) + max(0, top+float32(g.Height)-clip.b)
	if dy != 0 {
		offset := clip.t + 46 - first.t // heading padding, label and gap
		m.ui("debug_scroll_set", scroll, dip(max(0, offset+dy)))
	}
}
