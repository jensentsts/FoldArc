//go:build !portable

package main

import (
	"errors"
	"math"
	"runtime"
	"syscall"
	"unsafe"
)

func (m *listMouse) popup(kind string, x, y float32) bool {
	h := m.menus[kind]
	if h == 0 {
		return false
	}
	for g, name := range menuTypes {
		if name != kind {
			continue
		}
		for j, it := range contextActions(kind, false) {
			if it.Op == "" {
				continue
			}
			enabled := uintptr(1)
			needsArchive := it.Op == "smart" || it.Op == "test" || it.Op == "extract" || it.Op == "delete" || it.Op == "paste" || it.Op == "insert" || it.Op == "insertDir" || it.Op == "rename" || it.Op == "replace" || it.Op == "editFile"
			if it.Op == "editFile" {
				for id := range m.a.selection {
					if !editorAllowed(m.a.b.items[id].name) {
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
	if !m.enabled() || m.typing {
		return false
	}
	clip := m.rect(m.scroll)
	first := m.rect(m.find("firstrow"))
	for i, row := range m.a.v.Rows {
		if m.a.selection[row.ID] {
			y := max(clip.t+8, min(clip.b-8, first.t+(float32(i)+0.5)*(first.b-first.t)))
			return m.popup(m.a.menuFor(row.ID), clip.l+92, y)
		}
	}
	for _, id := range m.a.order {
		if m.a.selection[id] {
			return m.popup(m.a.menuFor(id), clip.l+92, clip.t+16)
		}
	}
	return m.popup("emptyMenu", clip.l+92, clip.t+16)
}
func copyPathText(text string) error {
	if text == "" {
		return errors.New("请选择文件或文件夹")
	}
	payload, err := syscall.UTF16FromString(text)
	if err != nil {
		return err
	}
	return setClipboardBytes(13, payload, true)
}
func setClipboardBytes(format uintptr, payload []uint16, empty bool) error {
	size := uintptr(len(payload) * 2)
	h, _, _ := dragAlloc.Call(0x42, size)
	if h == 0 {
		return errors.New("无法分配剪贴板内存")
	}
	defer func() {
		if h != 0 {
			dragFree.Call(h)
		}
	}()
	addr, _, _ := dragLock.Call(h)
	if addr == 0 {
		return errors.New("无法写入剪贴板")
	}
	dragCopyMemory.Call(addr, uintptr(unsafe.Pointer(&payload[0])), size)
	runtime.KeepAlive(payload)
	dragUnlock.Call(h)
	if ok, _, _ := user.NewProc("OpenClipboard").Call(owner); ok == 0 {
		return errors.New("剪贴板暂时不可用")
	}
	defer user.NewProc("CloseClipboard").Call()
	if empty {
		if ok, _, _ := user.NewProc("EmptyClipboard").Call(); ok == 0 {
			return errors.New("剪贴板暂时不可用")
		}
	}
	if ok, _, _ := user.NewProc("SetClipboardData").Call(format, h); ok == 0 {
		return errors.New("无法写入剪贴板")
	}
	h = 0
	return nil
}
