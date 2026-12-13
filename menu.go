package main

import (
	"fmt"
	"strings"
)

// Keep the actions, grouping and ordering identical on desktop and portable.
type menuAction struct{ Op, Label, Icon, Key string }

var menuActions = map[string]menuAction{
	"insert":    {"insert", "添加文件…", "plus", ""},
	"insertDir": {"insertDir", "添加文件夹…", "adddir", ""},
	"paste":     {"paste", "粘贴文件", "paste", "Ctrl+V"},
	"editFile":  {"editFile", "用默认程序打开", "external", "Enter"},
	"rename":    {"rename", "重命名…", "rename", "F2"},
	"replace":   {"replace", "替换文件…", "restore", ""},
	"delete":    {"delete", "删除…", "trash", "Del"},
	"enter":     {"enter", "打开文件夹", "folder", "Enter"},
	"peek":      {"peek", "预览文件", "side", ""},
	"photo":     {"photo", "打开图片", "picture", "Enter"},
	"external":  {"external", "用外部看图软件打开", "external", ""},
	"extract":   {"extract", "解压所选到…", "extract", "Ctrl+E"},
	"unpackAll": {"extract", "全部解压到…", "extract", "Ctrl+E"},
	"smart":     {"smart", "智能解压", "smart", ""},
	"test":      {"test", "校验压缩包", "verify", ""},
	"copyFiles": {"copyFiles", "复制文件", "copy", "Ctrl+C"},
	"copyPaths": {"copyPaths", "复制包内路径", "path", ""},
	"all":       {"all", "全选", "select", "Ctrl+A"},
	"invert":    {"invert", "反选", "", "Ctrl+I"},
	"none":      {"none", "取消选择", "", "Esc"},
	"up":        {"up", "上一级", "up", "Backspace"},
}
var menuTypes = []string{"filesMenu", "foldersMenu", "photosMenu", "batchMenu", "emptyMenu"}

func contextActions(kind string, portable bool) []menuAction {
	var actions []menuAction
	add := func(items ...string) {
		for _, k := range items {
			if portable && k == "paste" {
				continue
			}
			action := menuActions[k]
			if portable && action.Op == "extract" {
				action.Key = "" // Ctrl+E is reserved by the browser.
			}
			actions = append(actions, action)
		}
	}
	switch kind {
	case "foldersMenu":
		add("enter", "")
	case "photosMenu":
		add("photo", "external", "")
	case "filesMenu":
		add("editFile", "peek", "")
	case "emptyMenu":
		add("up", "", "insert", "insertDir", "paste", "", "unpackAll", "smart", "test", "", "all", "invert")
		return actions
	}
	add("extract", "smart", "", "copyFiles", "copyPaths", "")
	if kind != "batchMenu" {
		add("rename")
	}
	if kind == "filesMenu" || kind == "photosMenu" {
		add("replace")
	}
	add("delete", "", "all", "invert", "none")
	return actions
}
func menuID(group, item int) int { return 100*(group+1) + item + 1 }
func nativeMenus() string {
	var out strings.Builder
	for g, name := range menuTypes {
		fmt.Fprintf(&out, "<menu id=\"%s\">\n", name)
		for i, item := range contextActions(name, false) {
			if item.Op == "" {
				out.WriteString("<separator/>\n")
				continue
			}
			icon := `<div style="width:18px;height:18px;"/>`
			if item.Icon != "" {
				icon = "<!--@" + item.Icon + "-->"
			}
			fmt.Fprintf(&out, "<menuitem id=\"%d\" @click=\"doIt('%s')\" shortcut=\"%s\">%s<label>%s</label></menuitem>\n", menuID(g, i), item.Op, item.Key, icon, item.Label)
		}
		out.WriteString("</menu>\n")
	}
	return out.String()
}
func (a *app) menuFor(id int) string {
	if a.b == nil || id < 0 || id >= len(a.b.items) {
		if len(a.selection) > 0 {
			a.act(command{Op: "none"})
		}
		return "emptyMenu"
	}
	if !a.selection[id] {
		a.act(command{Op: "select", Index: id})
	}
	if len(a.selection) > 1 {
		return "batchMenu"
	}
	a.anchor = id
	e := a.b.items[id]
	if e.dir {
		return "foldersMenu"
	}
	if e.picture {
		return "photosMenu"
	}
	return "filesMenu"
}
func (a *app) selectedPaths() string {
	var names []string
	for _, i := range a.order {
		if a.selection[i] {
			names = append(names, a.b.items[i].name)
		}
	}
	return strings.Join(names, "\r\n")
}
