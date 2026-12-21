//go:build !portable

package main

import (
	"runtime"
	"syscall"
	"unsafe"
)

type uiCall func(name string, args ...uintptr) uintptr

// Use Core UI's real caption buttons so sizing, hover, drag and system buttons
// keep their native hit testing. The window's taskbar title follows the book.
func installCaption(ui uiCall, win, bar, strip uintptr, enqueue func(command)) func(*app, bool, bool, bool, bool) {
	ui("titlebar_set_title_weight", bar, 600)
	setIcon := func(w uintptr, name string) {
		svg := cstr(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><path d="` + paths[name] + `" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/></svg>`)
		ui("titlebar_caption_button_set_svg", w, uintptr(unsafe.Pointer(svg)))
		runtime.KeepAlive(svg)
	}
	type btn struct {
		id, name, op string
		h            uintptr
	}
	localView, returning := false, false
	buttons := []btn{
		{"settings", "gear", "settings", 0},
		{"newTop", "box", "archives", 0}, {"managerTop", "workbench", "manager", 0},
		{"toLight", "sun", "light", 0}, {"toDark", "moon", "dark", 0},
		{"openTop", "folder", "open", 0}, {"resume", "list", "list", 0},
		{"home", "home", "home", 0},
	}
	for i := range buttons {
		b := &buttons[i]
		b.h = ui("titlebar_add_caption_button", bar, 0)
		setIcon(b.h, b.name)
		id := cstr(b.id)
		ui("widget_set_id", b.h, uintptr(unsafe.Pointer(id)))
		runtime.KeepAlive(id)
		ui("widget_on_click", b.h, syscall.NewCallback(func(_, _ uintptr) uintptr {
			c := command{Op: b.op, Index: -1}
			if returning && (b.op == "archives" || b.op == "manager") {
				c.Op = "settingsReturn"
			}
			if b.op == "open" && localView {
				c.Op = "folder"
			}
			if b.op == "light" || b.op == "dark" {
				c = command{Op: "pref", Text: "theme", Index: 1}
				if b.op == "dark" {
					c.Index = 2
				}
			}
			enqueue(c)
			return 0
		}), 0)
	}
	var prev string
	return func(a *app, dark, settings, tabs, expanded bool) {
		v := a.v
		localView, returning = v.Local && v.listing() && !v.ShelfTop, settings
		title := "叠卷   ·   FoldArc"
		if settings {
			title = "设置   ·   叠卷"
		} else if v.Screen != "home" {
			title = v.Title + "    —    叠卷"
		}
		if a.lang != 0 {
			if settings {
				title = a.translate("设置") + "   ·   FoldArc"
			} else if v.Screen == "home" {
				title = "FoldArc"
			} else {
				name := a.displayTitle(v.Title)
				title = name + "   —   FoldArc"
			}
		}
		key := title + "|" + v.Screen + "|" + a.translate("设置")
		if tabs {
			key += "|tabs"
		}
		if expanded {
			key += "|actions"
		}
		if localView {
			key += "|local"
		}
		if v.inWorkspace() {
			key += "|workspace"
		}
		if v.Dialog != nil {
			key += "?"
		}
		if v.HasBook {
			key += "+"
		}
		if dark {
			key += "*"
		}
		if prev == key {
			return
		}
		prev = key
		t := wide(title)
		// The taskbar and Alt+Tab keep the actual title when tabs occupy the caption.
		text := t
		if tabs {
			text = wide("")
		}
		visible := uintptr(0)
		if tabs {
			visible = 1
		}
		ui("widget_set_visible", strip, visible)
		ui("titlebar_set_title", bar, uintptr(unsafe.Pointer(text)))
		runtime.KeepAlive(text)
		ui("window_set_title", win, uintptr(unsafe.Pointer(t)))
		runtime.KeepAlive(t)
		for _, b := range buttons {
			show := true
			switch b.op {
			case "light":
				show = dark
			case "dark":
				show = !dark
			case "list":
				show = !settings && v.HasBook && v.Screen == "home"
			case "archives", "manager":
				// The settings overlay has no workspace of its own. The same
				// slot shows its return destination, including nested details.
				show = (b.op == "archives") == (v.inWorkspace() == settings)
			}
			if show && (b.op == "archives" || b.op == "manager") {
				label := workspaceTitle
				if b.op == "manager" {
					label = "返回资源管理器"
				}
				if settings && v.Screen == "home" {
					label = "首页"
				}
				tip := wide(a.translate(label))
				ui("widget_set_tooltip", b.h, uintptr(unsafe.Pointer(tip)))
				runtime.KeepAlive(tip)
			}
			if b.op != "settings" && b.op != "manager" && b.op != "archives" && tabs && !expanded {
				show = false
			}
			if v.Dialog != nil {
				show = false
			}
			visible := uintptr(0)
			if show {
				visible = 1
			}
			ui("widget_set_visible", b.h, visible)
		}
		ui("window_relayout", win)
		ui("window_invalidate", win)
	}
}

// Use the rightmost fixed button as the anchor. Expanding to the left never
// moves the two activation targets. The extra buttons keep the group open.
func (m *listMouse) captionActions() bounds {
	gear := m.rect(m.find("settings"))
	slots := 2
	if m.captionOpen {
		slots = 5
	}
	gear.l = gear.r - float32(slots)*(gear.r-gear.l)
	return gear
}

func (m *listMouse) tabDropArea(x, y float32) (bounds, bool) {
	if !m.tabsReady() {
		return bounds{}, false
	}
	r := m.rect(m.find("tabViewport"))
	r.r = m.captionActions().l
	return r, within(r, x, y)
}

func (m *listMouse) captionPoint(x, y float32) {
	open := false
	if y >= 0 && y < 36 && m.tabsReady() && m.a.v.Dialog == nil && m.tabDrag == nil && m.splitter == nil {
		gear := m.captionActions()
		open = x >= gear.l && x < gear.r
	}
	if open != m.captionOpen && m.captionChanged != nil {
		m.captionOpen = open
		m.setField("captionOpen", open)
		m.captionChanged()
		m.ui("window_invalidate", m.win)
	}
}
