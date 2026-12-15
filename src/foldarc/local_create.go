package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Creation is scoped to a real folder. In This PC, ask for a drive or
// directory first. The archive editor has its own read-only and save rules.
func (a *app) newLocalItem(op string) {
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
	title, suffix := "新建文件", ".txt"
	switch op {
	case "newFolder":
		title, suffix = "新建文件夹", ""
	case "newEmptyZip":
		title, suffix = "空压缩包", ".zip"
	}
	name := a.translate(title) + suffix
	a.promptLocalItem(dir, title, name, "", op)
}

func (a *app) promptLocalItem(dir, title, name, note, op string) {
	a.ask(decision{Title: title, Detail: dir, Note: note, Input: true, Name: name, Primary: "创建"}, func(_ int, name string) {
		if !validLeaf(name) || !filepath.IsLocal(name) || name == "." || filepath.Base(name) != name || (op == "newEmptyZip" && strings.EqualFold(name, ".zip")) {
			a.promptLocalItem(dir, title, name, "请输入有效的名称", op)
			return
		}
		if op == "newEmptyZip" {
			name = withExtension(name, "zip")
		}
		a.run("正在创建…", func(ctx context.Context, _ progress) (func(), error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			target := filepath.Join(dir, name)
			var err error
			switch op {
			case "newFolder":
				err = os.Mkdir(target, 0777)
			case "newEmptyZip":
				err = writeEmptyZip(target)
			default:
				err = writeNewFile(target, nil)
			}
			if errors.Is(err, os.ErrExist) {
				return func() {
					a.promptLocalItem(dir, title, name, "已存在同名项目，请换一个名称", op)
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

// Even an empty ZIP has a central directory terminator. The file-manager,
// nested and first-save actions must produce the same readable archive.
func emptyZip() []byte {
	var buf bytes.Buffer
	_ = zip.NewWriter(&buf).Close()
	return buf.Bytes()
}

func writeEmptyZip(target string) error { return writeNewFile(target, emptyZip()) }

func writeNewFile(target string, data []byte) error {
	f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0666)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(target)
	}
	return err
}

func (a *app) newEmptyZip(name, note string) {
	if a.b == nil || !a.v.listing() {
		return
	}
	if a.v.Local {
		a.newLocalItem("newEmptyZip")
		return
	}
	if a.denyWrite() || a.v.Options == nil || a.activeTab() == nil {
		return
	}
	if name == "" {
		name = a.translate("空压缩包") + ".zip"
	}
	detail := a.activeTab().title() + "/"
	if a.v.HasArchive && a.nav.dir >= 0 {
		detail += path.Clean(a.b.items[a.nav.dir].name) + "/"
	}
	// Source folders in a draft mirror real files. Always add to the draft,
	// never create a ZIP inside an original source folder.
	a.ask(decision{Title: "空压缩包", Detail: detail, Note: note, Input: true, Name: name, Primary: "创建"}, func(_ int, n string) {
		if !validLeaf(n) || n == "." || n == ".." || !filepath.IsLocal(n) || strings.EqualFold(n, ".zip") {
			a.newEmptyZip(n, "请输入有效的名称")
			return
		}
		n = withExtension(n, "zip")
		if a.v.Draft {
			for _, f := range a.files {
				if strings.EqualFold(filepath.Base(f), n) {
					a.newEmptyZip(n, "已存在同名项目，请换一个名称")
					return
				}
			}
		}
		a.stageParts([]pastePart{{name: n, data: emptyZip()}}, "正在创建…")
	})
}
