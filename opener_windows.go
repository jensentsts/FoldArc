package main

import (
	"bytes"
	"golang.org/x/sys/windows"
	"image"
	"image/png"
	"path/filepath"
	"strings"
	"unsafe"
)

var (
	assocQuery = windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocQueryStringW")
	fileInfo   = windows.NewLazySystemDLL("shell32.dll").NewProc("SHGetFileInfoW")
	iconUser   = windows.NewLazySystemDLL("user32.dll")
	iconGDI    = windows.NewLazySystemDLL("gdi32.dll")
)

func associationInfo(ext string, field uintptr) string {
	key, err := windows.UTF16PtrFromString(ext)
	if err != nil {
		return ""
	}
	var buf [2048]uint16
	n := uint32(len(buf))
	hr, _, _ := assocQuery.Call(0, field, uintptr(unsafe.Pointer(key)), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	if hr != 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:])
}

// Ask the shell for the registered application's icon. For packaged apps the
// executable may be a generic host, so request the shell icon for the type.
func applicationFor(ext, override string) application {
	exe := override
	app := application{}
	if exe == "" {
		app.Name = associationInfo(ext, 4) // ASSOCSTR_FRIENDLYAPPNAME
		exe = associationInfo(ext, 2)      // ASSOCSTR_EXECUTABLE
	}
	switch strings.ToLower(filepath.Base(exe)) {
	case "applicationframehost.exe", "openwith.exe", "rundll32.exe", "launchwinapp.exe", "explorer.exe":
		exe = ""
	}
	if exe != "" && filepath.IsAbs(exe) && !strings.HasPrefix(exe, "\\\\") {
		if app.Name == "" {
			app.Name = strings.TrimSuffix(filepath.Base(exe), filepath.Ext(exe))
		}
		app.Icon = shellPNG(exe, 0x100)
	}
	if app.Name != "" && len(app.Icon) == 0 {
		app.Icon = shellPNG("file"+ext, 0x110)
	}
	return app
}

func shellPNG(name string, flags uintptr) []byte {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil
	}
	var info struct {
		icon    uintptr
		index   int32
		attrs   uint32
		display [260]uint16
		kind    [80]uint16
	}
	ok, _, _ := fileInfo.Call(uintptr(unsafe.Pointer(p)), 0x80, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), flags)
	if ok == 0 || info.icon == 0 {
		return nil
	}
	defer iconUser.NewProc("DestroyIcon").Call(info.icon)
	dc, _, _ := iconGDI.NewProc("CreateCompatibleDC").Call(0)
	if dc == 0 {
		return nil
	}
	defer iconGDI.NewProc("DeleteDC").Call(dc)
	const side = 32
	hdr := struct {
		length       uint32
		w, h         int32
		planes, bits uint16
		rest         [7]uint32
	}{length: 40, w: side, h: -side, planes: 1, bits: 32}
	var data unsafe.Pointer
	bmp, _, _ := iconGDI.NewProc("CreateDIBSection").Call(dc, uintptr(unsafe.Pointer(&hdr)), 0, uintptr(unsafe.Pointer(&data)), 0, 0)
	if bmp == 0 {
		return nil
	}
	defer iconGDI.NewProc("DeleteObject").Call(bmp)
	sel := iconGDI.NewProc("SelectObject")
	old, _, _ := sel.Call(dc, bmp)
	defer sel.Call(dc, old)
	if data == nil {
		return nil
	}
	ptr := unsafe.Slice((*byte)(data), side*side*4)
	clear(ptr)
	ok, _, _ = iconUser.NewProc("DrawIconEx").Call(dc, 0, 0, info.icon, side, side, 0, 0, 3)
	if ok == 0 {
		return nil
	}
	iconGDI.NewProc("GdiFlush").Call()
	rgba := image.NewRGBA(image.Rect(0, 0, side, side))
	alpha := byte(0)
	for i := 0; i < len(ptr); i += 4 {
		rgba.Pix[i], rgba.Pix[i+1], rgba.Pix[i+2], rgba.Pix[i+3] = ptr[i+2], ptr[i+1], ptr[i], ptr[i+3]
		alpha |= ptr[i+3]
	}
	if alpha == 0 {
		for i := 0; i < len(ptr); i += 4 {
			if ptr[i]|ptr[i+1]|ptr[i+2] != 0 {
				rgba.Pix[i+3] = 255
			}
		}
	}
	var buf bytes.Buffer
	if png.Encode(&buf, rgba) != nil {
		return nil
	}
	return buf.Bytes()
}
