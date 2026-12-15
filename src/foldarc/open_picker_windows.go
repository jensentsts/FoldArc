//go:build !portable

package main

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// Keep Windows' normal double-click navigation and file multiselect.
// A separate button accepts the selected folder or the folder being browsed.
func (a *app) requestOpen(pw string) { a.requestPicker(pw, false) }
func (a *app) requestAdd()           { a.requestPicker("", true) }

func (a *app) requestPicker(pw string, adding bool) {
	fallback := func() {
		if adding {
			a.chooseAddKind()
		} else {
			a.chooseOpenKind(pw)
		}
	}
	d, err := newFileDialog()
	if err != nil {
		fallback()
		return
	}
	defer d.call(2)
	p := &openPicker{dialog: d, translate: a.translate, adding: adding}
	var pin runtime.Pinner
	pin.Pin(p)
	defer pin.Unpin()
	if !p.configure() {
		// Older Shell implementations can still offer the two standard pickers.
		fallback()
		return
	}
	defer p.custom.call(2)
	defer d.call(8, uintptr(p.cookie)) // Unadvise
	files, err := p.show()
	switch {
	case err != nil:
		a.ask(decision{Title: p.title(), Detail: err.Error(), Primary: "确定"}, nil)
	case adding:
		a.addInputs(files)
	case p.folder != "":
		a.explore(p.folder, "", "dir")
	case len(files) != 0:
		a.openMany(files, pw)
	}
}

func shellItemPath(item *com) string {
	var name *uint16
	// IShellItem::GetDisplayName(SIGDN_FILESYSPATH)
	if int32(item.call(5, 0x80058000, uintptr(unsafe.Pointer(&name)))) < 0 || name == nil {
		return ""
	}
	defer ole.NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(name)))
	return readWide(name)
}

type openPicker struct {
	dialog, custom   *com
	translate        func(string) string
	events, controls pickerSink
	refs             atomic.Int32
	cookie           uint32
	selected, adding bool
	batch            []string
	folder           string
}

const openFolderID = 101

func (p *openPicker) title() string {
	if p.adding {
		return "添加文件或文件夹"
	}
	return "打开文件夹、图片或压缩包"
}
func (p *openPicker) folderLabel() string {
	if p.adding {
		if p.selected {
			return "添加所选项目"
		}
		return "添加当前文件夹"
	}
	if p.selected {
		return "打开所选文件夹"
	}
	return "打开当前文件夹"
}

func (p *openPicker) configure() bool {
	d := p.dialog
	// FOS_NOCHANGEDIR | FORCEFILESYSTEM | ALLOWMULTISELECT | PATHMUSTEXIST | FILEMUSTEXIST
	if int32(d.call(9, 8|0x40|0x200|0x800|0x1000)) < 0 {
		return false
	}
	d.call(17, uintptr(unsafe.Pointer(wide(p.translate(p.title())))))
	type filter struct{ name, patterns *uint16 }
	var filters []filter
	pattern := "所有文件|*.*|"
	if p.adding {
		d.call(18, uintptr(unsafe.Pointer(wide(p.translate("添加")))))
	} else {
		pattern = archiveFilters() + pattern
	}
	parts := strings.Split(pattern, "|")
	for len(parts) >= 2 {
		filters = append(filters, filter{wide(p.translate(parts[0])), wide(parts[1])})
		parts = parts[2:]
	}
	if int32(d.call(4, uintptr(len(filters)), uintptr(unsafe.Pointer(&filters[0])))) < 0 {
		return false
	}
	iid := guid{0xe6fdd21a, 0x163f, 0x4975, [8]byte{0x9c, 0x8c, 0xa6, 0x9f, 0x1b, 0xa3, 0x70, 0x34}} // IFileDialogCustomize
	if int32(d.call(0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&p.custom)))) < 0 {
		return false
	}
	p.events, p.controls = pickerSink{&fileEvents, p}, pickerSink{&controlEvents, p}
	p.refs.Store(1)
	if int32(p.custom.call(5, openFolderID, uintptr(unsafe.Pointer(wide(p.translate(p.folderLabel())))))) < 0 ||
		int32(d.call(7, uintptr(unsafe.Pointer(&p.events)), uintptr(unsafe.Pointer(&p.cookie)))) < 0 {
		p.custom.call(2)
		return false
	}
	return true
}

func (p *openPicker) show() ([]string, error) {
	d := p.dialog
	hr := uint32(d.call(3, owner))
	if len(p.batch) > 0 {
		return p.batch, nil
	}
	if p.folder != "" || hr == 0x800704c7 { // user cancellation
		return nil, nil
	}
	if int32(hr) < 0 {
		return nil, fmt.Errorf("文件选择失败 %08X", hr)
	}
	return pickerPaths(d, 27) // GetResults
}

func pickerPaths(d *com, method int) ([]string, error) {
	var items *com
	if int32(d.call(method, uintptr(unsafe.Pointer(&items)))) < 0 || items == nil {
		return nil, errors.New("无法读取所选文件")
	}
	defer items.call(2)
	var count uint32
	if int32(items.call(7, uintptr(unsafe.Pointer(&count)))) < 0 || count == 0 {
		return nil, errors.New("无法读取所选文件")
	}
	paths := make([]string, 0, count)
	for i := range count {
		var item *com
		if int32(items.call(8, uintptr(i), uintptr(unsafe.Pointer(&item)))) < 0 || item == nil {
			return nil, errors.New("无法读取所选文件")
		}
		path := shellItemPath(item)
		item.call(2)
		if path == "" {
			return nil, errors.New("请选择本地文件")
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// The Shell also reports browsable ZIP files as folders. SFGAO_STREAM
// distinguishes them from a real directory without reading its contents.
func (p *openPicker) selectedFolder() string {
	var item *com
	if int32(p.dialog.call(14, uintptr(unsafe.Pointer(&item)))) < 0 || item == nil {
		return ""
	}
	defer item.call(2)
	const folder, filesystem, stream = 0x20000000, 0x40000000, 0x400000
	var attr uint32
	if int32(item.call(6, folder|filesystem|stream, uintptr(unsafe.Pointer(&attr)))) < 0 ||
		attr&(folder|filesystem|stream) != folder|filesystem {
		return ""
	}
	return shellItemPath(item)
}

// GetCurrentSelection can be empty for a mixed selection. Query only
// the count until the user explicitly accepts the selected items.
func (p *openPicker) hasSelection() bool {
	if !p.adding {
		return p.selectedFolder() != ""
	}
	var items *com
	if int32(p.dialog.call(28, uintptr(unsafe.Pointer(&items)))) < 0 || items == nil {
		return false
	}
	defer items.call(2)
	var count uint32
	return int32(items.call(7, uintptr(unsafe.Pointer(&count)))) >= 0 && count > 0
}

func pickerChanged(s *pickerSink, _ uintptr) uintptr {
	p := s.owner
	selected := p.hasSelection()
	if selected != p.selected {
		p.selected = selected
		label := p.folderLabel()
		p.custom.call(12, openFolderID, uintptr(unsafe.Pointer(wide(p.translate(label)))))
	}
	return 0
}

func pickerButton(s *pickerSink, _ uintptr, id uintptr) uintptr {
	if id != openFolderID {
		return 0
	}
	p := s.owner
	if p.adding && (p.selected || p.hasSelection()) {
		// GetSelectedItems preserves mixed file and folder selections.
		paths, err := pickerPaths(p.dialog, 28)
		if err == nil {
			p.batch = paths
			p.dialog.call(23, 0)
		}
		return 0
	}
	path := ""
	if !p.adding {
		path = p.selectedFolder()
	}
	if path == "" {
		var folder *com
		if int32(p.dialog.call(13, uintptr(unsafe.Pointer(&folder)))) >= 0 && folder != nil {
			path = shellItemPath(folder)
			folder.call(2)
		}
	}
	if path != "" {
		if p.adding {
			p.batch = []string{path}
		} else {
			p.folder = path
		}
		p.dialog.call(23, 0) // Close(S_OK)
	}
	return 0
}

// The picker owns both COM interfaces for the duration of Advise/Unadvise.
// Shared vtables avoid allocating callback thunks on each Ctrl+O.
type pickerSink struct {
	vt    *[10]uintptr
	owner *openPicker
}

func pickerQuery(s *pickerSink, iid *guid, out **pickerSink) uintptr {
	switch *iid {
	case guid{0, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}, // IUnknown
		guid{0x973510db, 0x7d7f, 0x452b, [8]byte{0x89, 0x75, 0x74, 0xa8, 0x58, 0x28, 0xd3, 0x54}}:
		*out = &s.owner.events
	case guid{0x36116642, 0xd713, 0x4b97, [8]byte{0x9b, 0x83, 0x74, 0x84, 0xa9, 0xd0, 0x04, 0x33}}:
		*out = &s.owner.controls
	default:
		*out = nil
		return 0x80004002 // E_NOINTERFACE
	}
	s.owner.refs.Add(1)
	return 0
}

var (
	pickerQI      = syscall.NewCallback(pickerQuery)
	pickerAdd     = syscall.NewCallback(func(s *pickerSink) uintptr { return uintptr(s.owner.refs.Add(1)) })
	pickerRelease = syscall.NewCallback(func(s *pickerSink) uintptr { return uintptr(s.owner.refs.Add(-1)) })
	pickerOK      = syscall.NewCallback(func(_, _ uintptr) uintptr { return 0 })
	pickerOK3     = syscall.NewCallback(func(_, _, _ uintptr) uintptr { return 0 })
	pickerOK4     = syscall.NewCallback(func(_, _, _, _ uintptr) uintptr { return 0 })
	pickerDefault = syscall.NewCallback(func(_, _, _, _ uintptr) uintptr { return 0x80004001 })
	fileEvents    = [10]uintptr{pickerQI, pickerAdd, pickerRelease, pickerOK, pickerOK3, syscall.NewCallback(pickerChanged), syscall.NewCallback(pickerChanged), pickerDefault, pickerOK, pickerDefault}
	controlEvents = [10]uintptr{pickerQI, pickerAdd, pickerRelease, pickerOK4, syscall.NewCallback(pickerButton), pickerOK4, pickerOK3}
)
