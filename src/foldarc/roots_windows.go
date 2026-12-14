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
