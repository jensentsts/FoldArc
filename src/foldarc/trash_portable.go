//go:build !windows || portable

package main

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func portableTrashEnabled() bool { return runtime.GOOS == "linux" || runtime.GOOS == "darwin" }

func removablePath(p string) bool {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p || filepath.Dir(p) == p || !validLeaf(filepath.Base(p)) {
		return false
	}
	for _, part := range strings.Split(p, string(filepath.Separator)) {
		if strings.EqualFold(part, ".Trash") || strings.EqualFold(part, ".Trashes") || strings.HasPrefix(part, ".Trash-") {
			return false
		}
	}
	return !strings.Contains(p+"/", "/.local/share/Trash/")
}

func (a *app) requestTrash() {
	if a.v.Busy || a.v.Dialog != nil || a.edit.exit {
		return
	}
	items := a.deleteTargets()
	if len(items) == 0 {
		a.status("请选择有效的文件或文件夹", true)
		return
	}
	b, visit := a.b, a.v.Visit
	remove := func(choice int, _ string) {
		if choice != 1 || a.b != b || a.v.Visit != visit || a.v.Settings != 0 || a.v.Busy || a.v.Dialog != nil {
			return
		}
		a.stop()
		a.run("正在删除…", func(ctx context.Context, _ progress) (func(), error) {
			err := trashItems(ctx, items)
			return func() {
				a.exploreThen(b.file, "", "refresh", func() {
					if err != nil {
						a.status("未能全部移入回收站，请检查列表", true)
					} else {
						a.status("已移入回收站", false)
					}
				})
			}, nil
		})
	}
	if a.cfg.QuickDelete {
		remove(1, "")
		return
	}
	a.ask(decision{Deletion: true, Title: "移入回收站？", Detail: a.removalDetail(items), Primary: "移入回收站"}, remove)
}

// Use the desktop's trash service exclusively. Filenames are arguments,
// never script text. A missing service must not lead to permanent deletion.
func trashItems(ctx context.Context, items []deleteItem) error {
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !item.valid() {
			return errors.New("文件已变动，请刷新后重试")
		}
	}
	for len(items) > 0 {
		size := 0
		var files []string
		for len(items) > 0 && size < 32768 {
			files = append(files, items[0].file)
			size += len(items[0].file) + 1
			items = items[1:]
		}
		var cmd *exec.Cmd
		switch runtime.GOOS {
		case "linux":
			cmd = exec.CommandContext(ctx, "gio", "trash", "--")
		case "darwin":
			const recycle = `ObjC.import('Foundation');
function run(paths) {
  var fm = $.NSFileManager.defaultManager;
  for (var i = 0; i < paths.length; ++i) {
    var result = Ref(), err = Ref();
    if (!fm.trashItemAtURLResultingItemURLError($.NSURL.fileURLWithPath(paths[i]), result, err))
      throw Error('Trash unavailable');
  }
}`
			cmd = exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", recycle)
		default:
			return errors.New("请在系统文件管理器中操作")
		}
		cmd.Args = append(cmd.Args, files...)
		if err := cmd.Run(); err != nil {
			return err
		}
	}
	return nil
}
