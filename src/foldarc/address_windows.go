//go:build !portable

package main

import (
	"runtime"
	"slices"
	"strings"
	"syscall"
	"unsafe"
)

const overflowID = -1000001

type pathBar struct {
	trail                        []nodeView
	visit                        uint64
	input                        uintptr
	editing, focused, pressingGo bool
	address                      string
	width                        int
}

// Estimate the label width in logical pixels. Budget for wide CJK/emoji
// glyphs and each hit target independently of the monitor scale.
func crumbWidth(c rune) int {
	switch {
	case c > 0xffff:
		return 18
	case c > 127:
		return 13
	case strings.ContainsRune("WM@%mw", c):
		return 12
	case strings.ContainsRune("ilI.,|: !", c):
		return 5
	default:
		return 8
	}
}

func shortCrumb(name string, budget int) (string, int) {
	width := 0
	for _, r := range name {
		width += crumbWidth(r)
		if width > budget {
			break
		}
	}
	if width <= budget {
		return name, width
	}
	// Keep both ends so that e.g. archive extensions remain identifiable.
	chars := []rune(name)
	head, tail := 0, len(chars)
	width = 14
	for head < tail && width+crumbWidth(chars[tail-1]) <= budget/3+14 {
		tail--
		width += crumbWidth(chars[tail])
	}
	for head < tail && width+crumbWidth(chars[head]) <= budget {
		width += crumbWidth(chars[head])
		head++
	}
	return string(chars[:head]) + "…" + string(chars[tail:]), width
}

func fitTrail(nodes []nodeView, width int) []nodeView {
	if len(nodes) == 0 {
		return nil
	}
	width = max(160, width-12)
	if len(nodes) == 1 {
		root := nodes[0]
		root.Name, _ = shortCrumb(root.Name, width-16)
		return []nodeView{root}
	}
	root, last := nodes[0], nodes[len(nodes)-1]
	overhead := 40
	if len(nodes) > 2 {
		overhead += 44
	}
	_, naturalLast := shortCrumb(last.Name, width)
	available := width - overhead
	rootName, rw := shortCrumb(root.Name, max(width/3, available-naturalLast))
	lastName, lw := shortCrumb(last.Name, available-rw)
	root.Name, last.Name = rootName, lastName
	left := width - rw - lw - 48
	start := len(nodes) - 1
	for start > 1 {
		_, w := shortCrumb(nodes[start-1].Name, left)
		reserve := 0
		if start > 2 {
			reserve = 50
		}
		if w+30+reserve > left {
			break
		}
		start--
		left -= w + 30
	}
	result := []nodeView{root}
	if start > 1 {
		result = append(result, nodeView{ID: overflowID, Name: "…"})
	}
	result = append(result, nodes[start:len(nodes)-1]...)
	return append(result, last)
}

func (m *listMouse) sizePath() {
	bar := &m.pathBar
	if bar.editing {
		m.sizeInput("address")
		return
	}
	r := m.rect(m.find("crumbSpace"))
	width := int(r.r - r.l)
	v := &m.a.v
	if m.hoverDir.preview != nil {
		v = m.hoverDir.preview
	}
	if width <= 0 || bar.width == width && bar.address == v.Address && bar.visit == v.Visit {
		return
	}
	// Most width changes only move the right edge of the path bar.
	// Keep breadcrumb bindings and hit targets intact until a label changes.
	if bar.address != v.Address {
		tip := wide(v.Address)
		m.ui("widget_set_tooltip", m.find("addressBlank"), uintptr(unsafe.Pointer(tip)))
		runtime.KeepAlive(tip)
	}
	bar.width, bar.address, bar.visit = width, v.Address, v.Visit
	trail := fitTrail(v.Crumbs, width)
	if !slices.Equal(bar.trail, trail) {
		bar.trail = trail
		m.setField("trail", trail)
		m.ui("window_relayout", m.win)
	}
}

func (m *listMouse) editAddress(on bool) {
	bar := &m.pathBar
	if !on && !bar.editing {
		return
	}
	bar.editing = on
	bar.pressingGo = false
	if on {
		m.setField("draft", m.a.v.Address)
	} else if bar.focused {
		m.ui("window_focus_widget", m.win, 0)
	}
	m.setField("editingPath", on)
	m.ui("window_relayout", m.win)
	m.sizePath()
	if on {
		m.ui("window_focus_widget", m.win, bar.input)
		m.ui("text_input_select_all", bar.input)
	}
	m.ui("window_invalidate", m.win)
}

// The system menu supplies keyboard navigation, scrolling on long paths and
// dismissal on focus loss. Its command IDs index real nodes, never labels.
func (m *listMouse) parentsMenu() {
	nodes := m.a.v.Crumbs
	if len(nodes) < 2 {
		return
	}
	h, _, _ := user.NewProc("CreatePopupMenu").Call()
	if h == 0 {
		return
	}
	defer user.NewProc("DestroyMenu").Call(h)
	add := user.NewProc("AppendMenuW")
	escape := strings.NewReplacer("&", "&&", "\t", " ", "\n", " ", "\r", " ")
	for i := 0; i < len(nodes)-1; i++ {
		name, _ := shortCrumb(nodes[i].Name, 560)
		label := wide(strings.Repeat("  ", min(i, 6)) + escape.Replace(name))
		add.Call(h, 0, uintptr(i+1), uintptr(unsafe.Pointer(label)))
		runtime.KeepAlive(label)
	}
	r := m.rect(m.find("crumbSpace"))
	dpi, _, _ := user.NewProc("GetDpiForWindow").Call(owner)
	scale := float32(max(96, dpi)) / 96
	pt := [2]int32{int32(r.l * scale), int32(r.b * scale)}
	user.NewProc("ClientToScreen").Call(owner, uintptr(unsafe.Pointer(&pt[0])))
	pick, _, _ := user.NewProc("TrackPopupMenuEx").Call(h, 0x180, uintptr(pt[0]), uintptr(pt[1]), owner, 0)
	if pick > 0 && pick < uintptr(len(nodes)) {
		m.enqueue(command{Op: "dir", Index: nodes[pick-1].ID})
	}
}

func (m *listMouse) installAddress() {
	m.pathBar.input = m.find("address")
	m.ui("widget_on_focus", m.pathBar.input, syscall.NewCallback(func(_, _ uintptr) uintptr {
		m.pathBar.focused = true
		return 0
	}), 0)
	m.ui("widget_on_blur", m.pathBar.input, syscall.NewCallback(func(_, _ uintptr) uintptr {
		m.pathBar.focused = false
		if m.pathBar.editing && !m.pathBar.pressingGo {
			m.enqueue(command{Op: "endAddress"})
		}
		return 0
	}), 0)
}
