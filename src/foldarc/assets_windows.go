//go:build !portable

package main

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Retain the 32px pixels for direct painting during a thumb drag. These
// share the same bounded lifetime as the corresponding UIX icon.
type shellTile struct {
	tileImage
	bitmap *frame
}

func (a *app) iconKey(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if len(ext) < 2 || len(ext) > 18 || strings.ContainsAny(ext, "/\\:") {
		return ""
	}
	if a.v.Local && ext == ".exe" && a.b != nil && !strings.HasPrefix(a.b.file, "\\") {
		return filepath.Join(a.b.file, name)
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

// Resolve type icons off the UI thread. Only local applications use their
// own file path. Never pass archive member names as shell paths.
func (r *desktopAssets) decorate(a *app, v *view) {
	if v.Screen != "list" && v.Screen != "create" {
		if r.stopIcons != nil {
			r.stopIcons()
			r.iconRequest = ""
		}
		return
	}
	v.Rows = append([]row{}, v.Rows...)
	wanted := map[string]bool{}
	var missing []string
	for i, row := range v.Rows {
		if row.Icon == "dir" || row.Thumb != "" {
			continue
		}
		key := a.iconKey(row.Name)
		if key == "" {
			continue
		}
		if item, ok := r.icons[key]; ok {
			v.Rows[i].Thumb = item.key
			if v.Selected == 1 && row.Mark != "" && v.Preview.Kind == "info" {
				v.Preview.FileIcon = item.key
			}
		} else if !wanted[key] {
			missing = append(missing, key)
		}
		wanted[key] = true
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
			flags := uintptr(0x110)
			if filepath.IsAbs(k) {
				flags = 0x100
			}
			var icon shellTile
			icon.data = shellArtwork(k, flags, &icon.bitmap)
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
			if len(r.icons)+len(batch) > 256 {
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
