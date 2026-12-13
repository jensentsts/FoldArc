package main

import (
	"errors"
	"path"
	"strings"
)

var (
	errNoAssociation = errors.New("没有可用的默认应用")
	errOpenCanceled  = errors.New("已取消")
	errNoChooser     = errors.New("无法打开应用选择器，请先解压后打开")
)

// An unknown data format may be handed to an app chosen by the user.
// Never ask the shell to open programs, installers or shortcuts from an archive.
func canChooseEditor(name string) bool {
	if !validLeaf(path.Base(name)) {
		return false
	}
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
	return !oneOf(ext, "exe com bat cmd scr pif cpl msi msp mst msix msixbundle appx appxbundle appinstaller dll sys ocx drv reg inf hta chm lnk url website scf library-ms search-ms settingcontent-ms application gadget xbap shb shs appref-ms ps1 ps1xml psc1 psm1 psd1 js jse vbs vbe wsf wsh wsc sct jar jnlp desktop app appimage run dmg pkg command action workflow scpt osascript sh bash zsh fish")
}

func pythonSource(ext string) bool {
	return ext == ".py" || ext == ".pyw" || ext == ".pyi"
}

// A .py file may be associated with a runtime. Only open source automatically
// in a known editor. Unrecognised handlers go through Open With.
func sourceEditor(name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	return oneOf(name, "pycharm pycharm64 code code-insiders vscodium codium cursor notepad notepad++ notepad-- sublime_text kate gedit mousepad geany textedit bbedit atom zed nano vim gvim nvim thonny spyder idle") ||
		strings.HasPrefix(name, "pycharm ") || strings.HasPrefix(name, "jetbrains pycharm") ||
		name == "code - insiders" || strings.HasPrefix(name, "visual studio code") || strings.HasPrefix(name, "sublime text") ||
		name == "text editor" || name == "gnome text editor"
}

func openAssociated(file string, force bool, open, choose func(string) error) error {
	if !force {
		if open == nil {
			open = openDefault
		}
		if err := open(file); !errors.Is(err, errNoAssociation) {
			return err
		}
	}
	if choose == nil {
		choose = chooseApplication
	}
	return choose(file)
}
