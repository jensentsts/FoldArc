//go:build !portable

package main

import (
	"math"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

const (
	settingsGlow    = 3
	aboutGlow       = 4
	firstChoiceGlow = 5
)

// The host provides hit bounds. A separate, click-through canvas sits below
// the artwork so moving over an icon or label doesn't restart the wave.
var glowTargets = [...]struct {
	host, canvas string
	color        uint32 // RGB
}{
	{"heroDrop", "glowDrop", 0x37a3ff},
	{"new", "glowNew", 0x20d5b2},
	{"explore", "glowBrowse", 0x6b74ff},
	{"settingsRail", "glowSettings", 0x47b5f2},
	{"aboutHero", "glowAbout", 0x20d5b2},
	{"theme0", "glowTheme0", 0x22c4a2},
	{"theme1", "glowTheme1", 0xf5ad39},
	{"theme2", "glowTheme2", 0x8385ff},
	{"spacing1", "glowSpacing1", 0x429bfa},
	{"spacing0", "glowSpacing0", 0x429bfa},
}

// Each surface draws only a small patch surrounding the pointer. Reuse the
// premultiplied BGRA scratch buffer and stop invalidating once the wave ends.
type homeGlow struct {
	tabs                          [8]uintptr
	hotTab                        int
	surfaces                      [len(glowTargets)]uintptr
	appearance                    uintptr
	roll                          aboutMotion
	pixels                        []byte
	x, y, cx, cy                  float32
	active                        int
	start, last, leave            time.Time
	dirty, enabled, dark, rounded bool
}

func (m *listMouse) installHomeGlow(rounded bool) {
	g := &m.glow
	g.active, g.hotTab = -1, -1
	for i, name := range []string{"tab0", "tab1", "tab2", "tab3", "tab4", "tab5", "tab6", "tab7"} {
		g.tabs[i] = m.find(name)
	}
	g.enabled = clientAnimations()
	g.rounded = rounded
	draw := syscall.NewCallback(func(_ uintptr, ctx uintptr, r *bounds, index uintptr) uintptr {
		if r != nil && g.active == int(index) {
			g.draw(m, ctx, m.rect(g.surfaces[index]))
		}
		return 0
	})
	g.appearance = m.find("appearanceScroll")
	for i, target := range glowTargets {
		g.surfaces[i] = m.find(target.host)
		m.ui("custom_on_draw", m.find(target.canvas), draw, uintptr(i))
	}
	m.installAboutMotion()
}

// A child label or icon may own hover in Core UI. Highlight the whole tab
// even when pointer animations are off.
func (m *listMouse) hoverSettings(x, y float32) {
	g := &m.glow
	index := -1
	if x >= 0 && within(m.rect(g.surfaces[settingsGlow]), x, y) {
		if g.hotTab >= 0 && within(m.rect(g.tabs[g.hotTab]), x, y) {
			return
		}
		for i, tab := range g.tabs {
			if within(m.rect(tab), x, y) {
				index = i
				break
			}
		}
	}
	if index != g.hotTab {
		g.hotTab = index
		m.setField("hoverTab", index)
		m.ui("window_invalidate", m.win)
	}
}

func (m *listMouse) glowVisible(i int) bool {
	switch {
	case i < settingsGlow:
		return m.a.v.Settings == 0 && m.a.v.Screen == "home"
	case i == settingsGlow:
		return m.a.v.Settings != 0
	case i == aboutGlow:
		return m.aboutVisible()
	default:
		return m.a.v.Settings == 1
	}
}

func (m *listMouse) homeMove(x, y float32) {
	g := &m.glow
	if m.a.v.Settings != 0 {
		m.hoverSettings(x, y)
	}
	if !g.enabled {
		return
	}
	// A card contains a preview, labels and a selection mark. Staying on it
	// only tests that card, even for the last card in the grid.
	if g.active >= firstChoiceGlow && m.glowVisible(g.active) && g.leave.IsZero() &&
		within(m.rect(g.appearance), x, y) && within(m.rect(g.surfaces[g.active]), x, y) {
		g.follow(g.active, x, y)
		return
	}
	for i, w := range g.surfaces {
		if !m.glowVisible(i) {
			continue
		}
		if i == firstChoiceGlow && !within(m.rect(g.appearance), x, y) {
			break // None of the cards can be hit outside the scrolled viewport.
		}
		if i == aboutGlow && !within(m.rect(g.roll.scroll), x, y) {
			continue
		}
		if within(m.rect(w), x, y) {
			g.follow(i, x, y)
			return
		}
	}
	if g.active >= 0 && g.leave.IsZero() {
		g.leave = time.Now()
	}
}

func (g *homeGlow) follow(i int, x, y float32) {
	if i != g.active || !g.leave.IsZero() {
		g.active, g.start, g.leave = i, time.Now(), time.Time{}
		g.cx, g.cy = x, y
	} else if x == g.x && y == g.y {
		return
	}
	g.x, g.y, g.dirty = x, y, true
}

func (g *homeGlow) animating() bool {
	return g.roll.running || g.pointerMoving()
}
func (g *homeGlow) pointerMoving() bool {
	return g.active >= 0 && (g.dirty || !g.leave.IsZero() || g.last.Sub(g.start) <= 850*time.Millisecond)
}
func (m *listMouse) tickGlow(show, dark bool) {
	g := &m.glow
	m.tickAboutMotion(dark)
	if g.active < 0 {
		return
	}
	if !show || !m.glowVisible(g.active) {
		g.active = -1
		return
	}
	now := time.Now()
	if !g.pointerMoving() && g.dark == dark {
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
	const baseRadius = 178
	radius := float32(baseRadius)
	if g.active == settingsGlow {
		radius = 236
	}
	if g.active >= firstChoiceGlow {
		// A scroll can move the card away from a stationary pointer.
		if !within(r, g.x, g.y) {
			return
		}
		// Leave the two-pixel selection/hover outline intact.
		r = bounds{r.l + 2, r.t + 2, r.r - 2, r.b - 2}
	}
	b := bounds{max(r.l, g.x-radius), max(r.t, g.y-radius), min(r.r, g.x+radius), min(r.b, g.y+radius)}
	w, h := int(b.r-b.l), int(b.b-b.t)
	if w <= 0 || h <= 0 {
		return
	}
	// The wider halo is clipped to the narrow rail. Reuse the same buffer.
	if cap(g.pixels) < 4*w*h {
		g.pixels = make([]byte, max(4*(2*baseRadius)*(2*baseRadius), 4*w*h))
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
	color := glowTargets[g.active].color
	if g.active == aboutGlow {
		strength *= aboutGlowStrength(g.x, r.l, m.rect(g.roll.hit).l)
	}
	if g.active == settingsGlow {
		strength *= .33
		if !g.dark {
			color = 0x1a79d7
		}
	}
	c := [3]int{int(color & 255), int(color >> 8 & 255), int(color >> 16)}
	wave := radius * float32((138.0/baseRadius)*(1-(1-t)*(1-t)))
	var corner float32
	if g.rounded && g.active != settingsGlow {
		corner = 16
		if g.active == 0 {
			corner = 18
		} else if g.active >= firstChoiceGlow {
			corner = 12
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
