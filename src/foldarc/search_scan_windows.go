package main

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func skipSearchLink(info os.FileInfo) bool {
	if info.Mode()&os.ModeSymlink != 0 {
		return true
	}
	attrs, ok := info.Sys().(*syscall.Win32FileAttributeData)
	// Do not cross junctions or hydrate cloud placeholders on a keystroke.
	const remote = syscall.FILE_ATTRIBUTE_REPARSE_POINT | 0x1000 | 0x00040000 | 0x00400000
	return ok && attrs.FileAttributes&remote != 0
}

// Query only the storage property, with zero access to volume contents.
// Never queue parallel reads on unknown, removable or seek-bound media.
func searchWorkers(roots []string, deep bool, plan *searchPlan) int {
	if !deep || len(roots) == 0 || len(plan.content) != 0 {
		return 1
	}
	for _, path := range roots {
		if len(path) < 3 || (path[0]|32) < 'a' || (path[0]|32) > 'z' || path[1] != ':' || path[2] != '\\' {
			return 1
		}
		root, _ := windows.UTF16PtrFromString(path[:3])
		if windows.GetDriveType(root) != windows.DRIVE_FIXED {
			return 1
		}
		vol, _ := windows.UTF16PtrFromString("\\\\.\\" + path[:2])
		h, err := windows.CreateFile(vol, 0, 7, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			return 1
		}
		query := [3]uint32{7} // StorageDeviceSeekPenaltyProperty, PropertyStandardQuery
		var out [12]byte
		var n uint32
		err = windows.DeviceIoControl(h, 0x2d1400, (*byte)(unsafe.Pointer(&query)), 12, &out[0], 12, &n, nil)
		windows.CloseHandle(h)
		if err != nil || n < 9 || out[8] != 0 {
			return 1
		}
	}
	return min(2, max(1, runtime.GOMAXPROCS(0)/2))
}

var searchPriority = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadPriority")

// The Windows background mode also lowers I/O priority. Never let that
// state escape to an unrelated goroutine on a reused runtime thread.
func beginSearchThread() func() {
	runtime.LockOSThread()
	thread := uintptr(windows.CurrentThread())
	ok, _, _ := searchPriority.Call(thread, 0x10000) // THREAD_MODE_BACKGROUND_BEGIN
	return func() {
		if ok != 0 {
			searchPriority.Call(thread, 0x20000)
		}
		runtime.UnlockOSThread()
	}
}
