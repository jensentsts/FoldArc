//go:build !portable

package main

import (
	"context"
	"fmt"
	"image"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Retain the decoded pixels for direct painting during a thumb drag. These
// share the same bounded lifetime as the corresponding UIX icon.
type shellTile struct {
	tileImage
	bitmap *frame
}

// Only paths from a real local directory or the add-files list can be
// handed to Windows. An archive member can only request an extension icon.
func iconPath(file string) bool {
	return filepath.IsAbs(file) && !strings.HasPrefix(file, "\\")
}

func (a *app) iconKey(r row) string {
	if a.v.Draft && iconPath(r.Name) {
		return r.Name
	}
	if a.b != nil && a.b.local && a.v.Screen == "list" && iconPath(a.b.file) && r.ID >= 0 && r.ID < len(a.b.items) {
		name := a.b.items[r.ID].name
		if filepath.IsLocal(name) && filepath.Base(name) == name {
			return filepath.Join(a.b.file, name)
		}
	}
	if r.Icon == "dir" {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(r.Name))
	if len(ext) < 2 || len(ext) > 18 || strings.ContainsAny(ext, "/\\:") {
		return ""
	}
	return "type" + ext
}

// Core UI borrows blob bytes until asset_reset. Keep them pinned across
// lazy paints and replace the registry as one snapshot on the UI thread.
type desktopAssets struct {
	ui          uiCall
	pins        runtime.Pinner
	book        *book
	revision    uint64
	opener      tileImage
	icons       map[string]shellTile
	stopIcons   context.CancelFunc
	iconRequest string
	iconBook    *book
	counter     uint64
}

func (r *desktopAssets) clear() {
	r.ui("asset_reset")
	r.pins.Unpin()
}

func (r *desktopAssets) add(key string, data []byte) {
	if len(data) == 0 {
		return
	}
	p := cstr(key)
	r.pins.Pin(&data[0])
	r.ui("asset_register_blob", uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	runtime.KeepAlive(p)
}

func (r *desktopAssets) update(t *tileState) {
	r.clear()
	r.add("foldarc.png", brandPNG)
	r.add(r.opener.key, r.opener.data)
	for _, item := range r.icons {
		r.add(item.key, item.data)
	}
	for _, item := range t.items {
		r.add(item.key, item.data)
	}
	r.book, r.revision = t.book, t.next
}

// Resolve object and type icons off the UI thread. A newer viewport
// cancels the previous request before its result can affect any row.
func (r *desktopAssets) decorate(a *app, v *view) {
	if v.Screen != "list" {
		if r.stopIcons != nil {
			r.stopIcons()
			r.iconRequest = ""
		}
		return
	}
	// F5 reloads the book. The user may have replaced an executable
	// or changed a folder icon without changing its path.
	if r.iconBook != a.b {
		if v.Local && a.b != nil {
			for k := range r.icons {
				if k == a.b.file || filepath.Dir(k) == a.b.file {
					delete(r.icons, k)
				}
			}
		}
		r.iconBook = a.b
		if r.stopIcons != nil {
			r.stopIcons()
		}
		r.iconRequest = ""
	}
	wanted := map[string]bool{}
	var missing []string
	lookup := func(key string) string {
		if key == "" {
			return ""
		}
		item, ok := r.icons[key]
		if !ok && !wanted[key] {
			missing = append(missing, key)
		}
		wanted[key] = true
		return item.key
	}
	for i, row := range v.Rows {
		if row.Thumb != "" {
			continue
		}
		if key := lookup(a.iconKey(row)); key != "" {
			v.Rows = writableSlice(v.Rows, a.v.Rows)
			v.Rows[i].Thumb = key
		}
		if v.Selected == 1 && row.Mark != "" && (v.Preview.Kind == "info" || row.Icon == "dir" && v.Local) {
			v.Preview.FileIcon = v.Rows[i].Thumb
		}
	}
	if v.Local && len(v.Tree) > 0 {
		for i, n := range v.Tree {
			if n.TabID > shelfBase {
				continue
			}
			key := a.disk.nodes[n.ID]
			if iconPath(key) && (wanted[key] || len(wanted) < 320) {
				if thumb := lookup(key); thumb != "" && thumb != n.Thumb {
					v.Tree = writableSlice(v.Tree, a.v.Tree)
					v.Tree[i].Thumb = thumb
				}
			}
		}
	}
	// Deliver visible entries before resolving a long navigation tree.
	if len(missing) > 64 {
		missing = missing[:64]
	}
	req := strings.Join(missing, "\x00")
	if req == r.iconRequest {
		return
	}
	r.iconRequest = req
	if r.stopIcons != nil {
		r.stopIcons()
	}
	if len(missing) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.stopIcons = cancel
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil {
			defer windows.CoUninitialize()
		}
		batch := map[string]shellTile{}
		for _, k := range missing {
			if ctx.Err() != nil {
				return
			}
			var icon shellTile
			if filepath.IsAbs(k) {
				if strings.EqualFold(filepath.Ext(k), ".lnk") {
					// IShellItemImageFactory returns only the target. Ask for the
					// Shell's own link overlay to distinguish a shortcut.
					icon.data = shellArtwork(k, 0x8100, &icon.bitmap)
				} else {
					icon.data = objectArtwork(k, &icon.bitmap)
				}
				if len(icon.data) == 0 {
					icon.data = shellArtwork(k, 0x100, &icon.bitmap)
				}
			} else {
				icon.data = shellArtwork(k, 0x110, &icon.bitmap)
			}
			batch[k] = icon
		}
		select {
		case <-ctx.Done():
		case a.update <- func() {
			if ctx.Err() != nil {
				return
			}
			if r.icons == nil {
				r.icons = map[string]shellTile{}
			}
			if len(r.icons)+len(batch) > 384 {
				for k := range r.icons {
					if !wanted[k] {
						delete(r.icons, k)
					}
				}
			}
			for k, item := range batch {
				if len(item.data) > 0 {
					r.counter++
					item.key = fmt.Sprintf("type-%d.png", r.counter)
				}
				r.icons[k] = item
			}
			r.iconRequest = ""
			r.update(&a.tiles)
		}:
		}
	}()
}

// IShellItemImageFactory asks the Shell for the icon of the actual item,
// including customized folders and shortcuts. Never request a thumbnail
// here: the separate thumbnail worker owns file previews.
func objectArtwork(file string, pixels **frame) []byte {
	name, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return nil
	}
	iid := guid{0xbcc18b79, 0xba16, 0x442f, [8]byte{0x80, 0xc4, 0x8a, 0x59, 0xc3, 0x0c, 0x46, 0x3b}}
	var factory *com
	hr, _, _ := shell.NewProc("SHCreateItemFromParsingName").Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&factory)))
	runtime.KeepAlive(name)
	if int32(hr) < 0 || factory == nil {
		return nil
	}
	defer factory.call(2)
	const iconOnly = 4
	const side = 96
	var bitmap uintptr
	// Win64 passes SIZE by value as two consecutive 32-bit integers.
	if int32(factory.call(3, side|side<<32, iconOnly, uintptr(unsafe.Pointer(&bitmap)))) < 0 || bitmap == 0 {
		return nil
	}
	defer iconGDI.NewProc("DeleteObject").Call(bitmap)
	var b struct {
		kind, width, height, stride int32
		planes, bits                uint16
		data                        uintptr
	}
	if n, _, _ := iconGDI.NewProc("GetObjectW").Call(bitmap, unsafe.Sizeof(b), uintptr(unsafe.Pointer(&b))); n == 0 || b.width <= 0 || b.height <= 0 || b.width > 256 || b.height > 256 {
		return nil
	}
	dc, _, _ := iconGDI.NewProc("CreateCompatibleDC").Call(0)
	if dc == 0 {
		return nil
	}
	defer iconGDI.NewProc("DeleteDC").Call(dc)
	hdr := struct {
		length       uint32
		w, h         int32
		planes, bits uint16
		rest         [7]uint32
	}{length: 40, w: b.width, h: -b.height, planes: 1, bits: 32}
	rgba := image.NewRGBA(image.Rect(0, 0, int(b.width), int(b.height)))
	rows, _, _ := iconGDI.NewProc("GetDIBits").Call(dc, bitmap, 0, uintptr(b.height), uintptr(unsafe.Pointer(&rgba.Pix[0])), uintptr(unsafe.Pointer(&hdr)), 0)
	if int32(rows) != b.height {
		return nil
	}
	var alpha byte
	for i := 0; i < len(rgba.Pix); i += 4 {
		rgba.Pix[i], rgba.Pix[i+2] = rgba.Pix[i+2], rgba.Pix[i]
		alpha |= rgba.Pix[i+3]
	}
	if alpha == 0 {
		return nil
	}
	// The system sometimes centers a legacy 32px resource on a much
	// larger transparent canvas. Discard that padding, keeping shadows.
	left, top, right, bottom := int(b.width), int(b.height), 0, 0
	for y := 0; y < int(b.height); y++ {
		for x := 0; x < int(b.width); x++ {
			if rgba.Pix[y*rgba.Stride+4*x+3] > 96 {
				left, top = min(left, x), min(top, y)
				right, bottom = max(right, x+1), max(bottom, y+1)
			}
		}
	}
	if right > left && bottom > top && max(right-left, bottom-top)*4 < int(b.width)*3 {
		art := image.Rect(left-1, top-1, right+1, bottom+1).Intersect(rgba.Rect)
		rgba = rgba.SubImage(art).(*image.RGBA)
	}
	return encodeIcon(rgba, pixels)
}
