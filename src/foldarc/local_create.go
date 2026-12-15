package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// Creation is scoped to a real folder. In This PC, ask for a drive or
// directory first. The archive editor has its own read-only and save rules.
func (a *app) newLocalItem(folder bool) {
	if !a.v.listing() || a.b == nil || !a.b.local || a.sources != nil {
		return
	}
	dir := a.b.file
	if dir == pcPath {
		picked := a.pick("folder", "")
		if len(picked) == 0 {
			return
		}
		dir = picked[0]
	}
	title := "新建文件"
	if folder {
		title = "新建文件夹"
	}
	name := a.translate(title)
	if !folder {
		name += ".txt"
	}
	a.promptLocalItem(dir, title, name, "", folder)
}

func (a *app) promptLocalItem(dir, title, name, note string, folder bool) {
	a.ask(decision{Title: title, Detail: dir, Note: note, Input: true, Name: name, Primary: "创建"}, func(_ int, name string) {
		if !validLeaf(name) || !filepath.IsLocal(name) || name == "." || filepath.Base(name) != name {
			a.promptLocalItem(dir, title, name, "请输入有效的名称", folder)
			return
		}
		a.run("正在创建…", func(ctx context.Context, _ progress) (func(), error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			target := filepath.Join(dir, name)
			var err error
			if folder {
				err = os.Mkdir(target, 0777)
			} else {
				var f *os.File
				f, err = os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0666)
				if err == nil {
					err = f.Close()
				}
			}
			if errors.Is(err, os.ErrExist) {
				return func() {
					a.promptLocalItem(dir, title, name, "已存在同名项目，请换一个名称", folder)
				}, nil
			}
			if err != nil {
				return nil, err
			}
			return func() {
				op := "refresh"
				if a.b.file != dir {
					op = "dir"
				}
				a.explore(dir, name, op)
			}, nil
		})
	})
}
