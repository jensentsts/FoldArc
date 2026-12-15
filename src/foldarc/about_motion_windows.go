//go:build !portable

package main

import (
	"math"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// Keep the whole icon and its immediate surroundings at home-screen intensity.
// Moving vertically changes the centre of the glow, never its strength.
func aboutGlowStrength(x, left, iconLeft float32) float64 {
	t := float64(min(1, max(0, (x-left)/max(1, iconLeft-left-24))))
	return t * t * (3 - 2*t)
}

type starBurst struct {
	at      time.Time
	release bool
}

type aboutMotion struct {
	scroll, hit, logo, canvas                      uintptr
	down, unlocked, running, dark                  bool
	clicks                                         int
	lastClick, start, lastFrame, pressed, released time.Time
	bursts                                         [4]starBurst
	next                                           int
}

func (m *listMouse) aboutVisible() bool {
	return m.a.v.Settings == aboutTab+1 && m.a.changeID == 0 && m.a.noticeID == 0 &&
		m.a.v.Dialog == nil && !m.minimized
}

func (m *listMouse) installAboutMotion() {
	s := &m.glow.roll
	s.scroll, s.hit, s.logo, s.canvas = m.find("aboutScroll"), m.find("logoHit"), m.find("aboutLogo"), m.find("rollMotion")
	draw := syscall.NewCallback(func(_, ctx uintptr, r *bounds, _ uintptr) uintptr {
		if s.running && r != nil && m.aboutVisible() {
			s.paint(m, ctx, *r)
		}
		return 0
	})
	m.ui("custom_on_draw", s.canvas, draw, 0)
}

func (s *aboutMotion) burst(now time.Time, release bool) {
	s.bursts[s.next] = starBurst{now, release}
	s.next = (s.next + 1) % len(s.bursts)
}

func (s *aboutMotion) press(now time.Time) {
	s.down = true
	if s.unlocked {
		s.pressed = now
		s.burst(now, false)
	}
}

func (s *aboutMotion) lift(now time.Time, inside bool) {
	s.down = false
	if !s.unlocked {
		if !inside || now.Sub(s.lastClick) > 900*time.Millisecond {
			s.clicks = 0
		}
		if !inside {
			return
		}
		s.lastClick = now
		s.clicks++
		if s.clicks < 3 {
			return
		}
		s.unlocked, s.start = true, now
	}
	s.released = now
	s.burst(now, true)
}

// The image scales inside a fixed hit target. Count completed clicks, including
// Windows' WM_LBUTTONDBLCLK, and never turn a cancelled drag into a click.
func (m *listMouse) aboutInput(hwnd, msg, lp uintptr) bool {
	s := &m.glow.roll
	switch msg {
	case 0x201, 0x203, 0x202:
		if msg == 0x202 && !s.down {
			return false
		}
		scale := scaleFor(hwnd)
		x, y := float32(int16(lp))*scale, float32(int16(lp>>16))*scale
		inside := m.aboutVisible() && within(m.rect(s.scroll), x, y) && within(m.rect(s.hit), x, y)
		if msg == 0x202 {
			s.lift(time.Now(), inside)
			user.NewProc("ReleaseCapture").Call()
		} else if inside {
			s.press(time.Now())
			user.NewProc("SetCapture").Call(hwnd)
		} else {
			s.clicks = 0
			return false
		}
		return true
	case 0x215, 0x1f, 8: // capture lost, cancel mode, focus lost
		if s.down {
			s.down = false
			s.clicks = 0
			s.released = time.Now()
			if msg != 0x215 {
				user.NewProc("ReleaseCapture").Call()
			}
		}
	}
	return false
}

func (s *aboutMotion) scale(now time.Time) float32 {
	if s.down {
		t := min(1., now.Sub(s.pressed).Seconds()/.105)
		return float32(1 - .13*t*(2-t))
	}
	t := now.Sub(s.released).Seconds() / .36
	if t >= 1 {
		return 1
	}
	// Even a tap shorter than one frame has a visible compression and rebound.
	return float32(1 - .13*(1-t)*(1-t)*math.Cos(8*t))
}

func (m *listMouse) tickAboutMotion(dark bool) {
	s := &m.glow.roll
	if !m.glow.enabled || !m.aboutVisible() {
		s.running, s.clicks = false, 0
		return
	}
	if !s.unlocked {
		return
	}
	clip, logo := m.rect(s.scroll), m.rect(s.hit)
	// A short window can leave just the bottom margin of the banner on
	// screen. Do not keep repainting the whole window for that sliver.
	if logo.b <= clip.t || logo.t >= clip.b || logo.r <= logo.l {
		s.running = false
		return
	}
	now := time.Now()
	if s.running && now.Sub(s.lastFrame) < 14*time.Millisecond {
		return
	}
	s.running, s.lastFrame, s.dark = true, now, dark
	k := (1 - s.scale(now)) / 2
	dx, dy := (logo.r-logo.l)*k, (logo.b-logo.t)*k
	b := bounds{logo.l + dx, logo.t + dy, logo.r - dx, logo.b - dy}
	m.ui("widget_set_rect", s.logo, uintptr(unsafe.Pointer(&b)))
	runtime.KeepAlive(&b)
	m.ui("window_invalidate", m.win)
}

// Cubic paths and star centres are in the original roll-lines.svg viewBox.
// Light moves along the existing strokes, leaving the static artwork intact.
var rollCurves = [7][8]float32{
	{0, 174, 72, 143, 2, 49, 104, 0}, {14, 174, 80, 148, 18, 51, 119, 0},
	{28, 174, 87, 140, 34, 54, 134, 0}, {42, 174, 98, 129, 46, 57, 149, 0},
	{201, 174, 252, 141, 234, 64, 294, 24}, {216, 174, 264, 146, 242, 79, 294, 42},
	{231, 174, 271, 146, 253, 91, 294, 60},
}

type rollPoint struct{ x, y float32 }

func (s *aboutMotion) paint(m *listMouse, ctx uintptr, r bounds) {
	sx, sy := (r.r-r.l)/294, (r.b-r.t)/174
	if sx <= 0 || sy <= 0 {
		return
	}
	mint, gold := ink(0x087b75), ink(0xba6810)
	if s.dark {
		mint, gold = ink(0x78f5d3), ink(0xffdb89)
	}
	elapsed := s.lastFrame.Sub(s.start).Seconds()
	for i, c := range rollCurves {
		phase := math.Mod(elapsed/(3.2+.19*float64(i%3))+.31*float64(i), 1.4)
		if phase > 1.24 {
			continue
		}
		var path [16]rollPoint
		for j := range path {
			t := float32(min(1., max(0., phase-.24+.016*float64(j))))
			a := 1 - t
			x := a*a*a*c[0] + 3*a*a*t*c[2] + 3*a*t*t*c[4] + t*t*t*c[6]
			y := a*a*a*c[1] + 3*a*a*t*c[3] + 3*a*t*t*c[5] + t*t*t*c[7]
			path[j] = rollPoint{r.l + sx*x, r.t + sy*y}
		}
		for j := 0; j < 3; j++ {
			color := mint
			color[3] = .14 + .18*float32(j)
			m.ui("draw_polyline", ctx, uintptr(unsafe.Pointer(&path[j*5])), 6, uintptr(unsafe.Pointer(&color)), dip(1.4), 0)
			runtime.KeepAlive(&color)
		}
		runtime.KeepAlive(&path)
	}
	star := func(x, y, size float32, color scrollInk) {
		if x-size < r.l || x+size > r.r || y-size < r.t || y+size > r.b || size < .5 {
			return
		}
		for _, f := range [2]float32{.23, 1} {
			a, b := size*f, size*(1.23-f)
			points := [4]rollPoint{{x - a, y}, {x, y - b}, {x + a, y}, {x, y + b}}
			m.ui("draw_fill_quad", ctx, uintptr(unsafe.Pointer(&points[0])), uintptr(unsafe.Pointer(&color)))
			runtime.KeepAlive(&points)
		}
		runtime.KeepAlive(&color)
	}
	for i, p := range [...]rollPoint{{92, 75}, {229, 39}, {87.5, 142}} {
		t := float32(.5 + .5*math.Sin(3.3*elapsed+float64(i)*2.1))
		color := mint
		if i == 1 {
			color = gold
		}
		color[3] = .26 + .65*t
		star(r.l+p.x*sx, r.t+p.y*sy, 3+4*t, color)
	}
	hit := m.rect(s.hit)
	cx, cy := (hit.l+hit.r)/2, (hit.t+hit.b)/2
	for i, burst := range s.bursts {
		t := s.lastFrame.Sub(burst.at).Seconds() / .68
		if t < 0 || t >= 1 {
			continue
		}
		n, reach := 8, 48.
		if burst.release {
			n, reach = 12, 76
		}
		for j := 0; j < n; j++ {
			angle := 2*math.Pi*float64(j)/float64(n) + float64(i)*.7
			dist := 36 + (reach+float64(j%3)*7)*t*(2-t)
			sin, cos := math.Sincos(angle)
			color := gold
			if j%3 == 1 {
				color = mint
			}
			color[3] = float32(1 - t*t)
			star(cx+float32(cos*dist), cy+float32(sin*dist*.68-7*t), float32(4+j%4)*float32(1-t*t), color)
		}
	}
}
