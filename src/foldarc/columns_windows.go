//go:build !portable

package main

import (
	"math"
)

// Device rows reserve an independent checkbox column. Keep artwork,
// text and the hit target separate at every zoom.
const (
	tileInset   = 2
	tilePadding = 6
	tileGap     = 8
	tileCheck   = 18
	tileChrome  = 2*(tileInset+tilePadding+tileGap) + tileCheck
)

type driveLayout struct {
	Columns, Tile, Icon, Bar, Height int
}

func (g driveLayout) onCheck(x, y float32) bool {
	return x >= 0 && x <= tileInset+tilePadding+tileCheck+tileGap/4 &&
		abs32(y-float32(g.Height)/2) <= tileCheck/2+tileGap/2
}

// Wrapping, scrolling and arrow navigation share these measurements.
func layoutDrives(width, zoom int) driveLayout {
	avail := max(1, width-32)
	icon := min(72, max(36, 48*zoom/100))
	minTile := tileChrome + icon + 152
	cols := max(1, avail/minTile)
	tile := min(minTile+36, avail/cols)
	return driveLayout{Columns: cols, Tile: tile, Icon: icon, Bar: max(1, tile-tileChrome-icon), Height: max(72, icon+18)}
}

type tableGeometry struct {
	Drive                                            driveLayout
	First                                            int
	Slots                                            [6]columnSlot
	Width, Height, Count, Tile, Mode, Zoom, IconSize int
	HintInset, Gap                                   int
}

// Text and column identity are independent of pixel widths. Replacing a
// single table object for every pixel used to refresh every visible cell.
type cellLayout struct {
	Mode, Height, Gap int
	Slots             [6]struct{ Key, Field string }
}

func (g tableGeometry) cells() cellLayout {
	c := cellLayout{Mode: g.Mode, Height: g.Height, Gap: g.Gap}
	for i, s := range g.Slots {
		c.Slots[i].Key, c.Slots[i].Field = s.Key, s.Field
	}
	return c
}

func (m *listMouse) publishTable(old, g tableGeometry) {
	if old.Width == 0 || old.cells() != g.cells() {
		m.setField("cellLayout", g.cells())
	}
	for i, slot := range g.Slots {
		if old.Width == 0 || slot.Width != old.Slots[i].Width {
			m.setField(cellWidths[i], slot.Width)
		}
	}
	m.setField("gridLayout", g)
}

type columnDrag struct {
	slot          columnSlot
	start         float32
	width, hover  int
	resize, moved bool
}

func (m *listMouse) across() int { return max(1, m.geometry.Count) }
func (m *listMouse) sizeTable() {
	if m.expanded || !m.a.v.listing() || m.a.v.Opening || m.a.b == nil {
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
	if side := m.splitSide(); side != "" {
		peer := m.rect(m.find("peer" + side))
		if width := int(peer.r - peer.l); width >= 100 {
			parked := m.tableFor(width, p, true)
			if parked != m.peerGeometry {
				m.setField("peerGrid", parked)
				m.peerGeometry = parked
				m.ui("window_relayout", m.win)
			}
		}
	}
	g := m.tableFor(w, p, false)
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
	// Only switch row templates when crossing between list and tiles.
	// Rebinding both virtual lists on every column resize disrupts row updates.
	if (old.Mode >= 2) != (g.Mode >= 2) {
		m.setField("tileMode", g.Mode >= 2)
	}
	m.publishTable(old, g)
	// Keep the virtualized window aligned to a complete tile row.
	if old.Count != g.Count || old.Mode != g.Mode {
		m.a.nav.offset = m.a.windowStart(m.a.v.Offset)
		m.a.renderRows(true)
		m.a.revision++
	}
	// setPadding already performs layout. A width-only change does not
	// move the virtual list's vertical spacers.
	if old.Count != g.Count || old.Height != g.Height || old.Mode != g.Mode {
		m.setPadding()
	} else {
		m.ui("window_relayout", m.win)
	}
	if anchor >= 0 {
		m.ui("debug_scroll_set", m.scroll, dip(float32(anchor/g.Count*g.Height)))
	}
}

func (m *listMouse) tableFor(w int, p preferences, parked bool) tableGeometry {
	g := tableGeometry{Width: w, Mode: p.Table.Mode, Zoom: p.Table.scale(), Count: 1}
	g.Drive = layoutDrives(w, g.Zoom)
	if g.Mode < 2 {
		g.Height, g.Gap = p.listRowMetrics()
	} else {
		tile := 112
		if g.Mode == 3 {
			tile = 156
		}
		g.Count = min(12, max(1, (w-listGutter)/max(86, tile*g.Zoom/100)))
		g.Tile = (w - listGutter) / g.Count
		g.Height = max(76, (tile-12)*g.Zoom/100)
		// With only one or two tiles across, a large parent tile can cover
		// the centered empty hint. Reserve just enough room below the tile.
		if g.Count <= 2 && !parked && m.a.v.CanUp && len(m.a.v.Rows) == 0 {
			body := m.rect(m.find("listBody"))
			if height := int(body.b - body.t); height > 0 {
				const hintSpace = 96
				g.Height = min(g.Height, max(76, height-hintSpace))
				g.HintInset = min(g.Height, max(0, 2*g.Height+hintSpace-height))
			}
		}
		size := 42
		if g.Mode == 3 {
			size = 64
		}
		g.IconSize = min(g.Tile-16, g.Height-34, size*g.Zoom/100)
		if !p.TiledTight {
			g.Gap = 6
			g.Height += g.Gap
		}
	}
	g.Slots = m.a.columnLayout(w, p)
	// The header observes the current sort directly. A direction change
	// alone cannot move the cells or require two more layout passes.
	for i := range g.Slots {
		g.Slots[i].Direction = 0
	}
	for _, s := range g.Slots {
		if s.Width > 0 {
			g.First = s.Order
			break
		}
	}
	return g
}

// The text stays aligned to the cells. The hover and resize regions start
// seven pixels before the text, at the physical column divider.
const headerInset = 7

func (m *listMouse) headerAt(x, y float32) (columnSlot, bool, bool) {
	r := m.rect(m.find("tableHead"))
	if m.expanded || !m.enabled() || x < r.l+checkWidth-26-headerInset || x >= r.r || y < r.t || y >= r.b {
		return columnSlot{}, false, false
	}
	left := r.l + checkWidth - headerInset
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

// Non-negative results index v.Rows. Keep the up link distinct from empty space.
const (
	parentSlot  = -1
	outsideRows = -2
)

func (m *listMouse) rowAt(x, y float32, first bounds) int {
	if first.b <= first.t || y < first.t || x < first.l {
		return outsideRows
	}
	row := int(math.Floor(float64((y - first.t) / (first.b - first.t))))
	col := 0
	if m.geometry.Mode >= 2 {
		col = int((x - first.l) / float32(max(1, m.geometry.Tile)))
		if col >= m.across() || col < 0 {
			return outsideRows
		}
	}
	h := first.b - first.t
	if inset := float32(m.geometry.Gap) / 2; inset > 0 {
		dy := y - first.t - float32(row)*h
		if dy < inset || dy >= h-inset {
			return outsideRows
		}
		if m.geometry.Mode >= 2 {
			w := float32(m.geometry.Tile)
			dx := x - first.l - float32(col)*w
			if dx < inset || dx >= w-inset {
				return outsideRows
			}
		}
	}
	return row*m.across() + col - m.a.v.mountedLead()
}
