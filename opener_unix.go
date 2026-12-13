//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"mime"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Resolved on demand by the menu request, outside the session lock.
func applicationFor(ext, _ string) application {
	var app application
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if runtime.GOOS == "darwin" {
		exe, err := os.Executable()
		if err != nil {
			return app
		}
		out, err := exec.CommandContext(ctx, filepath.Join(filepath.Dir(exe), "FoldArcLauncher"), "--opener", strings.TrimPrefix(ext, ".")).Output()
		if err == nil {
			_ = json.Unmarshal(out, &app)
		}
		return app
	}
	typ, _, _ := strings.Cut(mime.TypeByExtension(ext), ";")
	if typ == "" {
		return app
	}
	data, err := exec.CommandContext(ctx, "xdg-mime", "query", "default", typ).Output()
	key := strings.TrimSpace(string(data))
	if err != nil || filepath.Base(key) != key || !strings.HasSuffix(key, ".desktop") {
		return app
	}
	home, _ := os.UserHomeDir()
	dir := os.Getenv("XDG_DATA_HOME")
	if dir == "" {
		dir = filepath.Join(home, ".local", "share")
	}
	dirs := filepath.SplitList(os.Getenv("XDG_DATA_DIRS"))
	if len(dirs) == 0 {
		dirs = []string{"/usr/local/share", "/usr/share"}
	}
	dirs = append([]string{dir}, dirs...)
	icon := ""
	for _, d := range dirs {
		raw, e := os.ReadFile(filepath.Join(d, "applications", key))
		if e != nil {
			continue
		}
		inside := false
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") {
				inside = line == "[Desktop Entry]"
				continue
			}
			if !inside {
				continue
			}
			if name, ok := strings.CutPrefix(line, "Name="); ok {
				app.Name = name
			}
			if v, ok := strings.CutPrefix(line, "Icon="); ok {
				icon = v
			}
		}
		break
	}
	read := func(p string) bool {
		info, x := os.Stat(p)
		if x != nil || !info.Mode().IsRegular() || info.Size() > 512<<10 {
			return false
		}
		data, x := os.ReadFile(p)
		if x != nil || len(data) < 8 || string(data[:8]) != "\x89PNG\r\n\x1a\n" {
			return false
		}
		app.Icon = data
		return true
	}
	if filepath.IsAbs(icon) {
		read(icon)
		return app
	}
	if icon == "" || filepath.Base(icon) != icon {
		return app
	}
	icon = strings.TrimSuffix(icon, ".png") + ".png"
	for _, d := range dirs {
		for _, size := range []string{"32x32", "48x48", "64x64", "128x128", "256x256", "16x16"} {
			if read(filepath.Join(d, "icons", "hicolor", size, "apps", icon)) {
				return app
			}
		}
		if read(filepath.Join(d, "pixmaps", icon)) {
			return app
		}
	}
	return app
}
