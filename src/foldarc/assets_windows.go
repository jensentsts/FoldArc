//go:build !portable

package main

import (
	"runtime"
	"unsafe"
)

// Core UI borrows blob bytes until asset_reset. Keep them pinned across
// lazy paints and replace the registry as one snapshot on the UI thread.
type desktopAssets struct {
	ui       uiCall
	pins     runtime.Pinner
	book     *book
	revision uint64
	opener   tileImage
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
	for _, item := range t.items {
		r.add(item.key, item.data)
	}
	r.book, r.revision = t.book, t.next
}
