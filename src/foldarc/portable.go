//go:build !windows || portable

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const useBGRA = false

func showError(e error)        { fmt.Fprintln(os.Stderr, e) }
func openImage(p string) error { return openAssociated(p, false, nil, nil) }
func runShellDialog() error    { return errors.New("仅支持 Windows 桌面版") }

func launch(p string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "/usr/bin/open"
	}
	if opener == "xdg-open" && filepath.IsAbs(p) {
		if _, err := exec.LookPath("gio"); err == nil {
			if err := runPortableManager("gio", "open", p); err == nil {
				return nil
			}
		}
	}
	cmd := exec.Command(opener, p)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// The web client has no native filesystem drop source. Never interpret
// a local drop as an open request.
func (a *app) dropLocal([]string, bool, bool) { a.status("请在系统文件管理器中操作", true) }

func (a *app) requestAdd()           { a.chooseAddKind() }
func (a *app) requestOpen(pw string) { a.chooseOpenKind(pw) }

func choose(kind, hint string) ([]string, error) {
	folder := kind == "folder" || kind == "adddir" || kind == "dest" || kind == "temp"
	multi := kind == "add" || kind == "open"
	var cmd *exec.Cmd
	sep := "\n"
	if runtime.GOOS == "darwin" {
		script := "POSIX path of (choose file)"
		if folder {
			script = "POSIX path of (choose folder)"
		}
		if multi {
			script = "set fs to choose file with multiple selections allowed\nset txt to \"\"\nrepeat with f in fs\nset txt to txt & POSIX path of f & linefeed\nend repeat\nreturn txt"
		}
		if kind == "save" {
			script = "on run args\nif (count of args) = 1 then return POSIX path of (choose file name default name (item 1 of args))\nreturn POSIX path of (choose file name default name (item 1 of args) default location (POSIX file (item 2 of args)))\nend run"
		}
		cmd = exec.Command("/usr/bin/osascript", "-e", script)
		if kind == "save" {
			cmd.Args = append(cmd.Args, filepath.Base(hint))
			if filepath.IsAbs(hint) {
				cmd.Args = append(cmd.Args, filepath.Dir(hint))
			}
		}
	} else if _, e := exec.LookPath("zenity"); e == nil {
		args := []string{"--file-selection"}
		if folder {
			args = append(args, "--directory")
		}
		if multi {
			args = append(args, "--multiple", "--separator=\n")
		}
		if kind == "save" {
			args = append(args, "--save", "--filename="+hint)
		}
		cmd = exec.Command("zenity", args...)
	} else if _, e := exec.LookPath("kdialog"); e == nil {
		args := []string{"--getopenfilename"}
		if folder {
			args = []string{"--getexistingdirectory"}
		}
		if multi {
			args = append(args, "--multiple", "--separate-output")
		}
		if kind == "save" {
			args = []string{"--getsavefilename", hint}
		}
		cmd = exec.Command("kdialog", args...)
	} else {
		return nil, errors.New("文件选择需要 zenity 或 kdialog，也可通过命令行传入文件")
	}
	out, err := cmd.Output()
	if err != nil {
		var e *exec.ExitError
		if errors.As(err, &e) && e.ExitCode() == 1 {
			return nil, nil
		}
		return nil, err
	}
	val := strings.TrimRight(string(out), "\r\n")
	if val == "" {
		return nil, nil
	}
	paths := strings.Split(val, sep)
	for i, p := range paths {
		if !filepath.IsAbs(p) {
			return nil, errors.New("请选择本地绝对路径")
		}
		paths[i] = filepath.Clean(p)
	}
	return paths, nil
}

func hideHelper(cmd *exec.Cmd) {}

func (a *app) applyDraftOptions(opt *creationOptions) {
	if opt != nil && a.v.Options != nil && !a.v.ReadOnly && !a.v.Busy && a.v.Dialog == nil &&
		opt.Format >= 0 && opt.Format < len(createFormats) && opt.Level >= 0 && opt.Level <= 3 &&
		opt.StreamLevel >= 0 && opt.StreamLevel <= 2 && opt.Volume >= 0 && opt.Volume <= 6 &&
		opt.ZipStyle >= 0 && opt.ZipStyle <= 1 && opt.RarMode >= 0 && opt.RarMode <= 1 && len(opt.VolumeSize) <= 12 {
		d := a.activeTab().form
		if opt.Format != d.options.Format {
			d.changeFormat(opt.Format)
		}
		if opt.Destination != d.options.Destination {
			d.pinned = true
		}
		d.options = *opt
	}
}
