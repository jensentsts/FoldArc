package main

import (
	"context"
	"math"
	"path/filepath"
	"runtime"
	"strings"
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

func driveInfo(i int, p string) locationTile {
	d := locationTile{ID: i, Name: p, kind: "驱动器"}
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

const recyclePath = "shell:RecycleBinFolder"

func systemRoot() browserLocation {
	return browserLocation{address: "shell:MyComputerFolder", kind: locationCollection, collectionTitle: "此电脑", icon: "pc"}
}
func initialFolder() string { return systemRoot().address }
func folderIcon(path string) string {
	if filepath.VolumeName(path) != "" && filepath.Dir(path) == path {
		return "drive"
	}
	return "folder"
}
func volumeSuffix(path string) string {
	if vol := filepath.VolumeName(path); len(vol) == 2 && vol[1] == ':' {
		return "(" + strings.ToUpper(vol) + ")"
	}
	return ""
}
func (a *app) driveTitle(d locationTile) string {
	vol := filepath.VolumeName(d.Name)
	if len(vol) != 2 || vol[1] != ':' {
		return d.Name
	}
	title := d.label
	if title == "" {
		title = a.translate(d.kind)
		if title == "" {
			title = a.translate("驱动器")
		}
	}
	return title + " (" + strings.ToUpper(vol) + ")"
}

const rootPreference = "新标签页打开「此电脑」"

var resolveShellAddress = func(s string) (int, string) { return 0, s }

// Only the native resolver can authorize opening an external namespace item.
// Its root result carries no output path.
func resolveLocation(s string) (browserLocation, bool) {
	root := systemRoot()
	for _, name := range []string{root.address, root.collectionTitle, "This PC", "这台电脑", "PC", "この PC", "::{20D04FE0-3AEA-1069-A2D8-08002B30309D}"} {
		if strings.EqualFold(s, name) {
			return root, true
		}
	}
	kind, dest := resolveShellAddress(s)
	switch kind {
	case 0:
	case 1:
		s = dest
	case 2:
		return root, true
	case 3:
		return browserLocation{kind: shellTarget, address: dest}, dest != ""
	default:
		return browserLocation{}, false
	}
	if len(s) == 2 && s[1] == ':' && filepath.VolumeName(s) == s {
		s += string(filepath.Separator)
	}
	return browserLocation{address: s}, s != ""
}

var registeredLocations = func() []locationTile { return nil }

func platformLocations(ctx context.Context) ([]locationTile, []locationTile) {
	volumes := scanDrives(ctx)
	if ctx.Err() != nil {
		return nil, nil
	}
	return volumes, registeredLocations()
}
