//go:build !portable

package main

import (
	"math"
	"runtime"
	"time"
	"unsafe"
)

func dip(v float32) uintptr                   { return uintptr(math.Float32bits(v)) }
func (m *listMouse) zoomOf(w uintptr) float32 { return float32(m.ui("foldarc_zoom", w)) / 1e6 }
func (m *listMouse) panOf(w uintptr) (float32, float32) {
	var x, y float32
	m.ui("gh_img_view_get_pan", w, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y)))
	runtime.KeepAlive(&x)
	runtime.KeepAlive(&y)
	return x, y
}
func within(r bounds, x, y float32) bool      { return x >= r.l && x < r.r && y >= r.t && y < r.b }
func panLimit(h int, z, span float32) float32 { return max(0, (float32(h)*z-span)/2) }

// Resize relative to the previous scale, retaining the point under the
// centre of the viewport. A page turn keeps the reader's zoom level.
func (m *listMouse) layoutPage(w uintptr, d *previewData, old, r bounds, turn bool, previous float32) {
	if r.r <= r.l || r.b <= r.t {
		return
	}
	f := d.frame
	if turn {
		if d.Page == 0 {
			m.ui("gh_img_view_fit", w)
			return
		}
		z := (r.r - r.l) / float32(f.w)
		if previous > 0 {
			z *= previous
		}
		m.ui("gh_img_view_set_zoom", w, dip(z))
		z = m.zoomOf(w)
		y := (float32(f.h)*z - (r.b - r.t)) / 2
		// Short pages still start at the top. A negative offset counters
		// Core UI's automatic centering in a tall inspector.
		if d.reverse && y > 0 {
			y = -y
		}
		x := min(float32(0), (float32(f.w)*z-(r.r-r.l))/2)
		m.ui("gh_img_view_set_pan", w, dip(x), dip(y))
		return
	}
	if old.r <= old.l || old.b <= old.t {
		return
	}
	base := func(b bounds) float32 {
		width := (b.r - b.l) / float32(f.w)
		if d.Page > 0 {
			return width
		}
		return min(width, (b.b-b.t)/float32(f.h))
	}
	factor := base(r) / base(old)
	z := m.zoomOf(w)
	if z <= 0 {
		return
	}
	x, y := m.panOf(w)
	m.ui("gh_img_view_set_zoom", w, dip(z*factor))
	newZoom := m.zoomOf(w)
	factor = newZoom / z
	if d.Page > 0 {
		oldEdge := (float32(f.h)*z - (old.b - old.t)) / 2
		newEdge := (float32(f.h)*newZoom - (r.b - r.t)) / 2
		// Preserve the reading position for a tall page and pin the top
		// after expanding a short one. Resizing is independent of paging.
		if oldEdge > 0 && newEdge > 0 {
			y = newEdge * max(float32(-1), min(float32(1), y/oldEdge))
		} else {
			y = newEdge
		}
		if float32(f.w)*newZoom <= r.r-r.l+0.5 {
			x = (float32(f.w)*newZoom - (r.r - r.l)) / 2
		} else {
			x *= factor
		}
		m.ui("gh_img_view_set_pan", w, dip(x), dip(y))
		return
	}
	m.ui("gh_img_view_set_pan", w, dip(x*factor), dip(y*factor))
}

func (m *listMouse) wheel(x, y, delta float32, ctrl bool) bool {
	gallery := m.gallery()
	demo := m.a.v.Settings == 5 && m.demo.frame != nil && within(m.demo.rect, x, y)
	if !demo && !gallery && !m.enabled() || delta == 0 {
		return false
	}
	a := m.a
	dir := 1
	if delta > 0 {
		dir = -1
	}
	var f *frame
	var w uintptr
	if demo {
		w, f = m.find("demoCanvas"), m.demo.frame
	} else if gallery {
		w = m.find("canvas")
		f = a.current
	} else if !a.previewHidden() && within(m.rect(m.find("inspector")), x, y) {
		if m.reading != nil {
			return false
		}
		if a.peek.data != nil {
			f = a.peek.data.frame
		}
		if f == nil {
			if ctrl {
				m.textStep = max(-3, min(6, m.textStep-dir))
				m.setField("textStep", m.textStep)
				m.ui("window_relayout", m.win)
			}
			return ctrl
		}
		w = m.find("peekCanvas")
	} else if ctrl && !m.expanded && within(m.rect(m.find("grid")), x, y) {
		m.enqueue(command{Op: "pref", Text: "zoom", Index: a.cfg.Table.scale() - dir*10})
		return true
	} else {
		return false
	}
	if f == nil {
		return false
	}
	r := m.rect(w)
	if !within(r, x, y) && gallery {
		return false
	}
	z := m.zoomOf(w)
	if ctrl != a.cfg.WheelZoom {
		if !within(r, x, y) {
			x, y = (r.l+r.r)/2, (r.b+r.t)/2
		}
		m.ui("gh_img_view_set_zoom_around", w, dip(z*float32(math.Pow(1.14, float64(delta)))), dip(x), dip(y))
		if demo {
			m.syncDemo()
		}
		m.ui("window_invalidate", m.win)
		return true
	}
	h := f.h
	if m.ui("gh_img_view_get_rotation", w)%180 != 0 {
		h = f.w
	}
	limit := panLimit(h, z, r.b-r.t)
	px, py := m.panOf(w)
	if limit > 0.5 && (delta > 0 && py < limit-.5 || delta < 0 && py > -limit+.5) {
		m.ui("gh_img_view_set_pan", w, dip(px), dip(min(limit, max(-limit, py+delta*64))))
		m.ui("window_invalidate", m.win)
	} else if !demo && time.Since(m.lastTurn) > pageDelay(gallery, a.v.Preview.SheetName) {
		if gallery {
			m.enqueue(command{Op: "step", Index: dir})
		} else if a.v.Preview.Pages > 1 {
			m.enqueue(command{Op: "previewPage", Index: dir})
		}
		m.lastTurn = time.Now()
	}
	return true
}

func pageDelay(gallery bool, sheet string) time.Duration {
	if !gallery && sheet != "" {
		return 70 * time.Millisecond
	}
	return 160 * time.Millisecond
}
