//go:build !portable

package main

import (
	"runtime"
	"syscall"
	"unsafe"
)

// An explicit folder is a new target even when the pane hasn't changed.
// Workspace tree drops are separate actions and never use this predicate.
func (m *listMouse) sameDragTarget(dir string) bool {
	src := m.dragOrigin
	if src == nil {
		return false
	}
	if dir == "" {
		b := m.a.b
		if src.pane == b {
			return true
		}
		if b == nil || !b.local || b.shelf != nil || !m.a.v.listing() {
			return false
		}
		dir = b.file
	}
	return src.dirs[fileKey(dir)]
}

// WM_DROPFILES has no hover notification. Register an STA file target so that
// any file source, including this window, can navigate during a drag.
// Keep WM_DROPFILES for apps that explicitly post it and as a fallback.
func (m *listMouse) installDropTarget(accept func([]string, bool, bool)) func() {
	hwnd := owner
	// With WS_EX_ACCEPTFILES set, the Shell retries an OLE rejection as
	// WM_DROPFILES. A rejected gesture must stay rejected.
	legacy := func() func() {
		shell.NewProc("DragAcceptFiles").Call(hwnd, 1)
		return func() { shell.NewProc("DragAcceptFiles").Call(hwnd, 0) }
	}
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return legacy()
	} // packed POINTL
	if hr, _, _ := ole.NewProc("OleInitialize").Call(0); int32(hr) < 0 {
		return legacy()
	}
	uninit := func() { ole.NewProc("OleUninitialize").Call() }
	screenToClient := user.NewProc("ScreenToClient")
	var table [7]uintptr
	obj := struct{ vt *[7]uintptr }{&table}
	var pin runtime.Pinner
	pin.Pin(&obj)
	pin.Pin(&table)
	references := uintptr(1)
	unknown := guid{0, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	target := unknown
	target.A = 0x122
	table[0] = syscall.NewCallback(func(self uintptr, id *guid, out *uintptr) uintptr {
		*out = 0
		if *id != unknown && *id != target {
			return 0x80004002
		}
		*out = self
		references++
		return 0
	})
	table[1] = syscall.NewCallback(func(uintptr) uintptr { references++; return references })
	table[2] = syscall.NewCallback(func(uintptr) uintptr { references--; return references })
	format := dragFormat{id: cfHDROP, aspect: 1, index: -1, medium: tymedHGlobal}
	var files, over, mayMove, peer bool
	var highlight bounds
	var shelf int
	var dest string
	var helper *com
	leave := func() {
		shelf = 0
		files, over, mayMove, dest = false, false, false, ""
		highlight = bounds{}
		m.captionDrag = captionDrag{}
		m.watchFolder("")
		m.hideDrop()
		if helper != nil {
			helper.call(4)
			helper.call(2)
			helper = nil
		}
	}
	var tab bool
	update := func(pt uintptr, effect *uint32) [2]int32 {
		screen := [2]int32{int32(pt), int32(pt >> 32)}
		client := screen
		screenToClient.Call(hwnd, uintptr(unsafe.Pointer(&client[0])))
		k := scaleFor(hwnd)
		x, y := float32(client[0])*k, float32(client[1])*k
		// FoldArc owns the copy/move choice. Never signal MOVE to a source:
		// it could then delete originals before a later confirmation.
		*effect &= dropCopy
		if !files || m.a.v.Busy || m.a.v.Opening || m.a.v.Dialog != nil {
			*effect = 0
		}
		shelf, peer = 0, false
		tab = false
		if files && m.trackCaption(x, y) {
			if area, hit := m.tabDropArea(x, y); hit {
				tab, over, dest = true, false, ""
				if len(m.a.panes.tabs) >= maxManagerTabs {
					*effect = 0
					area = bounds{}
				}
				if highlight != area {
					m.hideDrop()
					if *effect != 0 {
						m.paintTreeDrop(area)
					}
					highlight = area
				}
				return screen
			}
			if highlight != (bounds{}) && m.captionDrag.op == "" {
				m.hideDrop()
			}
			highlight = bounds{}
			dest, over = m.captionDrop(x, y)
			if !over || dest != "" && m.sameDragTarget(dest) {
				*effect = 0
			}
			return screen
		}
		over = m.enabled() && m.inTree(x, y)
		dest = ""
		var next bounds
		if *effect != 0 && over {
			shelf = max(0, m.rootAt(x, y)-shelfBase)
		}
		if shelf != 0 {
			if m.hoverDir.path != "" {
				m.watchFolder("")
				m.hideDrop()
			}
			src := m.dragOrigin
			if !m.a.canReceive(shelf) || (src != nil && src.pane != nil && src.pane.shelf != nil && src.pane.shelf.store.id == shelf) {
				*effect = 0
			} else {
				next = m.treeRowBounds(y)
			}
		} else if *effect != 0 && over && !m.a.v.inWorkspace() {
			dest = m.pointFolder(x, y)
			if dest == "" || m.sameDragTarget(dest) {
				dest = ""
				*effect = 0
			}
			if dest != m.hoverDir.path {
				m.showTarget(x, y, dest)
				highlight = bounds{}
			}
		} else if *effect != 0 && !over && m.hoverDir.preview != nil && within(m.rect(m.find("grid")), x, y) {
			dest = m.hoverDir.path
			m.hideDrop()
		} else {
			if m.hoverDir.path != "" {
				m.watchFolder("")
				m.hideDrop()
			}
			if *effect != 0 {
				if over {
					clip := m.rect(m.find("treeScroll"))
					next = bounds{clip.l + 4, clip.t + 2, clip.r - 8, clip.b - 2}
				} else {
					dest, next, peer = m.peerDropTarget(x, y)
					if !peer {
						dest, next = m.listFolderTarget(x, y)
					}
					if (peer && dest == "") || m.sameDragTarget(dest) {
						next = bounds{}
						*effect = 0
					}
				}
			}
		}
		if next != highlight {
			highlight = next
			if next == (bounds{}) {
				m.hideDrop()
			} else {
				m.paintTreeDrop(next)
			}
		}
		return screen
	}
	table[3] = syscall.NewCallback(func(_ uintptr, data *com, _ uintptr, pt uintptr, effect *uint32) uintptr {
		mayMove = *effect&dropMove != 0
		files = data != nil && *effect&dropCopy != 0 && data.call(5, uintptr(unsafe.Pointer(&format))) == 0
		p := update(pt, effect)
		helper = dragHelper(guid{0x4657278b, 0x411b, 0x11d2, [8]byte{0x83, 0x9a, 0, 0xc0, 0x4f, 0xd9, 0x18, 0xd0}})
		if helper != nil {
			helper.call(3, hwnd, uintptr(unsafe.Pointer(data)), uintptr(unsafe.Pointer(&p[0])), uintptr(*effect))
		}
		return 0
	})
	table[4] = syscall.NewCallback(func(_, _ uintptr, pt uintptr, effect *uint32) uintptr {
		p := update(pt, effect)
		if helper != nil {
			helper.call(5, uintptr(unsafe.Pointer(&p[0])), uintptr(*effect))
		}
		return 0
	})
	table[5] = syscall.NewCallback(func(uintptr) uintptr { leave(); return 0 })
	table[6] = syscall.NewCallback(func(_ uintptr, data *com, keys, pt uintptr, effect *uint32) uintptr {
		defer leave()
		p := update(pt, effect)
		if data == nil || *effect == 0 {
			*effect = 0
			return 0
		}
		*effect = 0
		var med dragMedium
		if data.call(3, uintptr(unsafe.Pointer(&format)), uintptr(unsafe.Pointer(&med))) != 0 {
			return 0
		}
		defer ole.NewProc("ReleaseStgMedium").Call(uintptr(unsafe.Pointer(&med)))
		if med.kind != tymedHGlobal {
			return 0
		}
		paths, err := dropFilePaths(med.handle)
		if err != nil {
			return 0
		}
		// Paths from other windows become available only on Drop. Do not
		// request delayed data from another application on every DragOver.
		dir := dest
		if dir == "" && !over && m.enabled() && m.a.v.Local && m.a.b != nil && m.a.b.shelf == nil {
			dir = m.a.b.file
		}
		if tab && len(paths) != 1 || !tab && sameDropLocation(paths, dir) {
			return 0
		}
		if helper != nil {
			helper.call(6, uintptr(unsafe.Pointer(data)), uintptr(unsafe.Pointer(&p[0])), dropCopy)
			helper.call(2)
			helper = nil
		}
		m.dropTab = tab
		m.dropTree = over || dest != ""
		m.dropPeer = peer
		m.dropShelf = shelf
		m.dropFolder = dest
		m.dragConsumed = m.dragOrigin != nil
		// Respect copy-only sources even if Shift was held on release.
		accept(paths, !mayMove || keys&8 != 0, mayMove && keys&4 != 0)
		*effect = dropCopy
		return 0
	})
	hr, _, _ := ole.NewProc("RegisterDragDrop").Call(hwnd, uintptr(unsafe.Pointer(&obj)))
	if int32(hr) < 0 {
		pin.Unpin()
		uninit()
		return legacy()
	}
	shell.NewProc("DragAcceptFiles").Call(hwnd, 0)
	return func() {
		ole.NewProc("RevokeDragDrop").Call(hwnd)
		if helper != nil {
			helper.call(4)
			helper.call(2)
		}
		pin.Unpin()
		uninit()
	}
}

func dragHelper(id guid) *com {
	cls := guid{0x4657278a, 0x411b, 0x11d2, [8]byte{0x83, 0x9a, 0, 0xc0, 0x4f, 0xd9, 0x18, 0xd0}}
	var h *com
	ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&h)))
	return h
}
