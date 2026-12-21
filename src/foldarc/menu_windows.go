//go:build !portable

package main

import (
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"path"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// Layout matches FoldArcTextState in src/windows/text_context.cpp. The DLL
// keeps the selection, edit history and clipboard contents inside the editor.
type textMenuState struct {
	x, y                                                   float32
	readOnly, secret, undo, redo, selected, paste, hasText int32
}

func (m *listMouse) secretDialog() uintptr {
	if d := m.a.v.Dialog; d != nil && d.Secret {
		return 1
	}
	return 0
}

func (m *listMouse) textContext(hwnd, msg, wp, lp uintptr) bool {
	var s textMenuState
	var keyboard uintptr
	switch msg {
	case 0x205: // WM_RBUTTONUP, client coordinates
		scale := scaleFor(hwnd)
		s.x, s.y = float32(int16(lp))*scale, float32(int16(lp>>16))*scale
	case 0x7b: // WM_CONTEXTMENU, screen coordinates
		if int32(lp) == -1 {
			keyboard = 1
		} else {
			pt := [2]int32{int32(int16(lp)), int32(int16(lp >> 16))}
			user.NewProc("ScreenToClient").Call(hwnd, uintptr(unsafe.Pointer(&pt[0])))
			scale := scaleFor(hwnd)
			s.x, s.y = float32(pt[0])*scale, float32(pt[1])*scale
		}
	case 0x100:
		if wp != 0x5d && !(wp == 0x79 && keyDown(0x10)) {
			return false
		}
		keyboard = 1
	default:
		return false
	}
	menu := m.menus["editPopup"]
	if menu == 0 || m.setField == nil {
		return false
	}
	m.textTarget = m.ui("foldarc_text_target", m.win, uintptr(unsafe.Pointer(&s)), keyboard, m.secretDialog())
	runtime.KeepAlive(&s)
	if m.textTarget == 0 {
		return false
	}
	m.setField("editMenu", map[string]bool{
		"writable": s.readOnly == 0, "copy": s.secret == 0, "cut": s.secret == 0 && s.readOnly == 0,
		"undo": s.undo != 0, "redo": s.redo != 0, "selected": s.selected != 0,
		"paste": s.paste != 0, "hasText": s.hasText != 0,
	})
	m.ui("menu_show", m.win, menu, uintptr(math.Float32bits(s.x)), uintptr(math.Float32bits(s.y)))
	return true
}

func (m *listMouse) applyTextEdit(key int) {
	target := m.textTarget
	m.textTarget = 0
	if target != 0 {
		m.ui("foldarc_text_command", m.win, target, uintptr(key), m.secretDialog())
	}
}

func (m *listMouse) popup(kind string, x, y float32) bool {
	kind = m.desktopMenu(kind)
	a := m.a
	m.menuLeft, m.menuTop = int(x), int(y)
	m.setField("canUndoRemoval", len(m.undoBin) > 0)
	h := m.menus[kind]
	if h == 0 {
		return false
	}
	if kind == "filesMenu" || kind == "photosMenu" || kind == "galleryMenu" || kind == "localGalleryMenu" || kind == "localFileMenu" || kind == "localPhotoMenu" || kind == "localPackageMenu" {
		app := application{}
		for id := range m.a.actionSelection() {
			entry := m.a.b.items[id]
			override := ""
			if entry.picture && !m.a.b.local {
				override = viewerProgram
			}
			if entry.picture || canChooseEditor(entry.name) {
				app = applicationFor(strings.ToLower(path.Ext(entry.name)), override)
			}
		}
		icon := ""
		if len(app.Icon) == 0 {
			app.Icon = shellPNG("file", 0x110)
		}
		if len(app.Icon) > 0 {
			icon = fmt.Sprintf("opener-%08x.png", crc32.ChecksumIEEE(app.Icon))
		}
		if m.assets != nil && m.assets.opener.key != icon {
			m.assets.opener = tileImage{key: icon, data: app.Icon}
			m.assets.update(&m.a.tiles)
		}
		m.setField("hasOpener", app.Name != "")
		m.setField("openerIcon", icon)
		m.setField("openerLabel", m.a.openerLabel(app.Name))
	}
	m.menuAnchor(x, y)
	// Core UI rebuilds bound menu items (including submenus) on every show.
	// Publish one snapshot for the clicked selection, not stale native IDs.
	enabled := make(map[string]bool)
	for _, it := range contextActions(kind, false) {
		if it.Op != "" {
			enabled[it.Op] = m.contextAvailable(it.Op)
			if it.Op == "deleteLocal" {
				label := [...]string{deleteSystem: "删除", deleteRecycle: "移入回收站", deletePermanent: "永久删除…"}[a.cfg.DeleteMode]
				m.setField("deleteLabel", a.translate(label))
			}
		}
	}
	m.setField("menuEnabled", enabled)
	if enabled["moreShell"] {
		files := a.shellPaths()
		paths := make([]*uint16, len(files))
		for i, file := range files {
			paths[i] = wide(file)
		}
		var background uintptr
		if kind == "localEmptyMenu" {
			background = 1
		}
		m.ui("foldarc_scope", uintptr(unsafe.Pointer(unsafe.SliceData(paths))), uintptr(len(paths)), background)
		runtime.KeepAlive(paths)
	}
	m.ui("menu_show", m.win, h, uintptr(math.Float32bits(x)), uintptr(math.Float32bits(y)))
	return true
}
func (m *listMouse) keyboardMenu() bool {
	if m.gallery != nil && m.gallery() {
		r := m.rect(m.find("canvas"))
		return m.popup("galleryMenu", (r.l+r.r)/2, (r.t+r.b)/2)
	}
	if !m.enabled() || m.typing || m.pathBar.focused {
		return false
	}
	if m.a.v.Collection {
		x, y := m.keyboardAnchor()
		return m.driveMenuAt(m.a.v.LocationPicked-1, x, y)
	}
	clip := m.rect(m.scroll)
	first := m.firstRect()
	for i, row := range m.a.v.Rows {
		if m.a.selection[row.ID] {
			y := max(clip.t+8, min(clip.b-8, first.t+(float32((i+m.a.v.mountedLead())/m.across())+0.5)*(first.b-first.t)))
			return m.popup(m.a.menuFor(row.ID), clip.l+92, y)
		}
	}
	for _, id := range m.a.order {
		if m.a.selection[id] {
			return m.popup(m.a.menuFor(id), clip.l+92, clip.t+16)
		}
	}
	return m.popup(m.a.menuFor(-1), clip.l+92, clip.t+16)
}
func copyPathText(text string) error {
	if text == "" {
		return errors.New("请选择文件或文件夹")
	}
	payload, err := syscall.UTF16FromString(text)
	if err != nil {
		return err
	}
	return setClipboardBytes(13, payload, 0)
}

// Allocate both payloads before taking the lock or replacing the old clipboard.
// Windows owns each global block once SetClipboardData succeeds.
func setClipboardBytes(format uintptr, payload []uint16, effect uint16) error {
	h, err := clipboardBlock(payload)
	if err != nil {
		return err
	}
	var action, id uintptr
	defer func() {
		if h != 0 {
			dragFree.Call(h)
		}
		if action != 0 {
			dragFree.Call(action)
		}
	}()
	if effect != 0 {
		id = dropEffectFormat()
		if id == 0 {
			return errors.New("无法写入剪贴板")
		}
		action, err = clipboardBlock([]uint16{effect, 0})
		if err != nil {
			return err
		}
	}
	if ok, _, _ := user.NewProc("OpenClipboard").Call(owner); ok == 0 {
		return errors.New("剪贴板暂时不可用")
	}
	defer user.NewProc("CloseClipboard").Call()
	if ok, _, _ := user.NewProc("EmptyClipboard").Call(); ok == 0 {
		return errors.New("剪贴板暂时不可用")
	}
	set := user.NewProc("SetClipboardData")
	if ok, _, _ := set.Call(format, h); ok == 0 {
		return errors.New("无法写入剪贴板")
	}
	h = 0
	if action != 0 {
		if ok, _, _ := set.Call(id, action); ok == 0 {
			user.NewProc("EmptyClipboard").Call()
			return errors.New("无法写入剪贴板")
		}
		action = 0
	}
	return nil
}

func clipboardBlock(payload []uint16) (uintptr, error) {
	if len(payload) == 0 {
		return 0, errors.New("无法写入剪贴板")
	}
	return clipboardMemory(unsafe.Pointer(&payload[0]), uintptr(len(payload)*2))
}
func clipboardMemory(data unsafe.Pointer, size uintptr) (uintptr, error) {
	h, _, _ := dragAlloc.Call(0x42, size)
	if h == 0 {
		return 0, errors.New("无法分配剪贴板内存")
	}
	addr, _, _ := dragLock.Call(h)
	if addr == 0 {
		dragFree.Call(h)
		return 0, errors.New("无法写入剪贴板")
	}
	dragCopyMemory.Call(addr, uintptr(data), size)
	runtime.KeepAlive(data)
	dragUnlock.Call(h)
	return h, nil
}
