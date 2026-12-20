//go:build !portable

package main

import (
	"context"
	"fmt"
	"image"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Retain the decoded pixels for direct painting during a thumb drag. These
// share the same bounded lifetime as the corresponding UIX icon.
type shellTile struct {
	tileImage
	bitmap  *frame
	refresh bool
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
			if ref := a.b.reference(name); ref != nil {
				return ""
			}
			return filepath.Join(a.b.file, name)
		}
	}
	if r.Icon == "dir" {
		return ""
	}
	return fileTypeKey(r.Name)
}

func fileTypeKey(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if len(ext) < 2 || len(ext) > 18 || strings.ContainsAny(ext, "/\\:") {
		return ""
	}
	return "type" + ext
}

// Reuse the Shell's native art for a file class while waiting for per-item
// overlays and custom icons. Never use another item's executable or link.
const folderClass = "shell:folder"

// Reserve only this small fixed set across viewport evictions. Arbitrary
// file extensions, including ones from archives, use the regular cache.
var warmClasses = []string{"type.txt", "type.zip", "type.png", "type.jpg", "type.pdf", "type.md", "type.docx", "type.xlsx", "type.pptx", "type.csv", "type.ini", "type.json", "type.log"}

func (r *desktopAssets) classIcon(name string, folder bool) shellTile {
	if folder {
		return r.icons[folderClass]
	}
	return r.icons[fileTypeKey(name)]
}

func (r *desktopAssets) nativeSlot(key, name string, folder bool) string {
	if key == iconPending {
		if tile := r.classIcon(name, folder); tile.key != "" {
			return tile.key
		}
	}
	return key
}

func (r *desktopAssets) rowBitmap(a *app, row row) *frame {
	if actual := r.icons[a.iconKey(row)].bitmap; actual != nil {
		return actual
	}
	return r.classIcon(row.Name, row.Icon == "dir").bitmap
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
	iconDue     time.Time
	iconDelayed bool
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
	r.add(iconPending, pendingPixels)
	r.add(r.opener.key, r.opener.data)
	for _, item := range r.icons {
		r.add(item.key, item.data)
	}
	for _, item := range t.items {
		r.add(item.key, item.data)
	}
	r.book, r.revision = t.book, t.next
}

// The image slot has exactly the same layout while its artwork is pending.
// A failed Shell lookup still uses the normal type glyph. Keep the same
// fallback if an icon provider is unresponsive, without blocking painting.
const iconPending = "type-pending.png"
const iconGrace = 360 * time.Millisecond

var pendingPixels = encodeIcon(image.NewRGBA(image.Rect(0, 0, 1, 1)), nil)
var iconProviders = make(workerSlots, 2)

func (r *desktopAssets) iconTimeout(now time.Time) bool {
	if r.iconDue.IsZero() || now.Before(r.iconDue) {
		return false
	}
	r.iconDue = time.Time{}
	r.iconDelayed = true
	return true
}

func (r *desktopAssets) clearIconWait() {
	r.iconDelayed = false
	r.iconDue = time.Time{}
}

// Both warmup and viewport requests run on bounded, cancellable STAs.
// Return the first ready group promptly even if the tree has hundreds of rows.
func shellBatch(ctx context.Context, keys []string, slice time.Duration) map[string]shellTile {
	if !iconProviders.acquire(ctx) {
		return nil
	}
	defer iconProviders.release()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil {
		defer windows.CoUninitialize()
	}
	start := time.Now()
	batch := make(map[string]shellTile, len(keys))
	for _, key := range keys {
		if ctx.Err() != nil {
			return nil
		}
		batch[key] = loadShellIcon(key)
		if slice > 0 && time.Since(start) >= slice {
			break
		}
	}
	return batch
}

func (r *desktopAssets) storeIcons(batch map[string]shellTile, wanted map[string]bool) {
	if r.icons == nil {
		r.icons = map[string]shellTile{}
	}
	if wanted != nil && len(r.icons)+len(batch) > 384 {
		for k := range r.icons {
			if !wanted[k] && k != folderClass && !slices.Contains(warmClasses, k) {
				delete(r.icons, k)
			}
		}
	}
	for k, item := range batch {
		old, exists := r.icons[k]
		if wanted == nil && (exists || len(r.icons) >= 384) {
			continue
		}
		if len(item.data) > 0 {
			r.counter++
			item.key = fmt.Sprintf("type-%d.png", r.counter)
		} else if old.key != "" {
			item = old
			item.refresh = false
		}
		r.icons[k] = item
	}
}

// Start common navigation artwork while the window is being constructed.
// A warmup never overwrites a newer response for a particular item.
func (r *desktopAssets) warmIcons(a *app) context.CancelFunc {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		keys := append([]string{systemRoot().address, folderClass}, diskRoots()...)
		keys = append(keys, warmClasses...)
		for _, s := range folderShortcuts() {
			if s.dir == recyclePath || iconPath(s.dir) {
				keys = append(keys, s.dir)
			}
		}
		for len(keys) > 0 && ctx.Err() == nil {
			batch := shellBatch(ctx, keys, 24*time.Millisecond)
			if len(batch) == 0 {
				return
			}
			keys = keys[len(batch):]
			a.deliver(ctx, func() {
				r.storeIcons(batch, nil)
				r.update(&a.tiles)
			})
		}
	}()
	return cancel
}

// Resolve object and type icons off the UI thread. A newer viewport
// cancels the previous request before its result can affect any row.
func (r *desktopAssets) decorate(a *app, v *view) { r.decoratePanes(a, v, nil) }

func (r *desktopAssets) decoratePanes(a *app, v *view, panes *paneView) {
	if v.Screen != "list" {
		r.clearIconWait()
		if r.stopIcons != nil {
			r.stopIcons()
			r.stopIcons = nil
			r.iconRequest = ""
		}
		if r.iconBook != a.b {
			r.iconBook = nil
		}
		return
	}
	// F5 reloads the book. The user may have replaced an executable
	// or changed a folder icon without changing its path.
	if r.iconBook != a.b {
		r.clearIconWait()
		if v.Local && a.b != nil {
			// Revalidate in place. Back, F5 and directory notifications must
			// not tear down artwork already displayed for the same path.
			for k, item := range r.icons {
				if (iconPath(k) && (k == a.b.file || filepath.Dir(k) == a.b.file)) ||
					v.Collection && isDriveRoot(k) && r.iconBook != nil && r.iconBook.file == systemRoot().address {
					item.refresh = true
					r.icons[k] = item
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
		if (!ok || item.refresh) && !wanted[key] {
			missing = append(missing, key)
		}
		wanted[key] = true
		if !ok && !r.iconDelayed {
			if r.iconDue.IsZero() {
				r.iconDue = time.Now().Add(iconGrace)
			}
			return iconPending
		}
		return item.key
	}
	r.decorateLocations(a, v, lookup, wanted)
	if panes != nil && panes.Split {
		for i, d := range panes.PeerView.Locations {
			if !d.Device {
				panes.PeerView.Locations[i].Thumb = lookup(d.Name)
			}
		}
		for i := range panes.PeerRows {
			row := &panes.PeerRows[i]
			if !filepath.IsLocal(row.Name) || filepath.Base(row.Name) != row.Name {
				continue
			}
			key := filepath.Join(panes.PeerTitle, row.Name)
			if iconPath(key) {
				row.Thumb = r.nativeSlot(lookup(key), row.Name, row.Dir)
			}
		}
	}
	// Deliver visible entries before resolving a long navigation tree.
	if len(missing) > 64 {
		missing = missing[:64]
	}
	if len(missing) == 0 {
		r.clearIconWait()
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
		batch := shellBatch(ctx, missing, 24*time.Millisecond)
		if ctx.Err() != nil {
			return
		}
		a.deliver(ctx, func() {
			r.storeIcons(batch, wanted)
			r.iconRequest = ""
			r.update(&a.tiles)
		})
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
