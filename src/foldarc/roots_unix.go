//go:build !windows

package main

import (
	"context"
	"foldarc/src/internal/places"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func openRecycleBin() error {
	if runtime.GOOS == "darwin" {
		cmd := exec.Command("/usr/bin/osascript", "-e", `tell application "Finder" to open trash`)
		if err := cmd.Start(); err != nil {
			return err
		}
		go cmd.Wait()
		return nil
	}
	return launch("trash:///")
}

const rootPreference = "新标签页打开「位置」"

func resolveLocation(s string) (browserLocation, bool) {
	root := systemRoot()
	if s == root.address || s == root.collectionTitle || strings.EqualFold(s, "Locations") || strings.EqualFold(s, "Location") || s == "場所" {
		return root, true
	}
	home, _ := os.UserHomeDir()
	path, ok := places.UnixAddress(s, home)
	return browserLocation{address: path}, ok
}
func localConfig(path string, limit int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return ""
	}
	return string(b)
}
func folderShortcuts() []shortcut {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	items := []shortcut{{home, "主目录", "home"}}
	var xdg map[string]string
	if runtime.GOOS == "linux" {
		config := os.Getenv("XDG_CONFIG_HOME")
		if !filepath.IsAbs(config) {
			config = filepath.Join(home, ".config")
		}
		xdg = places.XDG(localConfig(filepath.Join(config, "user-dirs.dirs"), 65536), home)
	}
	seen := map[string]bool{home: true}
	for _, s := range []shortcut{{"Desktop", "桌面", "display"}, {"Downloads", "下载", "download"}, {"Documents", "文档", "text"}, {"Pictures", "图片", "picture"}, {"Music", "音乐", "music"}, {"Videos", "视频", "play"}} {
		key := strings.ToUpper(s.dir)
		if key == "DOWNLOADS" {
			key = "DOWNLOAD"
		}
		if runtime.GOOS == "darwin" && s.dir == "Videos" {
			s.dir = "Movies"
		}
		if p, ok := xdg[key]; ok {
			s.dir = p
		} else {
			s.dir = filepath.Join(home, s.dir)
		}
		if s.dir == "" || seen[s.dir] {
			continue
		}
		if info, e := os.Stat(s.dir); e == nil && info.IsDir() {
			items = append(items, s)
			seen[s.dir] = true
		}
	}
	if portableTrashEnabled() {
		items = append(items, shortcut{recyclePath, "回收站", "trash"})
	}
	return items
}
func diskRoots() []string {
	switch runtime.GOOS {
	case "linux":
		return places.LinuxMounts(localConfig("/proc/self/mountinfo", 4<<20))
	case "darwin":
		out := []string{"/"}
		entries, _ := os.ReadDir("/Volumes")
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				out = append(out, filepath.Join("/Volumes", e.Name()))
			}
		}
		return out
	}
	return []string{"/"}
}

func driveInfo(i int, p string) locationTile {
	d := locationTile{ID: i, Name: p, kind: "本地磁盘"}
	return d
}

const recyclePath = "trash:///"

func systemRoot() browserLocation {
	return browserLocation{address: "foldarc://locations", kind: locationCollection, collectionTitle: "位置", icon: "home"}
}
func initialFolder() string {
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		return home
	}
	return systemRoot().address
}
func folderIcon(path string) string {
	if path == "/" {
		return "drive"
	}
	return "folder"
}
func volumeSuffix(string) string { return "" }
func (a *app) driveTitle(d locationTile) string {
	if label := a.locationNames[d.Name]; label != "" {
		return label
	}
	return d.Name
}

func platformLocations(ctx context.Context) ([]locationTile, []locationTile) {
	return scanDrives(ctx), nil
}
