package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var memoryStatusEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

func systemPressure(previous cachePressure) cachePressure {
	var s struct {
		length, load                                                           uint32
		physical, available, commit, remaining, virtual, freeVirtual, extended uint64
	}
	s.length = uint32(unsafe.Sizeof(s))
	if ok, _, _ := memoryStatusEx.Call(uintptr(unsafe.Pointer(&s))); ok == 0 {
		return previous
	}
	level := pressureFor(s.physical, s.available, previous)
	// A small page file or a job object can exhaust commit first.
	return max(level, pressureFor(s.commit, s.remaining, previous))
}
