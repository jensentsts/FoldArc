//go:build !portable

package main

import (
	"runtime"
	"unsafe"
)

func (m *listMouse) closeReading() {
	if m.reading == nil {
		return
	}
	m.reading = nil
	m.ui("window_focus_widget", m.win, 0)
	empty := wide("")
	m.ui("text_area_set_text", m.find("readBody"), uintptr(unsafe.Pointer(empty)))
	runtime.KeepAlive(empty)
	m.setField("reading", false)
	m.setField("readQuery", "")
	m.setField("readCount", "")
	m.ui("window_relayout", m.win)
}
func (m *listMouse) toggleReading() {
	if m.reading != nil {
		m.closeReading()
		return
	}
	d := m.a.peek.data
	if !d.readable() || m.a.v.Preview.Turning || d.Serial != m.a.v.Preview.Serial {
		return
	}
	m.reading = &readPane{serial: d.Serial, text: d.readContent()}
	m.setField("reading", true)
	m.ui("window_relayout", m.win)
	body := m.find("readBody")
	ptr := wide(m.reading.text)
	m.ui("text_area_set_text", body, uintptr(unsafe.Pointer(ptr)))
	runtime.KeepAlive(ptr)
	m.ui("text_area_set_selection", body, 0, 0)
	m.ui("window_focus_widget", m.win, m.find("readQuery"))
}

func (m *listMouse) findReading(term string, forward bool) {
	if m.reading == nil {
		return
	}
	a, b, count := m.reading.seek(term, forward)
	m.setField("readCount", count)
	m.ui("text_area_set_selection", m.find("readBody"), uintptr(a), uintptr(b))
	m.ui("window_invalidate", m.win)
}

func (m *listMouse) readingKey(key uintptr) bool {
	if m.a.v.Dialog != nil || !m.enabled() {
		return false
	}
	ctrl := keyDown(0x11)
	if m.reading != nil {
		switch {
		case key == 0x1b:
			m.closeReading()
		case key == 'F' && ctrl:
			input := m.find("readQuery")
			m.ui("window_focus_widget", m.win, input)
			m.ui("text_input_select_all", input)
		case key == 0x72:
			ptr := m.ui("text_input_get_text", m.find("readQuery"))
			if ptr != 0 {
				m.findReading(readWide(*(**uint16)(unsafe.Pointer(&ptr))), !keyDown(0x10))
			}
		default:
			return false
		}
		return true
	}
	if m.expanded && key == 'F' && ctrl && m.a.peek.data.readable() {
		m.toggleReading()
		return true
	}
	if (key == 0x21 || key == 0x22) && m.a.v.Preview.Pages > 0 && (m.expanded || ctrl) && !m.typing {
		n := m.a.v.Preview.Page + 1
		if key == 0x21 {
			n -= 2
		}
		if ctrl {
			n = m.a.peek.data.adjacentSheet(key == 0x22)
		}
		if n > 0 && n <= m.a.v.Preview.Pages {
			m.enqueue(command{Op: "sheetJump", Index: n})
		}
		return true
	}
	return false
}
