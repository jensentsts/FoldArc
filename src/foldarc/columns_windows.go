//go:build !portable

package main

import (
	"math"
	"runtime"
	"strings"
	"unsafe"
)

type tableGeometry struct {
	First                                  int
	Slots                                  [6]columnSlot
	Width, Height, Count, Tile, Mode, Zoom int
}
type columnDrag struct {
	slot          columnSlot
	start         float32
	width, hover  int
	resize, moved bool
}

func (m *listMouse) across() int { return max(1, m.geometry.Count) }
func (m *listMouse) first() uintptr {
	if m.geometry.Mode >= 2 {
		return m.find("firstTile")
	}
	return m.find("firstrow")
}
func (m *listMouse) sizeTable() {
	if m.expanded || m.a.v.Screen != "list" || m.a.v.Opening || m.a.b == nil {
		return
	}
	r := m.rect(m.find("grid"))
	p := m.a.cfg
	if m.column != nil && m.column.resize {
		p.Table.Width[m.column.slot.ID] = m.column.width
	}
	w := int(r.r - r.l)
	if w < 100 {
		return
	}
	g := tableGeometry{Width: w, Mode: p.Table.Mode, Zoom: p.Table.scale(), Count: 1}
	g.Height = 33
	if p.Compact {
		g.Height = 26
	}
	if g.Mode == 1 {
		g.Height = 28
	}
	g.Height = max(24, g.Height*g.Zoom/100)
	if g.Mode >= 2 {
		tile := 112
		if g.Mode == 3 {
			tile = 156
		}
		g.Count = min(12, max(1, (w-listGutter)/max(86, tile*g.Zoom/100)))
		g.Tile = (w - listGutter) / g.Count
		g.Height = max(76, (tile-12)*g.Zoom/100)
	}
	g.Slots = m.a.columnLayout(w, p)
	for _, s := range g.Slots {
		if s.Width > 0 {
			g.First = s.Order
			break
		}
	}
	if g == m.geometry {
		return
	}
	old := m.geometry
	anchor := -1
	if old.Height > 0 && (old.Count != g.Count || old.Height != g.Height) && len(m.a.v.Rows) > 0 {
		anchor = int(m.scrollPosition()/float32(old.Height)) * max(1, old.Count)
	}
	m.geometry = g
	m.a.tileCols = g.Count
	m.setField("gridLayout", g)
	// Keep the virtualized window aligned to a complete tile row.
	if old.Count != g.Count || old.Mode != g.Mode {
		m.a.nav.offset = m.a.v.Offset / g.Count * g.Count
		m.a.renderRows(true)
		m.a.revision++
	}
	m.ui("window_relayout", m.win)
	m.setPadding()
	if anchor >= 0 {
		m.ui("debug_scroll_set", m.scroll, dip(float32(anchor/g.Count*g.Height)))
	}
	m.ui("window_invalidate", m.win)
}
func (m *listMouse) headerAt(x, y float32) (columnSlot, bool, bool) {
	r := m.rect(m.find("tableHead"))
	if m.expanded || !m.enabled() || x < r.l+checkWidth-26 || x >= r.r || y < r.t || y >= r.b {
		return columnSlot{}, false, false
	}
	left := r.l + checkWidth
	for _, slot := range m.geometry.Slots {
		if slot.Width == 0 {
			continue
		}
		left += float32(slot.Width)
		if x < left+4 {
			return slot, x >= left-5 && m.geometry.Mode == 0, true
		}
	}
	return columnSlot{}, false, false
}
func (m *listMouse) pressHeader(x, y float32, double bool) bool {
	c, edge, ok := m.headerAt(x, y)
	if !ok {
		return false
	}
	if double && edge {
		m.enqueue(command{Op: "pref", Text: "width-" + string(columnIDs[c.ID])})
		return true
	}
	m.column = &columnDrag{slot: c, start: x, width: c.Width, hover: c.Order, resize: edge}
	user.NewProc("SetCapture").Call(owner)
	return true
}
func (m *listMouse) moveHeader(x float32) {
	d := m.column
	if abs32(x-d.start) < 3 && !d.moved {
		return
	}
	d.moved = true
	if d.resize {
		d.width = min(1800, max(fileColumns[d.slot.ID].floor, d.slot.Width+int(x-d.start)))
		m.sizeTable()
	} else {
		r := m.rect(m.find("tableHead"))
		if to, _, ok := m.headerAt(max(r.l+checkWidth, x), r.t+8); ok && d.hover != to.Order {
			d.hover = to.Order
			m.setField("dropColumn", d.hover)
		}
	}
}
func (m *listMouse) endHeader(cancel bool) {
	d := m.column
	if d == nil {
		return
	}
	m.column = nil
	m.setField("dropColumn", -1)
	if hwnd, _, _ := user.NewProc("GetCapture").Call(); hwnd == owner {
		user.NewProc("ReleaseCapture").Call()
	}
	if !cancel {
		if d.resize && d.moved {
			m.a.act(command{Op: "pref", Text: "width-" + string(columnIDs[d.slot.ID]), Index: d.width})
		} else if !d.resize && d.moved && d.hover != d.slot.Order {
			m.a.act(command{Op: "pref", Text: "moveColumn", Index: d.slot.Order*10 + d.hover})
		} else if !d.resize && !d.moved {
			m.enqueue(command{Op: "sort", Text: d.slot.Key})
		}
	}
	m.sizeTable()
}
func (m *listMouse) viewMenu(x, y float32) {
	h, _, _ := user.NewProc("CreatePopupMenu").Call()
	if h == 0 {
		return
	}
	defer user.NewProc("DestroyMenu").Call(h)
	var actions []command
	item := func(label string, checked, disabled bool, c command) {
		actions = append(actions, c)
		var flags uintptr
		if checked {
			flags |= 8
		}
		if disabled {
			flags |= 1
		}
		if label == "" {
			flags = 0x800
		}
		t := wide(m.a.translate(label))
		user.NewProc("AppendMenuW").Call(h, flags, uintptr(len(actions)), uintptr(unsafe.Pointer(t)))
		runtime.KeepAlive(t)
	}
	sep := func() { item("", false, false, command{}) }
	p := m.a.cfg
	for i, name := range []string{"详细信息", "列表视图", "中等图标", "大图标"} {
		item(name, p.Table.Mode == i, false, command{Op: "pref", Text: "mode", Index: i})
	}
	sep()
	for _, id := range p.Table.order() {
		i := strings.IndexRune(columnIDs, id)
		if m.a.v.Local && (i == 3 || i == 5) {
			continue
		}
		item(fileColumns[i].label, p.visibleColumn(i), i == 0, command{Op: "pref", Text: "column", Index: i})
	}
	sep()
	item("按类型排序", m.a.sortBy == "type", false, command{Op: "sort", Text: "type"})
	item("还原默认列", false, false, command{Op: "pref", Text: "columnsReset"})
	item("重置缩放", false, false, command{Op: "pref", Text: "zoom", Index: 100})
	dpi, _, _ := user.NewProc("GetDpiForWindow").Call(owner)
	scale := float32(max(96, dpi)) / 96
	pt := [2]int32{int32(x * scale), int32(y * scale)}
	user.NewProc("ClientToScreen").Call(owner, uintptr(unsafe.Pointer(&pt[0])))
	pick, _, _ := user.NewProc("TrackPopupMenuEx").Call(h, 0x180, uintptr(pt[0]), uintptr(pt[1]), owner, 0)
	if pick > 0 && pick <= uintptr(len(actions)) {
		m.enqueue(actions[pick-1])
	}
}
func (m *listMouse) rowAt(x, y float32, first bounds) int {
	if first.b <= first.t {
		return -1
	}
	row := int(math.Floor(float64((y - first.t) / (first.b - first.t))))
	col := 0
	if m.geometry.Mode >= 2 {
		col = int((x - first.l) / float32(max(1, m.geometry.Tile)))
		if col >= m.across() || col < 0 {
			return -1
		}
	}
	return row*m.across() + col
}
