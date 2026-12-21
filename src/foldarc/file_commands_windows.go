//go:build !portable

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

func (m *listMouse) contextAvailable(op string) bool {
	a := m.a
	v := &a.v
	if !a.browserCommands().allows(op) || v.ReadOnly && requiresWrite(op) {
		return false
	}
	switch op {
	case "enter":
		return !v.Draft || v.Selected == 1
	case "up":
		return v.CanUp
	case "all", "invert":
		return len(a.order) > 0
	case "properties":
		return !v.Vacant
	case "rootStation", "rootHistory":
		t := a.tab(a.menuTab)
		id := stationID
		if op == "rootHistory" {
			id = clipID
		}
		return t != nil && filepath.IsAbs(t.file) && a.canReceive(id)
	case "renameRoot":
		t := a.tab(a.menuTab)
		return t != nil && !t.locked
	case "smart", "test", "extract", "delete", "insert", "insertDir", "replace":
		return v.HasArchive
	case "editFile", "chooseEditor":
		if !v.HasArchive || len(a.selection) != 1 {
			return false
		}
		for id := range a.selection {
			return canChooseEditor(a.b.items[id].name)
		}
		return false
	case "toggleLock":
		return v.TabID != 0 && !v.FixedLock && v.ReadOnly
	case "deleteLocal", "deleteForever", "packNow", "packEach", "packSeven":
		return v.Local && v.Shelf == 0 && v.Selected > 0 && !v.ReadOnly && !m.expanded
	case "undoBin":
		return len(m.undoBin) > 0 && v.Local && v.Shelf == 0 && !m.expanded
	case "pasteInto", "paste":
		if !v.Local || (v.Shelf >= stationID && op == "paste") {
			return true
		}
		if op == "pasteInto" && !filepath.IsAbs(m.menuPath) {
			return false
		}
		present, _, _ := user.NewProc("IsClipboardFormatAvailable").Call(cfHDROP)
		return present != 0
	case "contextNew", "pickSources":
		return v.Local || v.Options != nil && !v.ReadOnly
	case "joinDraft":
		return v.HasDraft
	case "sendStation":
		return a.cfg.acceptsFiles(stationID) && v.Shelf < stationID
	case "shelfRestore":
		return v.Restorable
	case "none":
		return len(a.selection) > 0
	case "peek":
		return v.Selected == 1
	case "shareFiles", "cutFiles", "copyFiles":
		return len(a.actionSelection()) != 0
	case "rename":
		return v.Selected == 1 && !v.ReadOnly
	case "folderTab", "tabNew", "tabDuplicate":
		return m.tabsReady() && len(a.panes.tabs) < maxManagerTabs
	case "tabClose", "tabKeep":
		return len(a.panes.tabs) > 1
	case "tabRight", "tabBottom", "tabDetach":
		for _, tab := range a.panes.tabs {
			if tab.id == m.menuPane {
				paired := a.panes.pair(tab).first != nil
				if op == "tabDetach" {
					return paired
				}
				return paired || tab != a.panes.active || len(a.panes.tabs) < maxManagerTabs
			}
		}
		return false
	case "tabCopyPath":
		return m.menuPath != ""
	case "windowTarget", "copyBranch":
		return filepath.IsAbs(m.menuPath)
	}
	return true
}

func (m *listMouse) fileCommand(op string) {
	a := m.a
	if a.v.Busy || a.v.Dialog != nil || !m.contextAvailable(op) {
		return
	}
	var err error
	switch op {
	case "deleteLocal", "deleteForever":
		m.askDelete(op == "deleteForever")
	case "undoBin":
		m.undoDelete()
	case "deletePrefs":
		if a.v.Settings == 0 {
			a.remember()
		}
		a.v.Settings = 8
		a.historyFlags()
		a.revision++
	case "binOpen":
		err = openRecycleBin()
	case "binProperties":
		m.startShellDialog([]string{recyclePath}, op)
	case "binEmpty":
		// The native prompt reports the current count, even when another app
		// changed the bin while the context menu was open.
		hwnd := owner
		a.run("正在打开回收站…", func(ctx context.Context, _ progress) (func(), error) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			if hr, _, _ := ole.NewProc("OleInitialize").Call(0); int32(hr) < 0 {
				return nil, transferError(hr)
			}
			defer ole.NewProc("OleUninitialize").Call()
			hr, _, _ := shell.NewProc("SHEmptyRecycleBinW").Call(hwnd, 0, 0) // never suppress Windows confirmation
			if hr == 1 || uint32(hr) == 0x800704c7 {
				return nil, context.Canceled
			}
			if int32(hr) < 0 {
				return nil, transferError(hr)
			}
			return func() { m.undoBin = nil; a.status("就绪", false) }, nil
		})
	case "pasteInto":
		if _, managed := a.cfg.shelfAt(m.menuPath); !managed {
			a.pasteToFolder(m.menuPath)
		}
	case "copyBranch":
		err = copyTransfer([]string{m.menuPath}, dropCopy)
		if err == nil {
			a.status("已复制", false)
		}
	case "windowTarget":
		var exe string
		if exe, err = os.Executable(); err == nil {
			cmd := exec.Command(exe, m.menuPath)
			if err = cmd.Start(); err == nil {
				go cmd.Wait()
			}
		}
	case "linkLocation":
		p := m.menuPath
		if !filepath.IsAbs(p) || !strings.EqualFold(filepath.Ext(p), ".lnk") {
			return
		}
		a.run("正在读取目录…", func(ctx context.Context, _ progress) (func(), error) {
			target, err := shortcutPath(p)
			if err != nil {
				return nil, err
			}
			return func() {
				if filepath.Dir(target) == target {
					a.explore(target, "", "dir")
				} else {
					a.explore(filepath.Dir(target), filepath.Base(target), "dir")
				}
			}, nil
		})
	case "folderTab", "tabDuplicate":
		a.openFolderTab(m.menuPath)
	case "tabNew":
		a.act(command{Op: "paneNew"})
	case "tabClose", "tabKeep", "tabDetach":
		a.act(command{Op: "pane" + strings.TrimPrefix(op, "tab"), Index: m.menuPane})
	case "tabRight", "tabBottom":
		a.act(command{Op: "paneDock", Index: m.menuPane, Text: strings.ToLower(strings.TrimPrefix(op, "tab"))})
	case "tabCopyPath":
		err = copyPathText(m.menuPath)
	case "archiveSmart", "archiveQuick", "archiveTest":
		if paths := a.shellPaths(); len(paths) == 1 && len(a.selection) == 1 && nestedArchive(paths[0]) {
			action := map[string]string{"archiveSmart": "smart", "archiveQuick": "extract", "archiveTest": "test"}[op]
			a.openInput(&archiveInput{file: paths[0], member: -1, action: action}, "")
		}
	case "packNow", "packEach", "packSeven":
		a.quickPack(op, a.shellPaths())
	case "sortName", "sortType", "sortSize", "sortDate", "sortAsc", "sortDesc":
		if a.b == nil || !a.v.listing() || a.v.Collection {
			return
		}
		a.setSort(strings.ToLower(op[4:]), true)
		a.revision++
	}
	if err != nil {
		a.status(err.Error(), true)
	}
}

// Read IShellLinkW without executing its target, parameters or an advertised
// installer. Virtual and broken shortcuts still have Windows Properties.
func shortcutPath(path string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2); int32(hr) < 0 {
		return "", transferError(hr)
	}
	defer ole.NewProc("CoUninitialize").Call()
	cls := guid{0x21401, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iid := cls
	iid.A = 0x214f9
	var link *com
	if hr, _, _ := ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&link))); int32(hr) < 0 || link == nil {
		return "", transferError(hr)
	}
	defer link.call(2)
	iid.A = 0x10b // IPersistFile
	var persist *com
	if hr := link.call(0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&persist))); int32(hr) < 0 || persist == nil {
		return "", transferError(hr)
	}
	defer persist.call(2)
	if hr := persist.call(5, uintptr(unsafe.Pointer(wide(path))), 0); int32(hr) < 0 {
		return "", transferError(hr)
	}
	buf := make([]uint16, 32768)
	hr := link.call(3, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
	target := syscall.UTF16ToString(buf)
	if hr != 0 || !filepath.IsAbs(target) {
		return "", errors.New("快捷方式没有可用的本地目标")
	}
	if _, err := os.Stat(target); err != nil {
		return "", err
	}
	return filepath.Clean(target), nil
}
