package main

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const archiveSuffixes = "zip zipx z01 001 7z rar tar gz tgz gzip bz2 bzip2 tbz tbz2 xz txz lzma tlz zst zstd tzst lz4 tlz4 br tbr zlib sz cpio cbz cbr cb7 cbt"

// A portable copy must not offer to uninstall a different installation.
func installedHere() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Uninstall\FoldArc.Desktop_is1`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	dir, _, err := k.GetStringValue("InstallLocation")
	if err != nil || !filepath.IsAbs(dir) {
		return false
	}
	exe, err := os.Executable()
	return err == nil && strings.EqualFold(filepath.Dir(exe), filepath.Clean(dir))
}

// Register candidates for Open With, leaving the protected user choice to Settings.
func registerArchives(remove bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	const classes = "Software\\Classes\\"
	const prog = "FoldArc.Archive"
	const caps = "Software\\FoldArc\\Capabilities"
	const apps = "Software\\RegisteredApplications"
	const cmd = "\\shell\\open\\command"
	const assoc = "\\FileAssociations"
	root := registry.CURRENT_USER
	command := "\"" + exe + "\" \"%1\""
	if remove {
		k, e := registry.OpenKey(root, classes+prog+cmd, registry.QUERY_VALUE)
		if e != nil {
			return nil
		}
		value, _, e := k.GetStringValue("")
		k.Close()
		if e != nil || !strings.EqualFold(value, command) {
			return nil
		} // another copy was registered later
	}
	change := func(path, name, value string) error {
		if remove {
			k, e := registry.OpenKey(root, path, registry.SET_VALUE|registry.QUERY_VALUE)
			if e != nil {
				return nil
			}
			defer k.Close()
			if current, _, e := k.GetStringValue(name); e == nil && strings.EqualFold(current, value) {
				return k.DeleteValue(name)
			}
			return nil
		}
		k, _, e := registry.CreateKey(root, path, registry.SET_VALUE)
		if e != nil {
			return e
		}
		defer k.Close()
		return k.SetStringValue(name, value)
	}
	icon := "\"" + exe + "\",0"
	for _, v := range [][3]string{
		{classes + prog, "", "FoldArc Archive"}, {classes + prog + "\\DefaultIcon", "", icon},
		{classes + prog + cmd, "", command}, {caps, "ApplicationName", "FoldArc"},
		{caps, "ApplicationDescription", "FoldArc · ZIP, 7Z, RAR, TAR"},
		{caps, "ApplicationIcon", icon}, {apps, "FoldArc", caps},
	} {
		if err = change(v[0], v[1], v[2]); err != nil {
			return err
		}
	}
	for _, ext := range strings.Fields(archiveSuffixes) {
		if err = change(caps+assoc, "."+ext, prog); err != nil {
			return err
		}
		if err = change(classes+"."+ext+"\\OpenWithProgids", prog, ""); err != nil {
			return err
		}
	}
	if remove {
		for _, path := range []string{classes + prog + cmd, classes + prog + "\\shell\\open", classes + prog + "\\shell", classes + prog + "\\DefaultIcon", classes + prog, caps + assoc, caps} {
			_ = registry.DeleteKey(root, path)
		}
	}
	windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify").Call(0x08000000, 0, 0, 0)
	return nil
}
func (a *app) defaults() {
	if err := registerArchives(false); err != nil {
		a.status(err.Error(), true)
		return
	}
	url := "ms-settings:defaultapps"
	if windows.RtlGetVersion().BuildNumber >= 22621 {
		url += "?registeredAppUser=FoldArc"
	}
	if err := launch(url); err != nil {
		a.status(err.Error(), true)
		return
	}
	a.status("在系统设置中选择 FoldArc 和要关联的格式", false)
}
