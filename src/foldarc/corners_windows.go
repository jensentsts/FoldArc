package main

import (
	"syscall"
	"unsafe"
)

// Use the normal desktop frame policy for the whole session. Maximizing
// a single window must not restyle the controls or change their geometry.
func systemRoundedCorners() bool {
	if !modernSupported() {
		return false
	}
	var enabled int32
	hr, _, _ := syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmIsCompositionEnabled").Call(uintptr(unsafe.Pointer(&enabled)))
	return hr == 0 && enabled != 0
}
