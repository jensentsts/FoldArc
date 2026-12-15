//go:build !portable

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

// An uninstalled suite may leave a dangling file association while a
// working Office previewer remains registered on this machine.
func installedProvider(ext string) string {
	registered := func(id string) bool {
		if len(id) != 38 || id[0] != '{' || id[37] != '}' {
			return false
		}
		k, err := registry.OpenKey(registry.CLASSES_ROOT, "CLSID\\"+id, registry.QUERY_VALUE)
		if err != nil {
			return false
		}
		k.Close()
		return true
	}
	id := shellExtension(ext, previewIID)
	if registered(id) {
		return id
	}
	switch {
	case oneOf(ext, "doc docx dot dotx rtf"):
		id = "{84F66100-FF7C-4fb4-B0C0-02CD7FB668FE}"
	case oneOf(ext, "xlsx xls xlt xltx"):
		id = "{00020827-0000-0000-C000-000000000046}"
	case oneOf(ext, "ppt pptx pps ppsx pot potx"):
		id = "{65235197-874B-4A07-BDC5-E65EA825B718}"
	case oneOf(ext, "vsd vsdx"):
		id = "{21E17C2F-AD3A-4b89-841F-09CFE02D16B7}"
	default:
		return ""
	}
	if !registered(id) {
		return ""
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, previewList, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	if _, _, err = k.GetStringValue(id); err != nil {
		return ""
	}
	return id
}

// Never pass a virtual archive path to the shell. A handler can use a
// local file, but must accept a read-only stream for a member of a book.
func previewProvider(b *book, e entry, ext string) (string, string) {
	if !previewExtension(ext) || e.size <= 0 || e.size > 32<<20 {
		return "", ""
	}
	id := installedProvider(ext)
	if id == "" || strings.EqualFold(id, zipClass) {
		return "", ""
	}
	p := b.file
	if b.local {
		var err error
		p, err = b.localPath(e.name)
		if err != nil {
			return "", ""
		}
	}
	if !filepath.IsAbs(p) || strings.HasPrefix(p, "\\") {
		return "", ""
	}
	if _, err := os.Stat(p + ":Zone.Identifier"); !os.IsNotExist(err) {
		return "", ""
	}
	if !b.local {
		p = ""
	}
	return id, p
}

var providerSlot = make(chan struct{}, 2)
var previewToken = wide("FoldArc.Preview")
var readyToken = wide("FoldArc.Ready")

type previewWindow struct {
	proc           *syscall.Proc
	serial, token  uintptr
	child          uintptr
	rect           bounds
	ready, visible bool
	finished       chan struct{}
	deadline       time.Time
}

func (h *previewWindow) stop(set func(string, any)) {
	if h.child == 0 {
		return
	}
	user.NewProc("RemovePropW").Call(h.child, uintptr(unsafe.Pointer(previewToken)))
	user.NewProc("ShowWindow").Call(h.child, 0)
	user.NewProc("DestroyWindow").Call(h.child)
	h.child = 0
	h.visible = false
	h.rect = bounds{}
	if h.ready {
		set("usingHandler", false)
		h.ready = false
	}
}

func (h *previewWindow) position(r bounds) {
	if h.rect == r {
		return
	}
	dpi, _, _ := user.NewProc("GetDpiForWindow").Call(owner)
	px := func(d float32) uintptr { return uintptr(max(0, d)*float32(max(96, dpi))/96 + .5) }
	user.NewProc("MoveWindow").Call(h.child, px(r.l), px(r.t), px(r.r-r.l), px(r.b-r.t), 1)
	h.rect = r
}

func (h *previewWindow) start(d *previewData, r bounds, dark bool) {
	select {
	case providerSlot <- struct{}{}:
	default:
		return
	}
	class := wide("STATIC")
	child, _, _ := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0, 0x46000000, 0, 0, 1, 1, owner, 0, 0, 0)
	runtime.KeepAlive(class)
	if child == 0 {
		<-providerSlot
		return
	}
	h.child = child
	h.position(r)
	h.token++
	token, proc, done := h.token, h.proc, make(chan struct{})
	h.finished = done
	h.deadline = time.Now().Add(5 * time.Second)
	user.NewProc("SetPropW").Call(child, uintptr(unsafe.Pointer(previewToken)), token)
	go func() {
		defer func() { <-providerSlot; close(done) }()
		cls := wide(d.provider)
		var file *uint16
		if d.localFile != "" {
			file = wide(d.localFile)
		}
		var night uintptr
		if dark {
			night = 1
		}
		proc.Call(child, token, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(file)),
			uintptr(unsafe.Pointer(unsafe.SliceData(d.input))), uintptr(len(d.input)), night)
		runtime.KeepAlive(cls)
		runtime.KeepAlive(file)
		runtime.KeepAlive(d)
	}()
}

func (h *previewWindow) sync(m *listMouse, disabled, dark bool) {
	a := m.a
	if uintptr(a.peek.serial) != h.serial {
		h.stop(m.setField)
		h.serial = 0
	}
	d := a.peek.data
	if disabled || a.previewHidden() || !a.v.listing() || d == nil || d.provider == "" || d.Pages > 1 || h.proc == nil {
		h.stop(m.setField)
		h.serial = 0
		return
	}
	target := "previewScroll"
	if d.Kind == "image" {
		target = "peekCanvas"
	}
	r := m.rect(m.find(target))
	if r.r-r.l < 32 || r.b-r.t < 32 {
		h.stop(m.setField)
		h.serial = 0
		return
	}
	if h.serial == 0 {
		h.serial = uintptr(a.peek.serial)
		h.start(d, r, dark)
	}
	if h.child == 0 {
		return
	}
	select {
	case <-h.finished:
		h.stop(m.setField)
		return
	default:
	}
	if !h.ready {
		marker, _, _ := user.NewProc("GetPropW").Call(h.child, uintptr(unsafe.Pointer(readyToken)))
		if marker != h.token {
			if time.Now().After(h.deadline) {
				h.stop(m.setField)
			}
			return
		}
		h.ready = true
		m.setField("usingHandler", true)
	}
	h.position(r)
	if show := !m.picker.open && !m.volumeOpen; show != h.visible {
		h.visible = show
		var cmd uintptr
		if show {
			cmd = 4
		}
		user.NewProc("ShowWindow").Call(h.child, cmd)
	}
}
