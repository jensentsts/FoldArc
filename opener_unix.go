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
func applicationFor(ext, _ string) (app application) {
	defer func() {
		if pythonSource(ext) && !sourceEditor(app.Name) {
			app = application{}
		}
	}()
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

func openDefault(file string) error {
	ext := strings.ToLower(filepath.Ext(file))
	if ext == "" || applicationFor(ext, "").Name == "" {
		return errNoAssociation
	}
	return launch(file)
}

func chooseApplication(file string) error {
	if runtime.GOOS == "darwin" {
		pick := exec.Command("/usr/bin/osascript", "-e", "POSIX path of (choose application as alias)")
		out, err := pick.Output()
		if e, ok := err.(*exec.ExitError); ok && strings.Contains(string(e.Stderr), "(-128)") {
			return errOpenCanceled
		}
		if err != nil {
			return errNoChooser
		}
		return exec.Command("/usr/bin/open", "-a", strings.TrimSpace(string(out)), file).Run()
	}
	// Prefer the desktop's MIME-aware app list, with the same chooser tools
	// as the portable file picker on desktops without GTK bindings.
	const gtk = `import sys, gi
gi.require_version('Gtk', '3.0')
from gi.repository import Gio, Gtk
f = Gio.File.new_for_path(sys.argv[1])
d = Gtk.AppChooserDialog.new(None, Gtk.DialogFlags.MODAL, f)
d.get_widget().set_show_all(True)
if d.run() != Gtk.ResponseType.OK:
    sys.exit(2)
app = d.get_app_info()
d.destroy()
if not app or not app.launch([f], None):
    sys.exit(3)`
	err := exec.Command("python3", "-I", "-c", gtk, file).Run()
	if err == nil {
		return nil
	}
	if e, ok := err.(*exec.ExitError); ok && e.ExitCode() == 2 {
		return errOpenCanceled
	}
	var pick *exec.Cmd
	if _, err := exec.LookPath("kdialog"); err == nil {
		pick = exec.Command("kdialog", "--getopenfilename", "/usr/share/applications/", "*.desktop")
	} else if _, err := exec.LookPath("zenity"); err == nil {
		pick = exec.Command("zenity", "--file-selection", "--filename=/usr/share/applications/", "--file-filter=*.desktop")
	} else {
		return errNoChooser
	}
	out, err := pick.Output()
	if err != nil {
		return errOpenCanceled
	}
	app := strings.TrimSpace(string(out))
	if !filepath.IsAbs(app) || filepath.Ext(app) != ".desktop" {
		return errNoChooser
	}
	return exec.Command("gio", "launch", app, file).Run()
}
