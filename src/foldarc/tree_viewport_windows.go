//go:build !portable

package main

import (
	"runtime"
	"unsafe"
)

func (m *listMouse) treeAt(x, y float32) *nodeView {
	if m.a.cfg.HideTree || m.expanded || !within(m.rect(m.find("treeScroll")), x, y) {
		return nil
	}
	first := m.treeStart()
	step := first.b - first.t + 2
	if y < first.t || step < 10 {
		return nil
	}
	i := int((y - first.t) / step)
	if i >= len(m.a.v.Tree) || y >= first.b+float32(i)*step {
		return nil
	}
	return &m.a.v.Tree[i]
}

func (m *listMouse) rootAt(x, y float32) int {
	if n := m.treeAt(x, y); n != nil {
		return n.TabID
	}
	return 0
}

func (m *listMouse) hoverRoot(x, y float32) {
	if !m.a.v.Local && len(m.a.tabs) == 0 && len(m.a.folders) == 0 && !m.a.cfg.hasShelves() && m.treeHint == "" {
		return
	}
	hint := ""
	if n := m.treeAt(x, y); n != nil {
		id := n.TabID
		if n.Volume != "" {
			hint = n.Name
		} else if id != 0 {
			if t := m.a.tab(id); t != nil {
				hint = t.file
			} else if f := m.a.folderRoot(id); f != nil {
				hint = f.dir
			}
		}
	}
	if hint != m.treeHint {
		m.treeHint = hint
		p := wide(hint)
		m.ui("widget_set_tooltip", m.find("treeScroll"), uintptr(unsafe.Pointer(p)))
		runtime.KeepAlive(p)
	}
}

// A new directory gets the middle of the viewport. A refreshed tree at
// the same path keeps its screen anchor, including a manual scroll offset.
type treeViewport struct {
	address string
	index   int
	height  float32
	compact bool
}

func (t *treeViewport) sync(m *listMouse) {
	v := &m.a.v
	if len(v.Tree) == 0 || v.Opening {
		return
	}
	scroll := m.find("treeScroll")
	clip := m.rect(scroll)
	height := clip.b - clip.t
	index := -1
	for i, node := range v.Tree {
		if node.Active {
			index = i
			break
		}
	}
	if index < 0 {
		*t = treeViewport{}
		return
	}
	next := treeViewport{v.Address, index, height, m.a.cfg.Compact}
	if *t == next || height <= 0 {
		return
	}
	// Flush v-for changes before asking Core UI to clamp against content height.
	m.ui("window_relayout", m.win)
	first := m.treeStart()
	row := first.b - first.t
	if row < 10 {
		return
	}
	const inset = 7
	step := row + 2
	y := inset + float32(index)*step + (row-height)/2
	if t.address == next.address && t.height == height && t.compact == next.compact {
		y = clip.t + inset - first.t + float32(index-t.index)*step
	}
	m.ui("debug_scroll_set", scroll, dip(max(0, y)))
	*t = next
}
