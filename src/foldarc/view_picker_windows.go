//go:build !portable

package main

import (
	"fmt"
	"math"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// Four tiny layout samples. The glint moves across the file and text
// silhouettes only, so the selected frame and labels stay easy to read.
const (
	sketchW, sketchH           = 260, 100
	sketchExtent               = sketchW + sketchH/3
	glintRadius                = 94
	glintOrigin                = sketchExtent + glintRadius
	glintPeriod                = 2600 * time.Millisecond
	glintColStep, glintRowStep = 310, 45
	glintEnd                   = glintOrigin + glintColStep + glintRowStep
)

// Each rounded block is a collection of opaque horizontal runs. The rest
// of the shared bitmap stays transparent. A run samples consecutive colors.
type sketchRun struct {
	at, beam, width, tone int
}

type sketchRenderer struct {
	runs   [4][]sketchRun
	pixels [sketchW * sketchH]uint32
	colors [3][2*glintOrigin + 1]uint32
	dark   bool
}

type newItemRow struct {
	area   bounds
	focus  int
	action command
}

// Measure once after layout. Resizing dismisses the panel.
func (m *listMouse) newItemRows() []newItemRow {
	rows := m.picker.items[:0]
	add := func(id, op string, focus, index int) {
		rows = append(rows, newItemRow{m.rect(m.find(id)), focus, command{Op: op, Index: index}})
	}
	if m.a.v.ReadOnly {
		add("newArchive", "new", 1, -1)
		return rows
	}
	here, root := "newEmptyZip", "new"
	if m.picker.rootFirst {
		here, root = root, here
	}
	add("newFolder", "newFolder", 0, -1)
	add("newArchive", here, 1, -1)
	add("newPeer", root, 2, -1)
	for i, f := range newFileTypes {
		add(f.ID, "newFile", 3+i, i+1)
	}
	return rows
}

type viewPicker struct {
	items                                   []newItemRow
	open, moving, dark, creating, rootFirst bool
	focus                                   int
	started                                 time.Time
	beam                                    int
	renderer                                *sketchRenderer
}

func (p *viewPicker) animating() bool {
	return p.open && !p.creating && p.moving && p.beam < glintEnd
}

// Sample elapsed time once per UI tick for all four sketches. Skip the
// stationary tail of the cycle, but keep checking for the next sweep.
func (p *viewPicker) advance(now time.Time, dark bool) bool {
	if !p.open || p.creating {
		return false
	}
	beam := -glintRadius
	if p.moving {
		elapsed := now.Sub(p.started) % glintPeriod
		beam = min(glintEnd, max(-glintRadius, int(elapsed*960/glintPeriod)-100))
	}
	changed := beam != p.beam || p.dark != dark
	p.beam, p.dark = beam, dark
	return changed
}

func (r *sketchRenderer) makeSketch(mode int) {
	block := func(x, y, w, h, radius, tone int) {
		x *= 2
		y *= 2
		w *= 2
		h *= 2
		radius *= 2
		for j := 0; j < h; j++ {
			dy := max(0, 2*radius-1-2*min(j, h-1-j))
			inset := 0
			for ; inset < radius; inset++ {
				dx := 2*radius - 1 - 2*inset
				if dx*dx+dy*dy <= 4*radius*radius {
					break
				}
			}
			left := x + inset
			r.runs[mode] = append(r.runs[mode], sketchRun{
				at: (y+j)*sketchW + left, beam: left + (y+j)/3, width: w - inset*2, tone: tone,
			})
		}
	}
	switch mode {
	case 0, 1:
		for i, n := range []int{46, 36, 52, 41} {
			y := 3 + i*12
			block(4, y, 8, 8, 2, 1)
			if mode == 0 {
				block(17, y+2, n, 4, 2, 0)
				block(77, y+2, 17, 4, 2, 2)
				block(102, y+2, 23, 4, 2, 2)
			} else {
				block(17, y+2, 2*n, 4, 2, 0)
			}
		}
	case 2:
		for i := 0; i < 8; i++ {
			x, y := 8+32*(i%4), 1+26*(i/4)
			block(x, y, 17, 15, 3, 1-i%3/2)
			block(x-2, y+18, 21, 3, 1, 2)
		}
	case 3:
		for i := 0; i < 3; i++ {
			x := 5 + i*44
			block(x, 4, 32, 31, 5, 1-i%2)
			block(x+1, 40, 30, 4, 2, 2)
		}
	}
}

// Precompute the three BGRA gradients on first use and theme changes.
// Windows is little endian. The bitmap is copied by Core UI on submission.
func (r *sketchRenderer) palette(dark bool) {
	r.dark = dark
	base := [3][3]int{{174, 158, 139}, {216, 149, 76}, {203, 193, 180}}
	target := [3]int{255, 238, 213}
	if dark {
		base = [3][3]int{{142, 133, 124}, {213, 153, 91}, {106, 100, 94}}
		target = [3]int{255, 244, 221}
	}
	for d := 0; d <= glintOrigin; d++ {
		v := 0.
		if d < glintRadius {
			v = 0.35 * (1 + math.Cos(math.Pi*float64(d)/glintRadius))
		}
		for j, c := range base {
			pixel := uint32(0xff000000)
			for k, b := range c {
				pixel |= uint32(b+int(float64(target[k]-b)*v)) << (8 * k)
			}
			r.colors[j][glintOrigin+d] = pixel
			r.colors[j][glintOrigin-d] = pixel
		}
	}
}

func (p *viewPicker) sketch(mode int) []uint32 {
	if p.renderer == nil {
		p.renderer = new(sketchRenderer)
		p.renderer.palette(p.dark)
	}
	r := p.renderer
	if r.dark != p.dark {
		r.palette(p.dark)
	}
	if r.runs[mode] == nil {
		r.makeSketch(mode)
	}
	center := p.beam - mode%2*glintColStep - mode/2*glintRowStep
	offset := glintOrigin - min(glintOrigin, max(-glintRadius, center))
	clear(r.pixels[:])
	for _, run := range r.runs[mode] {
		src := run.beam + offset
		copy(r.pixels[run.at:run.at+run.width], r.colors[run.tone][src:src+run.width])
	}
	return r.pixels[:]
}

func (p *viewPicker) draw(m *listMouse, ctx, rect uintptr, mode int) {
	if !p.open || p.creating || mode < 0 || mode >= 4 {
		return
	}
	pixels := p.sketch(mode)
	m.ui("draw_bitmap", ctx, uintptr(unsafe.Pointer(&pixels[0])), sketchW, sketchH, sketchW*4, rect)
	runtime.KeepAlive(pixels)
}
func (m *listMouse) installViewPicker() {
	draw := syscall.NewCallback(func(_, ctx, rect, mode uintptr) uintptr {
		m.picker.draw(m, ctx, rect, int(mode))
		return 0
	})
	for i := 0; i < 4; i++ {
		m.ui("custom_on_draw", m.find(fmt.Sprintf("viewSketch%d", i)), draw, uintptr(i))
	}
}
func (m *listMouse) closeViewPicker() {
	if !m.picker.open {
		return
	}
	m.picker.open = false
	m.setField("viewPanel", false)
	m.picker.creating = false
	m.ui("window_invalidate", m.win)
}
func (m *listMouse) toggleViewPicker(area bounds, c command, dark bool) {
	if m.picker.open {
		m.closeViewPicker()
		return
	}
	if !m.enabled() {
		return
	}
	m.ui("window_focus_widget", m.win, 0)
	m.hover(-1, -1)
	creating := c.Op == "newMenu"
	id := "viewMode"
	if creating {
		if !m.a.v.Local && m.a.v.TabID == 0 {
			return
		}
		id = "newItem"
	}
	anchor := m.rect(m.find(id))
	left, top := anchor.l-12, anchor.b+6
	if c.Text == "header" {
		left, top = float32(c.Index), float32(c.End)+4
	}
	p := &m.picker
	p.open, p.creating, p.dark, p.focus = true, creating, dark, -1
	p.moving, p.started, p.beam = !creating && clientAnimations(), time.Now(), -glintRadius
	width, height := float32(350), float32(419)
	if !m.a.v.Local {
		height += 66
	}
	if creating {
		if c.Text != "header" {
			left = anchor.l
		}
		width, height = 300, float32(24+(3+len(newFileTypes))*36)
		if m.a.v.ReadOnly {
			height = 86
		}
		p.rootFirst = (m.treeFocused && !m.a.cfg.HideTree && !m.expanded) || m.a.v.Collection || m.a.v.ReadOnly
		m.setField("newRootFirst", p.rootFirst)
		p.focus = 1 // Enter defaults to the action for the focused pane.
	}
	m.setField("newPanel", creating)
	m.setField("viewLeft", max(8, min(left, area.r-width-8)))
	m.setField("viewTop", max(38, min(top, area.b-height-8)))
	m.setField("viewFocus", p.focus)
	m.setField("viewPanel", true)
	m.ui("window_relayout", m.win)
	if creating {
		p.items = m.newItemRows()
	}
	m.ui("window_invalidate", m.win)
}
func (m *listMouse) pickerKey(k uintptr) bool {
	p := &m.picker
	if !p.open {
		return false
	}
	if p.creating {
		switch k {
		case 27:
			m.closeViewPicker()
		case 13, 32:
			for _, row := range p.items {
				if p.focus == row.focus {
					m.enqueue(row.action)
					break
				}
			}
		case 38, 40, 9:
			rows := p.items
			step := 1
			if k == 38 || k == 9 && keyDown(16) {
				step = -1
			}
			pos := -1
			for i, row := range rows {
				if row.focus == p.focus {
					pos = i
					break
				}
			}
			if pos < 0 && step < 0 {
				pos = 0
			}
			p.focus = rows[(pos+step+len(rows))%len(rows)].focus
			m.setField("viewFocus", p.focus)
		default:
			return false
		}
		return true
	}
	switch k {
	case 27:
		m.closeViewPicker()
	case 13, 32:
		if p.focus >= 0 {
			m.enqueue(command{Op: "pref", Index: p.focus, Text: "mode"})
		}
	case 37, 38, 39, 40, 9:
		if p.focus < 0 {
			p.focus = m.a.cfg.Table.Mode
		}
		switch k {
		case 38, 40:
			p.focus ^= 2
		case 37, 39:
			p.focus ^= 1
		case 9:
			if keyDown(16) {
				p.focus = (p.focus + 3) % 4
			} else {
				p.focus = (p.focus + 1) % 4
			}
		}
		m.setField("viewFocus", p.focus)
	default:
		return false
	}
	return true
}

func (m *listMouse) closeVolume() {
	if !m.volumeOpen {
		return
	}
	m.volumeOpen = false
	if m.sourceInput == m.find("volumeSize") {
		m.ui("window_focus_widget", m.win, 0)
	}
	m.setField("volumePanel", false)
	m.ui("window_invalidate", m.win)
}
func (m *listMouse) toggleVolume(area bounds) {
	if m.volumeOpen {
		m.closeVolume()
		return
	}
	if !m.enabled() || m.a.v.Options == nil {
		return
	}
	m.ui("window_focus_widget", m.win, 0)
	m.hover(-1, -1)
	r := m.rect(m.find("volume"))
	m.setField("volumeLeft", min(r.l, area.r-330))
	m.setField("volumeTop", r.b+6)
	m.volumeOpen = true
	m.setField("volumePanel", true)
	m.ui("window_relayout", m.win)
	m.ui("window_invalidate", m.win)
}
