//go:build !portable

package main

import (
	"math"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// Each surface draws only a small patch surrounding the pointer. Reuse the
// premultiplied BGRA scratch buffer and stop invalidating once the wave ends.
type homeGlow struct {
	canvases, surfaces            [3]uintptr
	pixels                        []byte
	x, y, cx, cy                  float32
	active                        int
	start, last, leave            time.Time
	dirty, enabled, dark, rounded bool
}

func (m *listMouse) installHomeGlow(rounded bool) {
	g := &m.glow
	g.active = -1
	g.enabled = clientAnimations()
	g.rounded = rounded
	draw := syscall.NewCallback(func(_ uintptr, ctx uintptr, r *bounds, index uintptr) uintptr {
		if r != nil && g.active == int(index) {
			g.draw(m, ctx, m.rect(g.surfaces[index]))
		}
		return 0
	})
	for i, name := range []string{"glowDrop", "glowNew", "glowBrowse"} {
		g.surfaces[i] = m.find([]string{"heroDrop", "new", "explore"}[i])
		g.canvases[i] = m.find(name)
		m.ui("custom_on_draw", g.canvases[i], draw, uintptr(i))
	}
}
func (m *listMouse) homeMove(x, y float32) {
	g := &m.glow
	if !g.enabled {
		return
	}
	now := time.Now()
	for i, w := range g.surfaces {
		r := m.rect(w)
		if !within(r, x, y) {
			continue
		}
		if i != g.active || !g.leave.IsZero() {
			g.active = i
			g.start = now
			g.leave = time.Time{}
			g.cx = x
			g.cy = y
		}
		g.x = x
		g.y = y
		g.dirty = true
		return
	}
	if g.active >= 0 && g.leave.IsZero() {
		g.leave = now
	}
}
func (g *homeGlow) animating() bool {
	return g.active >= 0 && (g.dirty || !g.leave.IsZero() || g.last.Sub(g.start) <= 850*time.Millisecond)
}
func (m *listMouse) tickGlow(show, dark bool) {
	g := &m.glow
	if g.active < 0 {
		return
	}
	if !show {
		g.active = -1
		return
	}
	now := time.Now()
	if !g.animating() {
		return
	}
	if now.Sub(g.last) < 14*time.Millisecond {
		return
	}
	if !g.leave.IsZero() && now.Sub(g.leave) > 200*time.Millisecond {
		g.active = -1
	}
	g.last = now
	g.dirty = false
	g.dark = dark
	m.ui("window_invalidate", m.win)
}
func (g *homeGlow) draw(m *listMouse, ctx uintptr, r bounds) {
	const radius = 178
	b := bounds{max(r.l, g.x-radius), max(r.t, g.y-radius), min(r.r, g.x+radius), min(r.b, g.y+radius)}
	w, h := int(b.r-b.l), int(b.b-b.t)
	if w <= 0 || h <= 0 {
		return
	}
	if g.pixels == nil {
		g.pixels = make([]byte, 4*(2*radius)*(2*radius))
	}
	pixels := g.pixels[:4*w*h]
	clear(pixels)
	t := max(0., min(1., time.Since(g.start).Seconds()/.85))
	strength := min(1., t*7)
	if !g.leave.IsZero() {
		strength *= max(0., 1-time.Since(g.leave).Seconds()*5)
	}
	if !g.dark {
		strength *= .8
	}
	colors := [3][3]int{{255, 163, 55}, {178, 213, 32}, {255, 116, 107}}
	c := colors[g.active]
	wave := float32(138 * (1 - (1-t)*(1-t)))
	var corner float32
	if g.rounded {
		corner = 16
		if g.active == 0 {
			corner = 18
		}
	}
	for j := 0; j < h; j++ {
		y := b.t + float32(j)
		dy := y - g.y
		for i := 0; i < w; i++ {
			x := b.l + float32(i)
			dx := x - g.x
			soft := 1 - (dx*dx+dy*dy)/(radius*radius)
			if soft <= 0 {
				continue
			}
			if corner > 0 {
				u, v := max(0, corner-min(x-r.l, r.r-x)), max(0, corner-min(y-r.t, r.b-y))
				if u*u+v*v > corner*(corner-1) {
					continue
				}
			}
			a := soft * soft * 42
			if t < 1 {
				px, py := x-g.cx, y-g.cy
				d := math.Abs(math.Sqrt(float64(px*px+py*py)) - float64(wave))
				a += float32(max(0., 1-d/2.2)*105*(1-t)) * soft
			}
			if int(x-r.l)%15 < 2 && int(y-r.t)%15 < 2 {
				a += soft * soft * 62
			}
			alpha := int(float64(a) * strength)
			offset := (j*w + i) * 4
			for k, val := range c {
				pixels[offset+k] = byte(val * alpha / 255)
			}
			pixels[offset+3] = byte(alpha)
		}
	}
	m.ui("draw_bitmap", ctx, uintptr(unsafe.Pointer(&pixels[0])), uintptr(w), uintptr(h), uintptr(w*4), uintptr(unsafe.Pointer(&b)))
	runtime.KeepAlive(pixels)
	runtime.KeepAlive(&b)
}
