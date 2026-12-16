//go:build !portable

package main

import (
	"path/filepath"
	"runtime"
	"strconv"
	"unsafe"
)

// Keep the filename and count attached to IDataObject after SHDoDragDrop
// takes over. Construct the small DIB once; no file/icon lookups while moving.
func attachDragImage(data *com, paths []string, card *dragCard) bool {
	if len(paths) == 0 {
		return false
	}
	helper := dragHelper(guid{0xde5bf786, 0x477a, 0x11d2, [8]byte{0x83, 0x9d, 0, 0xc0, 0x4f, 0xd9, 0x18, 0xd0}})
	if helper == nil {
		return false
	}
	defer helper.call(2)
	const w, h = 232, 56
	dc, _, _ := iconGDI.NewProc("CreateCompatibleDC").Call(0)
	if dc == 0 {
		return false
	}
	defer iconGDI.NewProc("DeleteDC").Call(dc)
	hdr := struct {
		length       uint32
		w, h         int32
		planes, bits uint16
		rest         [7]uint32
	}{length: 40, w: w, h: -h, planes: 1, bits: 32}
	var bits unsafe.Pointer
	bmp, _, _ := iconGDI.NewProc("CreateDIBSection").Call(dc, uintptr(unsafe.Pointer(&hdr)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 {
		return false
	}
	transferred := false
	defer func() {
		if !transferred {
			iconGDI.NewProc("DeleteObject").Call(bmp)
		}
	}()
	if bits == nil {
		return false
	}
	selectObj := iconGDI.NewProc("SelectObject")
	old, _, _ := selectObj.Call(dc, bmp)
	pix := unsafe.Slice((*uint32)(bits), w*h)
	clear(pix)
	rect := func(l, t, r, b int, color uint32) {
		for y := t; y < b; y++ {
			for x := l; x < r; x++ {
				pix[y*w+x] = color
			}
		}
	}
	if len(paths) > 1 {
		rect(9, 9, 231, 55, 0xff95b5de)
	}
	bg, fg := uint32(0xfff4f8ff), uintptr(0x452a1b)
	name := filepath.Base(paths[0])
	if card != nil {
		if card.dark {
			bg, fg = 0xff292c32, 0xfff7f4
		}
		if card.name != nil {
			name = readWide(card.name)
		}
	}
	rect(2, 2, 224, 48, 0xff4a93df)
	rect(3, 3, 223, 47, bg)
	if card != nil && card.picture != nil && card.picture.w > 0 && card.picture.h > 0 &&
		card.picture.w <= len(card.picture.pixels)/4/card.picture.h {
		f := card.picture
		size := max(f.w, f.h)
		iw, ih := max(1, 24*f.w/size), max(1, 24*f.h/size)
		for y := 0; y < ih; y++ {
			for x := 0; x < iw; x++ {
				i := 4 * ((y*f.h/ih)*f.w + (x * f.w / iw))
				p := f.pixels[i : i+4]
				a := uint32(255 - p[3])
				color := uint32(0xff000000)
				for c := 0; c < 3; c++ {
					shift := 8 * c
					value := uint32(p[c]) + ((bg>>shift)&255)*a/255
					color |= min(255, value) << shift
				}
				pix[(25-ih/2+y)*w+22-iw/2+x] = color
			}
		}
	} else if card != nil && card.icon == "dir" {
		rect(11, 16, 21, 20, 0xffe89b22)
		rect(11, 19, 33, 34, 0xffffc14a)
	} else {
		rect(13, 15, 29, 35, 0xff2164cc)
		rect(16, 20, 26, 22, 0xffffffff)
		rect(16, 25, 23, 27, 0xffffffff)
	}
	right := int32(212)
	if len(paths) > 1 {
		right = 160
		rect(165, 13, 215, 37, 0xff2164cc)
	}
	font, _, _ := iconGDI.NewProc("CreateFontW").Call(15, 0, 0, 0, 500, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(wide("Segoe UI"))))
	if font != 0 {
		prev, _, _ := selectObj.Call(dc, font)
		defer func() { selectObj.Call(dc, prev); iconGDI.NewProc("DeleteObject").Call(font) }()
	}
	iconGDI.NewProc("SetBkMode").Call(dc, 1)
	text := func(value string, l, r int32, color, align uintptr) {
		iconGDI.NewProc("SetTextColor").Call(dc, color)
		bounds := [4]int32{l, 3, r, 47}
		p := wide(value)
		user.NewProc("DrawTextW").Call(dc, uintptr(unsafe.Pointer(p)), ^uintptr(0), uintptr(unsafe.Pointer(&bounds[0])), 0x800|0x20|0x4|0x8000|align)
		runtime.KeepAlive(p)
	}
	text(name, 40, right, fg, 0)
	if len(paths) > 1 {
		text(strconv.Itoa(len(paths)), 165, 215, 0xffffff, 1)
	}
	iconGDI.NewProc("GdiFlush").Call()
	selectObj.Call(dc, old)
	for y := 2; y < 48; y++ {
		for x := 2; x < 224; x++ {
			pix[y*w+x] |= 0xff000000
		}
	}
	img := struct {
		w, h, x, y int32
		bitmap     uintptr
		key        uint32
	}{w, h, 0, 0, bmp, 0xffffffff}
	transferred = helper.call(3, uintptr(unsafe.Pointer(&img)), uintptr(unsafe.Pointer(data))) == 0
	runtime.KeepAlive(&img)
	return transferred
}
