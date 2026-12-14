package main

import "golang.org/x/sys/windows"

// Ask the shell for redirected folders, including profiles using OneDrive.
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
	return items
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

func driveInfo(i int, p string) driveView {
	d := driveView{ID: i, Name: p}
	ptr, err := windows.UTF16PtrFromString(p)
	if err == nil && windows.GetDriveType(ptr) == windows.DRIVE_FIXED {
		var label [261]uint16
		if windows.GetVolumeInformation(ptr, &label[0], uint32(len(label)), nil, nil, nil, nil, 0) == nil {
			d.Label = windows.UTF16ToString(label[:])
		}
		var free, total uint64
		if windows.GetDiskFreeSpaceEx(ptr, &free, &total, nil) == nil && total > 0 {
			d.Info = size(int64(free)) + " 可用，共 " + size(int64(total))
			d.Used = int(180 * (1 - float64(free)/float64(total)))
		}
	}
	return d
}
