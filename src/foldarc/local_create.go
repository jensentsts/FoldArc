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

// The native menu and portable menu use the same ordered file types.
// Index zero (and the default command) leaves the extension up to the user.
type newFileType struct{ ID, Label, Ext string }

var newFileTypes = []newFileType{
	{"newText", "文本文档", ".txt"},
	{"newMarkdown", "Markdown 文档", ".md"},
	{"newWord", "Word 文档", ".docx"},
	{"newExcel", "Excel 工作簿", ".xlsx"},
	{"newPowerPoint", "PowerPoint 演示文稿", ".pptx"},
	{"newCSV", "CSV 表格", ".csv"},
	{"newJSON", "JSON 文件", ".json"},
	{"newHTML", "HTML 网页", ".html"},
	{"newFile", "其他文件…", ""},
}

type createTarget struct {
	dir, title, ext string
	folder, local   bool
}

func (a *app) newItem(c command) {
	if !a.v.listing() || a.v.Vacant || a.b == nil || a.denyWrite() {
		return
	}
	t := createTarget{local: a.b.local, title: "新建文件"}
	switch c.Op {
	case "newFolder":
		t.title, t.folder = "新建文件夹", true
	case "newEmptyZip":
		t.title, t.ext = "空压缩包", ".zip"
	case "newFile":
		if c.Index > len(newFileTypes) {
			return
		}
		if c.Index > 0 {
			f := newFileTypes[c.Index-1]
			if f.Ext != "" {
				t.title, t.ext = f.Label, f.Ext
			}
		}
	}
	if t.local {
		t.dir = a.b.file
		if !describeLocation(t.dir).filesystem() {
			picked := a.pick("folder", "")
			if len(picked) == 0 {
				return
			}
			t.dir = picked[0]
		}
	} else {
		if a.v.Options == nil || a.activeTab() == nil {
			return
		}
		t.dir = a.activeTab().title() + "/"
		if a.v.HasArchive && a.nav.dir >= 0 {
			t.dir += path.Clean(a.b.items[a.nav.dir].name) + "/"
		}
	}
	name := a.translate(t.title) + t.ext
	if !t.folder && t.ext == "" {
		name += ".txt"
	}
	a.promptNewItem(t, name, "")
}

func (a *app) promptNewItem(t createTarget, name, note string) {
	const duplicate = "已存在同名项目，请换一个名称"
	a.ask(decision{Title: t.title, Detail: t.dir, Note: note, Input: true, Name: name, Primary: "创建"}, func(_ int, name string) {
		if !validLeaf(name) || !filepath.IsLocal(name) || name == "." || filepath.Base(name) != name || strings.EqualFold(name, t.ext) {
			a.promptNewItem(t, name, "请输入有效的名称")
			return
		}
		if t.ext != "" {
			name = withExtension(name, strings.TrimPrefix(t.ext, "."))
		}
		if !t.local {
			if a.denyWrite() || a.v.Options == nil {
				return
			}
			// A draft's subfolders mirror the user's originals. Only its
			// virtual root accepts new entries; an open archive uses its current folder.
			dir := a.nav.dir
			if a.v.Draft {
				dir = rootID
			}
			for _, id := range a.b.tree.dirs[dir].children {
				if strings.EqualFold(path.Base(a.b.items[id].name), name) {
					a.promptNewItem(t, name, duplicate)
					return
				}
			}
			a.stageParts([]pastePart{{name: name, folder: t.folder, created: true}}, "正在创建…")
			return
		}
		a.run("正在创建…", func(ctx context.Context, _ progress) (func(), error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			target := filepath.Join(t.dir, name)
			var err error
			if t.folder {
				err = os.Mkdir(target, 0777)
			} else {
				data, e := newFileContents(name)
				if e != nil {
					return nil, e
				}
				err = writeNewFile(target, data)
			}
			if errors.Is(err, os.ErrExist) {
				return func() { a.promptNewItem(t, name, duplicate) }, nil
			}
			if err != nil {
				return nil, err
			}
			return func() {
				op := "refresh"
				if a.b.file != t.dir {
					op = "dir"
				}
				a.explore(t.dir, name, op)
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
