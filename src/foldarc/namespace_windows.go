//go:build !portable

package main

import (
	"fmt"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var registeredIcon = func(string) uintptr { return 0 }

func bindLocations(lib *syscall.DLL) {
	list, e1 := lib.FindProc("ui_foldarc_locations")
	icon, e2 := lib.FindProc("ui_foldarc_location_icon")
	resolve, e3 := lib.FindProc("ui_foldarc_resolve")
	if e1 != nil || e2 != nil || e3 != nil {
		return
	}
	if browse, err := lib.FindProc("ui_foldarc_browse"); err == nil {
		openLocation = func(path string) error {
			hr, _, _ := browse.Call(owner, uintptr(unsafe.Pointer(wide(path))))
			switch uint32(hr) {
			case 0:
				return nil
			case 1:
				return launch(path)
			}
			return fmt.Errorf("无法访问该位置，请检查连接和设备授权 (0x%08X)", uint32(hr))
		}
	}
	registeredLocations = func() []locationTile {
		buf := make([]uint16, 4096)
		for retry := 0; retry < 3; retry++ {
			n, _, _ := list.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
			if n > 1<<22 {
				return nil
			}
			if n > uintptr(len(buf)) {
				buf = make([]uint16, n)
				continue
			}
			raw := strings.Split(string(utf16.Decode(buf[:n])), "\x00")
			var entries []locationTile
			for len(raw) >= 3 {
				device := raw[2] == "device"
				kind := "系统入口"
				if device {
					kind = "便携设备"
				}
				entries = append(entries, locationTile{Name: raw[1], Title: raw[0], kind: kind, Virtual: true, Device: device})
				raw = raw[3:]
			}
			return entries
		}
		return nil
	}
	registeredIcon = func(s string) uintptr {
		id, _, _ := icon.Call(uintptr(unsafe.Pointer(wide(s))))
		return id
	}
	resolveShellAddress = func(s string) (int, string) {
		buf := make([]uint16, 32768)
		kind, _, _ := resolve.Call(uintptr(unsafe.Pointer(wide(s))), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		return int(kind), syscall.UTF16ToString(buf)
	}
}
