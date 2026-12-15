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

func (m *listMouse) popup(kind string, x, y float32) bool {
	kind = m.desktopMenu(kind)
	h := m.menus[kind]
	if h == 0 {
		return false
	}
	if kind == "filesMenu" || kind == "photosMenu" || kind == "galleryMenu" || kind == "localFileMenu" || kind == "localPhotoMenu" || kind == "localPackageMenu" {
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
	for g, name := range desktopMenuTypes {
		if name != kind {
			continue
		}
		for j, it := range contextActions(kind, false) {
			if it.Op == "" {
				continue
			}
			enabled := uintptr(1)
			if it.Op == "rename" && (m.a.v.Computer || len(m.a.selection) != 1) {
				enabled = 0
			}
			if (it.Op == "cutFiles" || it.Op == "pinFolder") && m.a.v.Computer || m.a.v.ReadOnly && requiresWrite(it.Op) || it.Op == "renameRoot" && m.a.tab(m.a.menuTab) != nil && m.a.tab(m.a.menuTab).locked {
				enabled = 0
			}
			if it.Op == "properties" && m.a.v.Vacant {
				enabled = 0
			}
			editor := it.Op == "editFile" || it.Op == "chooseEditor"
			needsArchive := it.Op == "smart" || it.Op == "test" || it.Op == "extract" || it.Op == "delete" || (it.Op == "paste" && !m.a.v.Local) || it.Op == "insert" || it.Op == "insertDir" || it.Op == "replace" || editor
			if editor {
				for id := range m.a.selection {
					if !canChooseEditor(m.a.b.items[id].name) {
						enabled = 0
					}
				}
			}
			needsRows := it.Op == "all" || it.Op == "invert"
			if (it.Op == "up" && !m.a.v.CanUp) || (needsRows && len(m.a.order) == 0) || (needsArchive && !m.a.v.HasArchive) {
				enabled = 0
			}
			m.ui("menu_set_enabled", h, uintptr(menuID(g, j)), enabled)
		}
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
	if m.a.v.Computer {
		x, y := m.keyboardAnchor()
		return m.driveMenuAt(m.a.v.DrivePicked-1, x, y)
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
