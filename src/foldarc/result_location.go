package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Preserve each argv boundary. Commas inside a path are never delimiters.
func explorerArgs(args []string) ([]string, bool, error) {
	var selectItems bool
	if len(args) == 0 {
		return args, false, nil
	}
	first := args[0]
	options := false
	for {
		opt, tail, _ := strings.Cut(first, ",")
		switch strings.ToLower(opt) {
		case "--select", "/select":
			selectItems = true
		case "/e", "/n", "/separate", "/root":
		default:
			if !options {
				return args, false, nil
			}
			if first != "" {
				args = append([]string{first}, args[1:]...)
			} else {
				args = args[1:]
			}
			if len(args) == 0 && selectItems {
				return nil, false, errors.New("请指定要选中的项目")
			}
			return args, selectItems, nil
		}
		options = true
		if tail == "" && len(args) > 1 {
			args = args[1:]
			first = args[0]
		} else {
			first = tail
		}
	}
}

// Resolve selection against the loaded book, not its visible row window.
func (a *app) focusPaths(paths []string) {
	if len(paths) == 0 || a.b == nil {
		return
	}
	names := make(map[string]bool, len(paths))
	for _, p := range paths {
		names[fileKey(filepath.Base(p))] = true
	}
	ids := make([]int, 0, len(names))
	pos := -1
	for i, id := range a.order {
		if names[fileKey(a.b.items[id].name)] {
			if pos < 0 {
				pos = i
			}
			ids = append(ids, id)
		}
	}
	if pos < 0 {
		a.status("找不到所选项目", true)
		return
	}
	a.nav.offset = a.windowStart(max(0, pos-5))
	a.page = a.nav.offset / pageSize
	a.selectEntries(command{Op: "batch", IDs: ids})
	a.anchor = ids[0]
	a.v.ScrollRow = max(a.v.Offset, pos-5)
	a.nav.top = a.v.ScrollRow
	a.treeRows()
	if len(ids) != len(names) {
		a.status("部分所选项目已移动或不存在", true)
	}
}

func (a *app) locatePaths(paths []string) {
	if len(paths) == 0 {
		return
	}
	dir := filepath.Dir(paths[0])
	for _, p := range paths {
		if fileKey(filepath.Dir(p)) != fileKey(dir) {
			a.status("请选择同一目录中的项目", true)
			return
		}
	}
	a.exploreThen(dir, "", "start", func() { a.focusPaths(paths) })
}

// A separate result window keeps the source workbench and draft intact.
func (a *app) showOutputs(paths []string, folder bool) {
	if len(paths) == 0 {
		return
	}
	var err error
	if a.cfg.RevealInApp {
		var exe string
		exe, err = os.Executable()
		if err == nil {
			args := paths
			if !folder {
				args = append([]string{"--select"}, paths...)
			}
			cmd := exec.Command(exe, args...)
			if err = cmd.Start(); err == nil {
				go cmd.Wait()
			}
		}
	} else if folder {
		err = launch(paths[0])
	} else {
		err = revealOutputs(paths)
	}
	if err != nil {
		a.status("操作已完成，打开目录失败 · "+err.Error(), true)
	}
}
func (a *app) packedOutputs(paths []string) {
	if a.cfg.RevealPack {
		a.showOutputs(paths, false)
	}
}

// A completed save belongs to the archive tab. The draft destination and
// the last extraction target can both refer to entirely different files.
func (a *app) publishedFiles() []string {
	if a.v.Local && a.quickVisit == a.v.Visit && len(a.quickOutputs) > 0 && len(a.quickOutputs) == len(a.selection) {
		return a.quickOutputs
	}
	t := a.activeTab()
	if t == nil || len(a.parents) != 0 || t.saves == 0 || t.unsaved() || !filepath.IsAbs(t.file) {
		return nil
	}
	return t.outputFiles()
}

func (t *archiveTab) outputFiles() []string {
	if len(t.volumes) > 0 {
		return t.volumes
	}
	return []string{t.file}
}
