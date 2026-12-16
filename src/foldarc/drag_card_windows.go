//go:build !portable

package main

import (
	"bytes"
	"image/png"
	"runtime"
	"syscall"
	"unsafe"
)

// Core UI stores child rectangles in window coordinates. Moving a container
// alone leaves its labels and images behind until the next layout. Paint all
// parts relative to one pinned canvas instead, with no layout per mouse move.
type dragCard struct {
	name    *uint16
	icon    string
	picture *frame
	dark    bool
}

func (m *listMouse) installDragCard() {
	m.ghost = m.find("dragGhost")
	m.ui("widget_set_visible", m.ghost, 0)
	m.ui("widget_set_layout_pinned", m.ghost, 1)
	draw := syscall.NewCallback(func(_ uintptr, ctx uintptr, r *bounds, _ uintptr) uintptr {
		if card := m.dragCard; card != nil && r != nil {
			card.draw(m, ctx, *r)
		}
		return 0
	})
	m.ui("custom_on_draw", m.ghost, draw, 0)
}

// Snapshot the item once, before a hovered folder can replace the visible
// list. The only PNGs decoded here are the existing, bounded tile cache.
func (m *listMouse) makeDragCard(g *gesture) *dragCard {
	var name, icon string
	var picture *frame
	if g.root == 0 {
		for _, r := range m.a.v.Rows {
			if r.ID != g.id {
				continue
			}
			name, icon = r.Display, r.Icon
			if name == "" {
				name = r.Name
			}
			if t := &m.a.tiles; t.book == m.a.b && m.geometry.Mode >= 2 {
				if data := t.items[g.id].data; len(data) > 0 {
					if im, err := png.Decode(bytes.NewReader(data)); err == nil {
						picture = takeDecodedPreview(im)
					}
				}
			}
			if picture == nil && m.assets != nil {
				picture = m.assets.icons[m.a.iconKey(r)].bitmap
			}
			break
		}
	} else if g.root > 0 {
		for _, node := range m.a.v.Tree {
			if node.TabID == g.root {
				name, icon = node.Name, node.Icon
				break
			}
		}
	}
	if name == "" {
		return nil
	}
	card := &dragCard{icon: icon, picture: picture, dark: m.a.cfg.dark()}
	if g.root != 0 {
		// Only tab reordering paints on our own canvas. Shell drag images
		// fit the filename to the space left by the actual number of paths.
		name, _ = shortCrumb(name, 150)
	}
	card.name = wide(name)
	return card
}

func dragCardBounds(x, y, w, h float32) bounds {
	const width, height = 216, 54
	left, top := x+16, y+18
	if left+width > w {
		left = x - 16 - width
	}
	if top+height > h {
		top = y - 18 - height
	}
	left, top = max(0, left), max(0, top)
	return bounds{left, top, left + width, top + height}
}

var dragClientRect = user.NewProc("GetClientRect")

func dragViewport() (float32, float32) {
	var rc [4]int32
	dragClientRect.Call(owner, uintptr(unsafe.Pointer(&rc[0])))
	k := scaleFor(owner)
	return float32(rc[2]) * k, float32(rc[3]) * k
}

func (m *listMouse) paintGhost(g *gesture, x, y, w, h float32) {
	if m.ghost == 0 {
		return
	}
	fresh := m.dragCard == nil
	if fresh {
		m.dragCard = m.makeDragCard(g)
		if m.dragCard == nil {
			return
		}
	}
	r := dragCardBounds(x, y, w, h)
	m.ui("widget_set_rect", m.ghost, uintptr(unsafe.Pointer(&r)))
	runtime.KeepAlive(&r)
	if fresh {
		m.ui("widget_set_visible", m.ghost, 1)
	}
	m.ui("window_invalidate", m.win)
}

func (m *listMouse) clearGhost() {
	if m.dragCard != nil {
		m.dragCard = nil
		m.ui("widget_set_visible", m.ghost, 0)
		m.ui("window_invalidate", m.win)
	}
}

func (d *dragCard) draw(m *listMouse, ctx uintptr, r bounds) {
	fill := func(b bounds, radius float32, c scrollInk) {
		if !m.glow.rounded {
			radius = 0
		}
		m.ui("draw_fill_rounded_rect", ctx, uintptr(unsafe.Pointer(&b)), dip(radius), dip(radius), uintptr(unsafe.Pointer(&c)))
		runtime.KeepAlive(&b)
		runtime.KeepAlive(&c)
	}
	text := func(s *uint16, b bounds, color scrollInk, size float32, align uintptr) {
		m.ui("draw_text_ex", ctx, uintptr(unsafe.Pointer(s)), uintptr(unsafe.Pointer(&b)), uintptr(unsafe.Pointer(&color)), dip(size), align, 0)
		runtime.KeepAlive(s)
		runtime.KeepAlive(&b)
		runtime.KeepAlive(&color)
	}
	bg, fg := ink(0xfafcff), ink(0x1b2a45)
	if d.dark {
		bg, fg = ink(0x292c32), ink(0xf4f7ff)
	}
	x, y := r.l, r.t
	fill(bounds{x + 1, y + 2, x + 209, y + 49}, 9, scrollInk{0, 0, 0, .13})
	fill(bounds{x, y, x + 208, y + 46}, 9, ink(0x4a93df))
	fill(bounds{x + 1, y + 1, x + 207, y + 45}, 8, bg)
	m.drawListIcon(ctx, d.picture, d.icon, x+11, y+10, 26)
	text(d.name, bounds{x + 46, y + 1, x + 197, y + 45}, fg, 13, 0)
}
