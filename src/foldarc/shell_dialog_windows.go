//go:build !portable

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Property handlers and shortcut menu extensions are third-party DLLs.
// Host them in a short-lived STA process, so modal loops or a fault cannot
// block the archive worker, the UI thread or an in-progress save.
type shellDialog struct {
	Files                           []string
	Menu, Share, Reveal, Background bool
	X, Y                            int32
}

func (m *listMouse) startShellDialog(files []string, op string) {
	a := m.a
	req := shellDialog{Files: files, Menu: op == "moreShell" || op == "targetShell" || op == "shareFiles", Share: op == "shareFiles", Reveal: op == "reveal", X: m.menuX, Y: m.menuY}
	req.Background = op == "moreShell" && a.v.Local && !a.v.Collection && a.v.Shelf == 0 && len(a.actionSelection()) == 0
	msg := "无法打开属性"
	if req.Menu {
		msg = "无法显示系统菜单"
	} else if req.Reveal {
		msg = "无法在文件资源管理器中显示"
	}
	// Never let the completion of a slow extension refresh another visit.
	visit := a.v.Visit
	dir := ""
	if a.b != nil && a.b.local && !a.v.Collection && a.b.shelf == nil && !req.Reveal {
		dir = a.b.file
	}
	go func() {
		var before os.FileInfo
		if dir != "" {
			before, _ = os.Stat(dir)
		}
		err := req.run()
		if err != nil {
			a.update <- func() { a.status(msg, true) }
		} else if before != nil {
			if after, e := os.Stat(dir); e == nil && !before.ModTime().Equal(after.ModTime()) {
				a.update <- func() {
					if a.v.Visit == visit && a.b != nil && a.b.file == dir && m.enabled() && !m.expanded && !m.typing && a.query == "" {
						m.enqueue(command{Op: "refreshDir"})
					}
				}
			}
		}
	}()
}
func (d shellDialog) run() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "--windows-shell-ui")
	cmd.Stdin = bytes.NewReader(data)
	return cmd.Run()
}

func runShellDialog() error {
	var d shellDialog
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 32<<20)).Decode(&d); err != nil {
		return err
	}
	if len(d.Files) == 0 {
		return errors.New("empty Shell selection")
	}
	for _, p := range d.Files {
		if p != recyclePath && !filepath.IsAbs(p) || wide(p) == nil {
			return errors.New("invalid Shell path")
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := ole.NewProc("OleInitialize").Call(0); int32(hr) < 0 {
		return fmt.Errorf("OleInitialize: %08x", hr)
	}
	defer ole.NewProc("OleUninitialize").Call()
	defer retainShellProcess()()
	if len(d.Files) == 1 && d.Files[0] == recyclePath {
		var id uintptr
		hr, _, _ := shell.NewProc("SHParseDisplayName").Call(uintptr(unsafe.Pointer(wide(recyclePath))), 0, uintptr(unsafe.Pointer(&id)), 0, 0)
		if int32(hr) < 0 || id == 0 {
			return errBinGone
		}
		defer binFree.Call(id)
		menu, err := shellSelection([]uintptr{id}, true)
		if err != nil {
			return err
		}
		defer menu.call(2)
		return invokeBinVerb(menu, 0, "properties")
	}
	if d.Menu && d.Background && len(d.Files) == 1 {
		return d.backgroundMenu()
	}
	if !d.Menu && !d.Reveal && len(d.Files) == 1 {
		ok, _, err := shell.NewProc("SHObjectProperties").Call(0, 2, uintptr(unsafe.Pointer(wide(d.Files[0]))), 0) // SHOP_FILEPATH
		if ok == 0 {
			return err
		}
		return nil
	}
	return d.withSelection()
}

// Some Windows property pages run on a new thread. The Shell releases
// its process reference when the last page closes. Keep servicing this
// apartment while it is in use, without sleeping for an arbitrary duration.
func retainShellProcess() func() {
	var ref *com
	var count int32
	var pins runtime.Pinner
	pins.Pin(&count)
	create := windows.NewLazySystemDLL("shlwapi.dll").NewProc("SHCreateThreadRef")
	set := shell.NewProc("SHSetInstanceExplorer")
	hr, _, _ := create.Call(uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&ref)))
	if int32(hr) < 0 || ref == nil {
		pins.Unpin()
		return func() {}
	}
	threadRef := windows.NewLazySystemDLL("shlwapi.dll").NewProc("SHSetThreadRef")
	threadRef.Call(uintptr(unsafe.Pointer(ref)))
	set.Call(uintptr(unsafe.Pointer(ref)))
	return func() {
		threadRef.Call(0)
		defer pins.Unpin()
		defer ref.call(2)
		defer set.Call(0)
		wait := user.NewProc("MsgWaitForMultipleObjects")
		peek := user.NewProc("PeekMessageW")
		translate := user.NewProc("TranslateMessage")
		dispatch := user.NewProc("DispatchMessageW")
		var msg [8]uintptr
		pins.Pin(&msg)
		p := uintptr(unsafe.Pointer(&msg[0]))
		for atomic.LoadInt32(&count) > 1 {
			wait.Call(0, 0, 0, 150, 0x4ff)
			for {
				if ok, _, _ := peek.Call(p, 0, 0, 0, 1); ok == 0 {
					break
				}
				translate.Call(p)
				dispatch.Call(p)
			}
		}
	}
}

func shellFolder(path string) (*com, error) {
	item, err := filesystemItem(path)
	if err != nil {
		return nil, err
	}
	defer item.call(2)
	var f *com
	handler := guid{0x3981e224, 0xf559, 0x11d3, [8]byte{0x8e, 0x3a, 0, 0xc0, 0x4f, 0x68, 0x37, 0xd5}} // BHID_SFObject
	iid := guid{0x214e6, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	if hr := item.call(3, 0, uintptr(unsafe.Pointer(&handler)), uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&f))); int32(hr) < 0 || f == nil {
		return nil, transferError(hr)
	}
	return f, nil
}

// Ask the folder for the menu of its view. Passing the folder itself as
// a selection would offer to rename or delete the directory we are in.
func (d shellDialog) backgroundMenu() error {
	folder, err := shellFolder(d.Files[0])
	if err != nil {
		return err
	}
	defer folder.call(2)
	iid := guid{0x214e4, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	var menu *com
	hr := folder.call(8, 0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&menu))) // CreateViewObject(IContextMenu)
	if int32(hr) < 0 || menu == nil {
		viewID := iid
		viewID.A = 0x214e3 // IShellView
		var view *com
		hr = folder.call(8, 0, uintptr(unsafe.Pointer(&viewID)), uintptr(unsafe.Pointer(&view)))
		if int32(hr) < 0 || view == nil {
			return fmt.Errorf("Shell view: %08X", uint32(hr))
		}
		defer view.call(2)
		hr = view.call(15, 0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&menu))) // GetItemObject(SVGIO_BACKGROUND)
		if int32(hr) < 0 || menu == nil {
			return fmt.Errorf("Shell background: %08X", uint32(hr))
		}
	}
	defer menu.call(2)
	return d.popup(menu)
}

// A CF_HDROP alone is not sufficient for SHMultiFileProperties. Let the
// Shell bind the original PIDLs to IDataObject (CFSTR_SHELLIDLIST) or
// IContextMenu, preserving names, icons and installed property pages.
func (d shellDialog) withSelection() error {
	ids := make([]uintptr, len(d.Files))
	defer func() {
		free := ole.NewProc("CoTaskMemFree")
		for _, p := range ids {
			if p != 0 {
				free.Call(p)
			}
		}
	}()
	parse := shell.NewProc("SHParseDisplayName")
	for i, file := range d.Files {
		hr, _, _ := parse.Call(uintptr(unsafe.Pointer(wide(file))), 0, uintptr(unsafe.Pointer(&ids[i])), 0, 0)
		if int32(hr) < 0 || ids[i] == 0 {
			return fmt.Errorf("SHParseDisplayName: %08X", uint32(hr))
		}
	}
	if d.Reveal {
		return revealShellItems(d.Files, ids)
	}
	object, err := shellSelection(ids, d.Menu)
	if err != nil {
		return err
	}
	defer object.call(2)
	if d.Menu {
		return d.popup(object)
	}
	hr, _, _ := shell.NewProc("SHMultiFileProperties").Call(uintptr(unsafe.Pointer(object)), 0)
	if int32(hr) < 0 {
		return fmt.Errorf("SHMultiFileProperties: %08X", uint32(hr))
	}
	return nil
}

func shellSelection(ids []uintptr, menu bool) (*com, error) {
	var array *com
	hr, _, _ := shell.NewProc("SHCreateShellItemArrayFromIDLists").Call(uintptr(len(ids)), uintptr(unsafe.Pointer(&ids[0])), uintptr(unsafe.Pointer(&array)))
	if int32(hr) < 0 || array == nil {
		return nil, fmt.Errorf("Shell item array: %08X", uint32(hr))
	}
	defer array.call(2)
	handler := guid{0xb8c0bd9f, 0xed24, 0x455c, [8]byte{0x83, 0xe6, 0xd5, 0x39, 0x0c, 0x4f, 0xe8, 0xc4}} // BHID_DataObject
	iid := guid{0x10e, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	if menu {
		handler = guid{0x3981e225, 0xf559, 0x11d3, [8]byte{0x8e, 0x3a, 0, 0xc0, 0x4f, 0x68, 0x37, 0xd5}} // BHID_SFUIObject
		iid.A = 0x214e4                                                                                  // IContextMenu
	}
	var object *com
	hr = array.call(3, 0, uintptr(unsafe.Pointer(&handler)), uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&object)))
	if int32(hr) < 0 || object == nil {
		return nil, fmt.Errorf("BindToHandler: %08X", uint32(hr))
	}
	return object, nil
}
func revealShellItems(files []string, ids []uintptr) error {
	open := shell.NewProc("SHOpenFolderAndSelectItems")
	if len(ids) == 1 {
		hr, _, _ := open.Call(ids[0], 0, 0, 0)
		if int32(hr) < 0 {
			return fmt.Errorf("show selection: %08X", uint32(hr))
		}
		return nil
	}
	if !sameParent(files) {
		return errors.New("unrelated folders")
	}
	var parent uintptr
	dir := wide(filepath.Dir(files[0]))
	hr, _, _ := shell.NewProc("SHParseDisplayName").Call(uintptr(unsafe.Pointer(dir)), 0, uintptr(unsafe.Pointer(&parent)), 0, 0)
	if int32(hr) < 0 || parent == 0 {
		return fmt.Errorf("parent folder: %08X", uint32(hr))
	}
	defer ole.NewProc("CoTaskMemFree").Call(parent)
	children := make([]uintptr, len(ids))
	last := shell.NewProc("ILFindLastID")
	for i, id := range ids {
		children[i], _, _ = last.Call(id)
		if children[i] == 0 {
			return errors.New("missing child item")
		}
	}
	hr, _, _ = open.Call(parent, uintptr(len(children)), uintptr(unsafe.Pointer(&children[0])), 0)
	if int32(hr) < 0 {
		return fmt.Errorf("show selection: %08X", uint32(hr))
	}
	return nil
}

func sameParent(files []string) bool {
	if len(files) < 1 {
		return false
	}
	dir := fileKey(filepath.Dir(files[0]))
	for _, file := range files[1:] {
		if fileKey(filepath.Dir(file)) != dir {
			return false
		}
	}
	return true
}

type menuInvocation struct {
	size, mask                                          uint32
	window, verb, parameters, directory                 uintptr
	show                                                int32
	hotKey                                              uint32
	icon, title, verbW, parametersW, directoryW, titleW uintptr
	x, y                                                int32
}

func (d shellDialog) popup(menu *com) error {
	// A private popup owner receives menu messages on this STA. Forward
	// dynamic submenus, owner drawing, and mnemonic keys to IContextMenu3/2.
	h, _, err := user.NewProc("CreateWindowExW").Call(0x80, uintptr(unsafe.Pointer(wide("STATIC"))), 0, 0x80000000, uintptr(d.X), uintptr(d.Y), 1, 1, 0, 0, 0, 0)
	if h == 0 {
		return err
	}
	defer user.NewProc("DestroyWindow").Call(h)
	var extra *com
	iid := guid{0xbcfce0a0, 0xec17, 0x11d0, [8]byte{0x8d, 0x10, 0x00, 0xa0, 0xc9, 0x0f, 0x27, 0x19}}
	v3 := int32(menu.call(0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&extra)))) >= 0
	if !v3 {
		iid = guid{0x214f4, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
		menu.call(0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&extra)))
	}
	if extra != nil {
		defer extra.call(2)
		var original uintptr
		next := user.NewProc("CallWindowProcW")
		callback := syscall.NewCallback(func(w, msg, wp, lp uintptr) uintptr {
			if msg == 0x117 || msg == 0x120 || ((msg == 0x2b || msg == 0x2c) && wp == 0) {
				if v3 {
					var result uintptr
					if extra.call(7, msg, wp, lp, uintptr(unsafe.Pointer(&result))) == 0 {
						return result
					}
				} else if msg != 0x120 && extra.call(6, msg, wp, lp) == 0 {
					return 0
				}
			}
			ret, _, _ := next.Call(original, w, msg, wp, lp)
			return ret
		})
		setProc := user.NewProc("SetWindowLongPtrW")
		if unsafe.Sizeof(uintptr(0)) == 4 {
			setProc = user.NewProc("SetWindowLongW")
		}
		original, _, err = setProc.Call(h, ^uintptr(3), callback)
		if original == 0 {
			return err
		}
		defer setProc.Call(h, ^uintptr(3), original)
	}
	popup, _, err := user.NewProc("CreatePopupMenu").Call()
	if popup == 0 {
		return err
	}
	defer user.NewProc("DestroyMenu").Call(popup)
	hr := menu.call(3, popup, 0, 1, 0x7fff, 0)
	if int32(hr) < 0 || uint16(hr) == 0 {
		return fmt.Errorf("QueryContextMenu: %08X", uint32(hr))
	}
	user.NewProc("SetForegroundWindow").Call(h)
	var id uintptr
	// Only use a canonical verb reported by this exact selection. If no
	// native share handler exists, leave the choice to the Shell menu.
	if d.Share {
		for n := uintptr(0); n < uintptr(uint16(hr)); n++ {
			var buf [128]byte
			if menu.call(5, n, 0, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))) == 0 {
				verb := windows.ByteSliceToString(buf[:])
				if strings.EqualFold(verb, "modernshare") || strings.EqualFold(verb, "Windows.ModernShare") {
					id = n + 1
					break
				}
			}
		}
	}
	if id == 0 {
		id, _, _ = user.NewProc("TrackPopupMenuEx").Call(popup, 0x102, uintptr(d.X), uintptr(d.Y), h, 0) // TPM_RETURNCMD | TPM_RIGHTBUTTON
	}
	if id == 0 || id > uintptr(uint16(hr)) {
		return nil
	}
	// The ordinal belongs to this populated menu.
	call := menuInvocation{mask: 0x20000000 | 0x4000 | 0x100, window: h, verb: id - 1, verbW: id - 1, show: 1, x: d.X, y: d.Y}
	call.size = uint32(unsafe.Sizeof(call))
	hr = menu.call(4, uintptr(unsafe.Pointer(&call)))
	if int32(hr) < 0 && uint32(hr) != 0x800704c7 {
		return fmt.Errorf("InvokeCommand: %08X", uint32(hr))
	}
	return nil
}

func revealOutputs(paths []string) error { return (shellDialog{Files: paths, Reveal: true}).run() }
