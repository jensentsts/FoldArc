//go:build !windows

package main

import (
	"os"
	"path/filepath"
)

func folderShortcuts() []shortcut {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	items := []shortcut{{home, "主目录", "home"}}
	for _, s := range []shortcut{{"Desktop", "桌面", "display"}, {"Downloads", "下载", "download"}, {"Documents", "文档", "text"}, {"Pictures", "图片", "picture"}} {
		s.dir = filepath.Join(home, s.dir)
		if info, err := os.Stat(s.dir); err == nil && info.IsDir() {
			items = append(items, s)
		}
	}
	return items
}

func diskRoots() []string { return []string{"/"} }

func driveInfo(i int, p string) driveView {
	d := driveView{ID: i, Name: p, kind: "本地磁盘"}
	return d
}
