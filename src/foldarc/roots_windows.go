package main

import (
	"math"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Ask the shell for redirected folders, including profiles using OneDrive.
func openRecycleBin() error { return launch(recyclePath) }

func folderShortcuts() []shortcut {
	var items []shortcut
	for _, s := range []struct {
		id          *windows.KNOWNFOLDERID
		label, icon string
	}{
		{windows.FOLDERID_Profile, "主目录", "home"},
		{windows.FOLDERID_Desktop, "桌面", "display"},
		{windows.FOLDERID_Downloads, "下载", "download"},
		{windows.FOLDERID_Documents, "文档", "text"},
		{windows.FOLDERID_Pictures, "图片", "picture"},
		{windows.FOLDERID_Music, "音乐", "music"},
		{windows.FOLDERID_Videos, "视频", "play"},
	} {
		if p, err := windows.KnownFolderPath(s.id, windows.KF_FLAG_DONT_VERIFY); err == nil {
			items = append(items, shortcut{p, s.label, s.icon})
		}
	}
	return append(items, shortcut{recyclePath, "回收站", "trash"})
}

func diskRoots() []string {
	bits, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var dirs []string
	for i := 0; i < 26; i++ {
		if bits&(1<<i) != 0 {
			dirs = append(dirs, string(rune('A'+i))+":\\")
		}
	}
	return dirs
}

func driveKind(t uint32) string {
	switch t {
	case windows.DRIVE_FIXED:
		return "本地磁盘"
	case windows.DRIVE_REMOVABLE:
		return "可移动磁盘"
	case windows.DRIVE_REMOTE:
		return "网络驱动器"
	case windows.DRIVE_CDROM:
		return "光盘驱动器"
	case windows.DRIVE_RAMDISK:
		return "内存盘"
	}
	return "驱动器"
}

var (
	driveKernel        = windows.NewLazySystemDLL("kernel32.dll")
	threadErrorMode    = driveKernel.NewProc("SetThreadErrorMode")
	getThreadErrorMode = driveKernel.NewProc("GetThreadErrorMode")
)

// Keep "no disk in drive" prompts out of the directory and artwork workers.
// Do not change the process error mode or inherit this setting on the UI thread.
func quietDrives() func() {
	runtime.LockOSThread()
	var old uint32
	mode, _, _ := getThreadErrorMode.Call()
	ok, _, _ := threadErrorMode.Call(mode|1, uintptr(unsafe.Pointer(&old))) // SEM_FAILCRITICALERRORS
	return func() {
		if ok != 0 {
			threadErrorMode.Call(uintptr(old), 0)
		}
		runtime.UnlockOSThread()
	}
}

func driveInfo(i int, p string) driveView {
	d := driveView{ID: i, Name: p, kind: "驱动器"}
	ptr, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return d
	}
	t := windows.GetDriveType(ptr)
	d.kind = driveKind(t)
	// Never connect a mapped share, or spin up an optical drive to draw a tile.
	if t != windows.DRIVE_FIXED && t != windows.DRIVE_RAMDISK && t != windows.DRIVE_REMOVABLE {
		return d
	}
	defer quietDrives()()
	var label, fs [261]uint16
	if windows.GetVolumeInformation(ptr, &label[0], uint32(len(label)), nil, nil, nil, &fs[0], uint32(len(fs))) == nil {
		d.label, d.fs = windows.UTF16ToString(label[:]), windows.UTF16ToString(fs[:])
	}
	var free, total uint64
	if windows.GetDiskFreeSpaceEx(ptr, &free, &total, nil) == nil && total > 0 && total <= math.MaxInt64 {
		d.free, d.total = int64(min(free, total)), int64(total)
	}
	return d
}
