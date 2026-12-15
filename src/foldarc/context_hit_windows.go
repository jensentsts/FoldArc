//go:build !portable

package main

import (
	"math"
	"runtime"
	"strings"
	"unicode/utf16"
	"unsafe"
)

func (g tableGeometry) fileFont() int {
	switch {
	case g.Zoom > 155:
		return 21
	case g.Zoom > 120:
		return 16
	case g.Zoom < 90:
		return 11
	}
	return 13
}

// Measure only on a context click. A memory DC in logical pixels avoids
// rounding errors at fractional DPI. Never retain a font or a file path.
func nameExtent(text string, size int) float32 {
	if text == "" {
		return 0
	}
	estimate := 0
	for _, r := range text {
		estimate += crumbWidth(r)
		if estimate > 6500 {
			return 4096
		}
	}
	fallback := float32(estimate*size) / 13
	dc, _, _ := iconGDI.NewProc("CreateCompatibleDC").Call(0)
	if dc == 0 {
		return fallback
	}
	defer iconGDI.NewProc("DeleteDC").Call(dc)
	face := wide("Microsoft YaHei UI")
	font, _, _ := iconGDI.NewProc("CreateFontW").Call(uintptr(-size), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 0, 0, uintptr(unsafe.Pointer(face)))
	runtime.KeepAlive(face)
	if font == 0 {
		return fallback
	}
	defer iconGDI.NewProc("DeleteObject").Call(font)
	sel := iconGDI.NewProc("SelectObject")
	old, _, _ := sel.Call(dc, font)
	if old == 0 {
		return fallback
	}
	defer sel.Call(dc, old)
	buf := utf16.Encode([]rune(text))
	var extent [2]int32
	ok, _, _ := iconGDI.NewProc("GetTextExtentPoint32W").Call(dc, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&extent[0])))
	runtime.KeepAlive(buf)
	if ok == 0 {
		return fallback
	}
	return float32(extent[0])
}

// Item selection stays full-width in dense views. Only secondary clicks
// use the visible filename, icon and checkbox as context targets.
func (m *listMouse) contextRowAt(x, y float32, first bounds) int {
	i := m.rowAt(x, y, first)
	v := &m.a.v
	if i == outsideRows || i >= len(v.Rows) {
		return outsideRows
	}
	g := m.geometry
	if g.Mode < 2 && x >= first.r {
		return outsideRows
	}
	if g.Gap > 0 {
		return i
	}
	var label string
	var picture bool
	if i == parentSlot {
		label = "返回上一级目录"
		if v.ArchiveRoot {
			label = "返回所在文件夹"
			if v.Depth > 0 {
				label = "返回外层压缩包"
			}
		}
		label = m.a.translate(label)
	} else {
		r := v.Rows[i]
		label = r.Display
		if g.Mode >= 2 && !v.Draft && v.Shelf != clipID {
			label = r.Name
		}
		if label == "" {
			label = r.Name
		}
		thumb := r.Thumb
		if t := &m.a.tiles; t.book == m.a.b && t.items[r.ID].key != "" {
			thumb = t.items[r.ID].key
		}
		picture = thumb != "" && !strings.HasPrefix(thumb, "type-")
	}
	dx := x - first.l
	font := g.fileFont()
	if g.Mode < 2 {
		left := float32(checkWidth)
		if dx < left {
			return i
		}
		for _, slot := range g.Slots {
			right := left + float32(slot.Width)
			if slot.Key == "name" && dx >= left && dx < right && dx-left < nameExtent(label, font)+12 {
				return i
			}
			left = right
		}
		return outsideRows
	}
	slot := i + v.mountedLead()
	w, h := float32(g.Tile), first.b-first.t
	dx -= float32(slot%m.across()) * w
	dy := y - first.t - float32(slot/m.across())*h
	if i >= 0 && dx < 27 && dy < 27 {
		return i
	}
	icon := float32(g.IconSize)
	iconW := icon
	if picture {
		icon = h - 38
		iconW = w - 16
	}
	line := float32(font) + 5
	top := (h - icon - line - 7) / 2
	center := float32(math.Abs(float64(dx - w/2)))
	if dy >= top-5 && dy <= top+icon+5 && center <= iconW/2+6 || dy >= top+icon+2 && dy <= h-top+5 && center <= min(w-6, nameExtent(label, font)+18)/2 {
		return i
	}
	return outsideRows
}
