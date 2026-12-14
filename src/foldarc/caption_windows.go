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
func installCaption(ui uiCall, win, bar uintptr, enqueue func(command)) func(*app, bool, bool) {
	ui("titlebar_set_title_weight", bar, 600)
	setIcon := func(w uintptr, name string, dark bool) {
		ink := "#344e65"
		if dark {
			ink = "#dce7f4"
		}
		svg := cstr(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><path d="` + paths[name] + `" fill="none" stroke="` + ink + `" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/></svg>`)
		ui("titlebar_caption_button_set_svg", w, uintptr(unsafe.Pointer(svg)))
		runtime.KeepAlive(svg)
	}
	type btn struct {
		id, name, op string
		h            uintptr
	}
	localView := false
	buttons := []btn{{"settings", "gear", "settings", 0}, {"toLight", "sun", "light", 0}, {"toDark", "moon", "dark", 0}, {"openTop", "folder", "open", 0}, {"newTop", "box", "new", 0}, {"resume", "list", "list", 0}, {"home", "home", "home", 0}, {"historyNext", "right", "forwardDir", 0}, {"historyBack", "left", "backDir", 0}}
	for i := range buttons {
		b := &buttons[i]
		b.h = ui("titlebar_add_caption_button", bar, 0)
		id := cstr(b.id)
		ui("widget_set_id", b.h, uintptr(unsafe.Pointer(id)))
		runtime.KeepAlive(id)
		ui("widget_on_click", b.h, syscall.NewCallback(func(_, _ uintptr) uintptr {
			c := command{Op: b.op, Index: -1}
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
	return func(a *app, dark, settings bool) {
		v := a.v
		localView = v.Local && v.Screen == "list" && !settings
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
				title = v.Title + "   —   FoldArc"
			}
		}
		key := title + "|" + v.Screen
		if localView {
			key += "|local"
		}
		if v.Dialog != nil {
			key += "?"
		}
		if !v.listing() {
			if v.CanBack {
				key += "<"
			}
			if v.CanForward {
				key += ">"
			}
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
		// UiColor is passed by reference on Win64 (four floats).
		bg := [4]float32{245.0 / 255, 247.0 / 255, 251.0 / 255, 1}
		if dark {
			bg = [4]float32{32.0 / 255, 32.0 / 255, 32.0 / 255, 1}
		}
		ui("titlebar_set_bg_color", bar, uintptr(unsafe.Pointer(&bg)))
		runtime.KeepAlive(&bg)
		t := wide(title)
		ui("titlebar_set_title", bar, uintptr(unsafe.Pointer(t)))
		ui("window_set_title", win, uintptr(unsafe.Pointer(t)))
		runtime.KeepAlive(t)
		for _, b := range buttons {
			show := !settings
			switch b.op {
			case "light":
				show = dark
			case "dark":
				show = !dark
			case "backDir":
				show = show && !v.listing() && v.CanBack
			case "forwardDir":
				show = show && !v.listing() && v.CanForward
			case "home":
				show = show && v.Screen != "home"
			case "list":
				show = show && v.HasBook && (v.Screen == "create" || v.Screen == "home")
			case "open":
				show = show && v.Screen != "home"
			case "new":
				show = show && v.Screen == "list"
			}
			if v.Dialog != nil {
				show = false
			}
			visible := uintptr(0)
			if show {
				visible = 1
				setIcon(b.h, b.name, dark)
			}
			ui("widget_set_visible", b.h, visible)
		}
		ui("window_relayout", win)
		ui("window_invalidate", win)
	}
}
