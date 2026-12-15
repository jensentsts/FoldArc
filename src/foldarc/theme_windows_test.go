//go:build !portable

package main

import (
	"runtime"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestWin11FramelessCorners(t *testing.T) {
	if windows.RtlGetVersion().BuildNumber < 22000 {
		t.Skip("DWM corner preferences require Windows 11")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Match the prepared Core UI window. Keep the HWND hidden throughout.
	const (
		popup             = 0x80000000
		caption           = 0x00c00000
		resizeAndControls = 0x000f0000 // thick frame, system menu, minimize and maximize
	)
	hwnd, _, err := user.NewProc("CreateWindowExW").Call(
		0, uintptr(unsafe.Pointer(wide("STATIC"))), 0, popup|resizeAndControls,
		0, 0, 880, 560, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer user.NewProc("DestroyWindow").Call(hwnd)
	var show string
	showMainWindow(func(name string, _ ...uintptr) uintptr {
		show = name
		return 0
	}, 0, hwnd, true)
	style, _, _ := user.NewProc("GetWindowLongW").Call(hwnd, ^uintptr(15))
	if show != "window_show_immediate" || style&popup != 0 || style&caption == caption || style&resizeAndControls != resizeAndControls {
		t.Fatalf("unexpected frame before %s: %#x", show, style)
	}
	var preference int32
	hr, _, _ := syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmGetWindowAttribute").Call(
		hwnd, 33, uintptr(unsafe.Pointer(&preference)), unsafe.Sizeof(preference))
	if hr != 0 || preference != 2 {
		t.Fatalf("expected DWMWCP_ROUND, got %d (HRESULT %#x)", preference, hr)
	}
}
