//go:build !portable

package main

import (
	"fmt"
	"math"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

type uiColor struct{ a, r, g, b byte }

// Ask UISettings for the user's accent and neighboring tones. The Windows
// Runtime is initialized and balanced on this thread only. Do not write the
// user's personalization settings, or query them on every frame.
func systemAccent() string {
	const fallback = "#2864d1"
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	rt := windows.NewLazySystemDLL("combase.dll")
	hr, _, _ := rt.NewProc("RoInitialize").Call(0) // RO_INIT_SINGLETHREADED
	if int32(hr) < 0 {
		return fallback
	}
	defer rt.NewProc("RoUninitialize").Call()
	name, _ := windows.UTF16FromString("Windows.UI.ViewManagement.UISettings")
	var class uintptr
	hr, _, _ = rt.NewProc("WindowsCreateString").Call(uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)-1), uintptr(unsafe.Pointer(&class)))
	if int32(hr) < 0 {
		return fallback
	}
	defer rt.NewProc("WindowsDeleteString").Call(class)
	var instance, settings *com
	hr, _, _ = rt.NewProc("RoActivateInstance").Call(class, uintptr(unsafe.Pointer(&instance)))
	if int32(hr) < 0 || instance == nil {
		return fallback
	}
	defer instance.call(2)
	// IUISettings3 extends IInspectable. Its first method is GetColorValue.
	iid := guid{0x03021be4, 0x5254, 0x4781, [8]byte{0x81, 0x94, 0x51, 0x68, 0xf7, 0xd0, 0x6d, 0x7b}}
	if int32(instance.call(0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&settings)))) < 0 || settings == nil {
		return fallback
	}
	defer settings.call(2)
	for _, tone := range []uintptr{5, 4, 3, 2, 6, 7, 8} { // Accent, Dark1..3, Light1..3
		var color uiColor
		if int32(settings.call(6, tone, uintptr(unsafe.Pointer(&color)))) >= 0 && color.usable() {
			return fmt.Sprintf("#%02x%02x%02x", color.r, color.g, color.b)
		}
	}
	return fallback
}

// Keep a white foreground on filled controls and avoid near-black buttons
// disappearing into the dark toolbar. Prefer the nearest OS-provided tone.
func (c uiColor) usable() bool {
	if c.a == 0 {
		return false
	}
	linear := func(v byte) float64 {
		s := float64(v) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	y := 0.2126*linear(c.r) + 0.7152*linear(c.g) + 0.0722*linear(c.b)
	return y >= 0.065 && y <= 0.183
}
