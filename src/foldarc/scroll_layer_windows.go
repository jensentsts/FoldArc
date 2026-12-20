//go:build !portable

package main

import (
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// During long thumb drags, keep one scroll surface at the full document
// height. Rebinding the repeated UIX controls once per jump costs much more
// than drawing the visible rows. Normal controls return after the last jump.
type scrollLayer struct {
	canvas, steady uintptr
	active, dark   bool
	changed        time.Time
}

func (m *listMouse) installScrollLayer() {
	g := &m.glide
	g.canvas, g.steady = m.find("glide"), m.find("steadyRows")
	m.ui("widget_set_visible", g.canvas, 0)
	draw := syscall.NewCallback(func(_ uintptr, ctx uintptr, rect *bounds, _ uintptr) uintptr {
		if g.active && rect != nil {
			m.drawScrollRows(ctx, *rect)
		}
		return 0
	})
	m.ui("custom_on_draw", g.canvas, draw, 0)
}

func (m *listMouse) firstRect() bounds {
	if !m.glide.active {
		if m.a.v.mountedLead() > 0 {
			if m.geometry.Mode >= 2 {
				return m.rect(m.find("parentTile"))
			}
			return m.rect(m.find("parentRow"))
		}
		if m.geometry.Mode >= 2 {
			return m.childRect(m.glide.steady, "firstTile")
		}
		return m.childRect(m.glide.steady, "firstrow")
	}
	r := m.rect(m.glide.canvas)
	r.t += float32(m.a.v.firstSlot()/m.across()) * m.rowHeight()
	r.b = r.t + m.rowHeight()
	if m.geometry.Mode >= 2 {
		r.r = r.l + float32(m.geometry.Tile)
	}
	return r
}

func (m *listMouse) glideRows(previous int, dark bool) bool {
	if m.a.v.mountedLead() > 0 {
		return false // Restore the interactive navigation control at the top.
	}
	g := &m.glide
	if !g.active {
		if g.canvas == 0 || g.steady == 0 || m.geometry.Height == 0 || m.gesture != nil ||
			abs32(float32(previous-m.a.v.Offset)) < float32(m.a.rowCapacity()/2) {
			return false
		}
		g.active = true
		lines := (len(m.a.order) + m.a.v.leadingSlots() + m.across() - 1) / m.across()
		m.ui("widget_set_visible", g.steady, 0)
		m.ui("widget_set_visible", g.canvas, 1)
		m.ui("widget_set_height", g.canvas, dip(float32(lines)*m.rowHeight()))
		m.ui("window_relayout", m.win)
	}
	g.changed, g.dark = time.Now(), dark
	m.ui("window_invalidate", m.win)
	return true
}

func (m *listMouse) endGlide() {
	g := &m.glide
	g.active = false
	m.ui("widget_set_visible", g.canvas, 0)
	m.ui("widget_set_visible", g.steady, 1)
	// setPadding restores both spacers in the same pass as the UIX rows.
	m.a.revision++
}

type scrollInk [4]float32

func ink(rgb uint32) scrollInk {
	return scrollInk{float32(rgb>>16) / 255, float32((rgb>>8)&255) / 255, float32(rgb&255) / 255, 1}
}
func (m *listMouse) drawScrollRows(ctx uintptr, r bounds) {
	text := func(s string, b bounds, c scrollInk, size float32, align uintptr) {
		if s == "" {
			return
		}
		p := wide(s)
		m.ui("draw_text_ex", ctx, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&b)), uintptr(unsafe.Pointer(&c)), dip(size), align, 0)
		runtime.KeepAlive(p)
		runtime.KeepAlive(&b)
		runtime.KeepAlive(&c)
	}
	fill := func(b bounds, c scrollInk) { m.listFill(ctx, b, c) }
	main, sub, selected := ink(0x202020), ink(0x515151), ink(0xdcecff)
	if m.glide.dark {
		main, sub, selected = ink(0xf5f5f5), ink(0xd0d0d0), ink(0x414141)
	}
	font := float32(m.geometry.fileFont())
	clip := m.rect(m.scroll)
	origin := m.rect(m.glide.canvas)
	h, cols := m.rowHeight(), m.across()
	for i, row := range m.a.v.Rows {
		slot := i + m.a.v.Offset + m.a.v.leadingSlots()
		dy := float32(slot/cols) * h
		if origin.t+dy+h <= clip.t {
			continue
		}
		if origin.t+dy >= clip.b {
			break
		}
		left, top, width := r.l, r.t+dy, r.r-r.l-listGutter
		tile := m.geometry.Mode >= 2
		if tile {
			width = float32(m.geometry.Tile)
			left += float32(slot%cols) * width
		}
		if row.Mark != "" {
			pad := float32(m.geometry.Gap) / 2
			xpad := float32(0)
			if tile {
				xpad = pad
			}
			fill(bounds{left + xpad, top + pad, left + width - xpad, top + h - pad}, selected)
			checkHeight := h
			if tile {
				checkHeight = min(h, 29)
			}
			text("✓", bounds{left + 14, top, left + 32, top + checkHeight}, main, 14, 2)
		}
		x, y, sz := left+43, top+(h-17)/2, float32(17)
		if tile {
			sz = float32(m.geometry.IconSize)
			x, y = left+(width-sz)/2, top+(h-24-sz)/2
		}
		m.drawListIcon(ctx, m.assets.rowBitmap(m.a, row), row.Icon, x, y, sz)
		if tile {
			text(row.Display, bounds{left + 6, y + sz + 5, left + width - 6, y + sz + 27}, main, font, 2)
			continue
		}
		fields := [6]string{row.Display, row.Type, row.Size, row.Packed, row.Date, row.Ratio}
		if m.a.sources != nil {
			fields[3] = row.Origin
		}
		if row.Type == "目录" || row.Type == "文件" {
			fields[1] = m.a.translate(row.Type)
		}
		x = left + checkWidth
		for _, slot := range m.geometry.Slots {
			if slot.Width == 0 {
				continue
			}
			color := sub
			if slot.ID == 0 {
				color = main
			}
			right := x + float32(slot.Width)
			text(fields[slot.ID], bounds{x, top, right - 8, top + h}, color, font, 0)
			x = right
		}
	}
}

func (m *listMouse) listFill(ctx uintptr, b bounds, c scrollInk) {
	m.ui("draw_fill_rect", ctx, uintptr(unsafe.Pointer(&b)), uintptr(unsafe.Pointer(&c)))
	runtime.KeepAlive(&b)
	runtime.KeepAlive(&c)
}

func (m *listMouse) drawListIcon(ctx uintptr, f *frame, icon string, x, y, sz float32) {
	fill := func(b bounds, c scrollInk) { m.listFill(ctx, b, c) }
	// No shell queries or image decoding on the draw path.
	if f != nil {
		scale := sz / float32(max(f.w, f.h))
		dx, dy := (sz-float32(f.w)*scale)/2, (sz-float32(f.h)*scale)/2
		dest := bounds{x + dx, y + dy, x + sz - dx, y + sz - dy}
		m.ui("draw_bitmap", ctx, uintptr(unsafe.Pointer(&f.pixels[0])), uintptr(f.w), uintptr(f.h), uintptr(f.w*4), uintptr(unsafe.Pointer(&dest)))
		runtime.KeepAlive(f)
		runtime.KeepAlive(&dest)
	} else if icon == "dir" {
		fill(bounds{x, y, x + sz*.45, y + sz*.4}, ink(0xe89b22))
		fill(bounds{x, y + sz*.19, x + sz, y + sz*.92}, ink(0xffc14a))
	} else {
		color := ink(0x6095d9)
		switch icon {
		case "image", "play":
			color = ink(0x9374d5)
		case "sheet":
			color = ink(0x31a279)
		case "slide":
			color = ink(0xdd7540)
		case "archive":
			color = ink(0x3366be)
		}
		fill(bounds{x + sz*.1, y, x + sz*.9, y + sz}, color)
		fill(bounds{x + sz*.24, y + sz*.35, x + sz*.76, y + sz*.45}, ink(0xffffff))
		fill(bounds{x + sz*.24, y + sz*.56, x + sz*.61, y + sz*.66}, ink(0xffffff))
	}
}
