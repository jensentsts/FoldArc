//go:build !portable

package main

import (
	"context"
	"fmt"
	"foldarc/src/ui"
	"runtime"
	"unsafe"
)

// A separate, lazy canvas: no viewer history or current document is touched.
type demoState struct {
	frame          *frame
	rect           bounds
	loading, tried bool
	percent        int
}

func (m *listMouse) syncDemo() {
	d := &m.demo
	if m.a.v.Settings != 5 {
		if d.frame != nil {
			m.ui("gh_img_view_clear", m.find("demoCanvas"))
			*d = demoState{}
		}
		return
	}
	if d.loading {
		return
	}
	if d.frame == nil {
		if d.tried {
			return
		}
		d.loading = true
		updates := m.a.update
		go func() {
			f, err := vectorFrame(context.Background(), ui.Alpine, false)
			updates <- func() {
				d.loading = false
				if m.a.v.Settings != 5 {
					return
				}
				d.tried = true
				if err != nil || f == nil || len(f.pixels) == 0 {
					m.a.status("无法加载预览示例", true)
					return
				}
				d.frame = f
			}
		}()
		return
	}
	w := m.find("demoCanvas")
	f := d.frame
	if d.rect == (bounds{}) {
		m.ui("window_relayout", m.win)
		r := m.rect(w)
		if r.r <= r.l || r.b <= r.t {
			return
		}
		d.rect = r
		info := [8]uint32{uint32(f.w), uint32(f.h), 256, 1}
		m.ui("gh_img_view_set_shadow", w, 0)
		m.ui("gh_img_view_set_wheel_zoom_enabled", w, 0)
		m.ui("gh_img_view_begin", w, m.win, uintptr(unsafe.Pointer(&info)))
		m.ui("gh_img_view_set_preview", w, m.win, uintptr(unsafe.Pointer(&f.pixels[0])), uintptr(f.w), uintptr(f.h), uintptr(f.w*4))
		runtime.KeepAlive(f)
		m.demoControl(command{Op: "demoReset"})
	} else if r := m.rect(w); r != d.rect && r.r > r.l && r.b > r.t {
		m.layoutPage(w, &previewData{frame: f}, d.rect, r, false, 0)
		d.rect = r
	}
	if n := int(m.zoomOf(w)*100 + .5); n != d.percent {
		d.percent = n
		m.setField("demoZoom", fmt.Sprintf("%d%%", n))
	}
}

func (m *listMouse) demoControl(c command) {
	d := &m.demo
	if m.a.v.Settings != 5 || d.frame == nil {
		return
	}
	w := m.find("demoCanvas")
	switch c.Op {
	case "demoFit":
		m.ui("gh_img_view_fit", w)
	case "demoActual":
		m.ui("gh_img_view_reset", w)
	case "demoReset":
		z := max((d.rect.r-d.rect.l)/float32(d.frame.w), 1.12*(d.rect.b-d.rect.t)/float32(d.frame.h))
		m.ui("gh_img_view_set_zoom", w, dip(z))
		m.ui("gh_img_view_set_pan", w, 0, 0)
	case "demoZoom":
		z := m.zoomOf(w)
		if c.Index < 0 {
			z /= 1.25
		} else {
			z *= 1.25
		}
		m.ui("gh_img_view_set_zoom", w, dip(z))
	}
	m.ui("window_invalidate", m.win)
}
