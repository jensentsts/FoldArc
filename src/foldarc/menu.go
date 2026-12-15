package main

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// Shared actions plus platform-specific Shell commands for the native UI.
type menuAction struct{ Op, Label, Icon, Key string }

var menuActions = map[string]menuAction{
	"openMember":       {"openMember", "打开文件夹", "folder", ""},
	"memberProps":      {"memberProps", "属性", "info", ""},
	"memberCopy":       {"memberCopy", "复制包内路径", "path", ""},
	"quickLook":        {"peek", "快速查看", "expand", "Space"},
	"properties":       {"properties", "属性", "info", "Alt+Enter"},
	"moreShell":        {"moreShell", "显示更多选项", "more", "Shift+F10"},
	"openTarget":       {"openTarget", "打开", "folder", "Enter"},
	"openComputer":     {"openTarget", "打开", "pc", "Enter"},
	"exploreTarget":    {"exploreTarget", "在文件资源管理器中打开", "explorer", ""},
	"copyTarget":       {"copyTarget", "复制路径", "path", ""},
	"pinTarget":        {"pinTarget", "加入文件工作台", "adddir", ""},
	"targetProps":      {"targetProps", "属性", "info", "Alt+Enter"},
	"targetShell":      {"targetShell", "显示更多选项", "more", "Shift+F10"},
	"pcProps":          {"targetProps", "系统属性", "info", "Alt+Enter"},
	"openFolderRoot":   {"openFolderRoot", "打开文件夹…", "adddir", ""},
	"pinFolder":        {"pinFolder", "将当前文件夹加入工作区", "adddir", ""},
	"removeFolderRoot": {"removeFolderRoot", "从工作区移除", "close", ""},
	"shelfHome":        {"shelfHome", "打开插件目录", "folder", ""},
	"shelfSettings":    {"shelfSettings", "插件设置", "gear", ""},
	"switchFolder":     {"folderHome", "打开文件夹根目录", "folder", ""},

	"new":           {"new", "新建压缩包", "plus", "Ctrl+N"},
	"open":          {"open", "打开压缩包…", "zip", "Ctrl+O"},
	"switchRoot":    {"switchRoot", "切换到此压缩包", "zip", ""},
	"closeRoot":     {"closeRoot", "关闭压缩包", "close", "Ctrl+W"},
	"renameRoot":    {"renameRoot", "重命名压缩包…", "rename", ""},
	"openSelected":  {"openSelected", "批量打开压缩包", "zip", "Enter"},
	"removeSources": {"removeSources", "从清单移除", "trash", "Del"},
	"runProgram":    {"enter", "解压并运行…", "play", "Enter"},
	"openArchive":   {"enter", "打开压缩包", "zip", "Enter"},
	"openAsArchive": {"openAsArchive", "以压缩包打开", "zip", ""},
	"cutFiles":      {"cutFiles", "剪切", "cut", "Ctrl+X"},
	"openLocalFile": {"openLocalFile", "用默认程序打开", "external", "Enter"},
	"chooseLocal":   {"chooseLocal", "选择其他应用…", "app", ""},
	"openLocal":     {"enter", "打开", "folder", "Enter"},
	"packSelection": {"packSelection", "压缩所选…", "box", ""},
	"showTarget":    {"showTarget", "在文件资源管理器中显示", "explorer", ""},
	"revealItems":   {"systemFolder", "在文件资源管理器中显示", "explorer", ""},
	"systemFolder":  {"systemFolder", "在系统文件管理器中打开", "explorer", ""},
	"refreshDir":    {"refreshDir", "刷新", "restore", "F5"},
	"insert":        {"insert", "添加文件…", "plus", ""},
	"insertDir":     {"insertDir", "添加文件夹…", "adddir", ""},
	"paste":         {"paste", "粘贴文件", "paste", "Ctrl+V"},
	"editFile":      {"editFile", "选择应用打开…", "external", "Enter"},
	"chooseEditor":  {"chooseEditor", "选择其他应用…", "app", ""},
	"chooseViewer":  {"chooseViewer", "选择其他应用…", "app", ""},
	"rename":        {"rename", "重命名…", "rename", "F2"},
	"replace":       {"replace", "替换文件…", "restore", ""},
	"delete":        {"delete", "删除…", "trash", "Del"},
	"enter":         {"enter", "打开文件夹", "folder", "Enter"},
	"peek":          {"peek", "预览文件", "side", ""},
	"photo":         {"photo", "在叠卷中看图", "picture", ""},
	"external":      {"external", "选择应用打开…", "external", ""},
	"extract":       {"extract", "解压所选到…", "extract", "Ctrl+E"},
	"unpackAll":     {"extract", "全部解压到…", "extract", "Ctrl+E"},
	"smart":         {"smart", "智能解压", "smart", ""},
	"test":          {"test", "校验压缩包", "verify", ""},
	"copyFiles":     {"copyFiles", "复制文件", "copy", "Ctrl+C"},
	"pathsShortcut": {"copyPaths", "复制路径", "path", "Ctrl+Shift+C"},
	"localPaths":    {"copyPaths", "复制路径", "path", ""},
	"copyPaths":     {"copyPaths", "复制包内路径", "path", ""},
	"all":           {"all", "全选", "select", "Ctrl+A"},
	"invert":        {"invert", "反选", "", "Ctrl+I"},
	"none":          {"none", "取消选择", "", "Esc"},
	"copyNames":     {"copyNames", "复制文件名", "file", ""},
	"fit":           {"fit", "适应窗口", "fit", ""},
	"actual":        {"actual", "实际大小", "actual", ""},
	"rotate":        {"rotate", "顺时针旋转", "rotate", ""},
	"list":          {"list", "返回文件列表", "back", "Esc"},
	"up":            {"up", "上一级", "up", "Backspace"},
}
var menuTypes = []string{"filesMenu", "foldersMenu", "photosMenu", "batchMenu", "emptyMenu", "galleryMenu", "archivesMenu", "localMenu", "localManyMenu", "localEmptyMenu", "programMenu", "localFileMenu", "localPhotoMenu", "sourcesMenu", "sourceChildMenu", "sourceEmptyMenu", "rootMenu", "treeMenu", "localPackageMenu", "folderRootMenu", "shelfMenu"}

// Virtual locations and Windows Shell nodes have their own commands. Keep
// Windows verbs out of the browser frontend.
var desktopMenuTypes = append(append([]string(nil), menuTypes...), "driveMenu", "computerMenu", "computerEmptyMenu", "savedRootMenu", "mixedFilesMenu", "diskFolderMenu", "memberMenu")

type menuNode struct {
	menuAction
	ID       int
	Children []menuNode
}

func menuTree(kind string, portable bool) []menuNode {
	var items []menuNode
	group := 0
	for i, k := range desktopMenuTypes {
		if k == kind {
			group = i
			break
		}
	}
	index := 0
	entry := func(key string) menuNode {
		act := menuActions[key]
		if !portable && key == "peek" {
			act = menuActions["quickLook"]
		}
		if portable && act.Op == "extract" {
			act.Key = ""
		}
		id := menuID(group, index)
		index++
		return menuNode{menuAction: act, ID: id}
	}
	appendTo := func(out *[]menuNode, keys ...string) {
		for _, key := range keys {
			if portable && (key == "paste" || key == "cutFiles") {
				continue
			}
			*out = append(*out, entry(key))
		}
	}
	add := func(keys ...string) { appendTo(&items, keys...) }
	sub := func(name, icon string, keys ...string) {
		n := menuNode{menuAction: menuAction{Label: name, Icon: icon}}
		appendTo(&n.Children, keys...)
		items = append(items, n)
	}
	selectMenu := func() { sub("选择项目", "select", "all", "invert", "none") }
	copyMenu := func() { add("copyFiles"); sub("复制文本", "text", "copyNames", "copyPaths") }
	properties := func(local bool) {
		if portable {
			return
		}
		add("", "properties")
		if local {
			add("moreShell")
		}
	}
	switch kind {
	case "memberMenu":
		add("openMember", "memberCopy", "", "memberProps")
		return items
	case "driveMenu":
		add("openTarget", "exploreTarget", "", "pinTarget", "copyTarget", "", "targetProps", "targetShell")
		return items
	case "computerMenu":
		add("openComputer", "exploreTarget", "", "pcProps")
		return items
	case "computerEmptyMenu":
		add("refreshDir", "exploreTarget", "", "pcProps")
		return items
	case "rootMenu", "savedRootMenu":
		add("switchRoot", "renameRoot", "closeRoot", "", "new", "open", "openFolderRoot")
		if kind == "savedRootMenu" {
			add("", "showTarget", "copyTarget", "targetProps", "targetShell")
		}
		return items
	case "shelfMenu":
		add("shelfHome", "shelfSettings")
		return items
	case "folderRootMenu":
		add("switchFolder", "removeFolderRoot", "", "new", "open", "openFolderRoot")
		if !portable {
			add("", "exploreTarget", "copyTarget", "targetProps", "targetShell")
		}
		return items
	case "treeMenu":
		add("new", "open", "openFolderRoot", "", "shelfSettings")
		return items
	case "localMenu", "localManyMenu", "mixedFilesMenu", "diskFolderMenu", "localEmptyMenu", "localFileMenu", "localPhotoMenu", "localPackageMenu":
		many := kind == "localManyMenu" || kind == "mixedFilesMenu"
		if kind == "localEmptyMenu" {
			add("up", "refreshDir", "paste", "pinFolder")
		} else {
			if kind == "diskFolderMenu" {
				add("openLocal", "pinTarget", "")
			} else if kind == "localMenu" {
				add("openLocal", "")
			} else if kind == "localFileMenu" || kind == "localPhotoMenu" || kind == "localPackageMenu" {
				add("openLocalFile", "chooseLocal")
				if kind == "localPackageMenu" {
					add("openAsArchive")
				}
				if kind == "localPhotoMenu" {
					add("photo")
				}
				add("")
			}
			if kind == "localManyMenu" {
				add("openSelected")
			}
			add("packSelection", "cutFiles", "copyFiles")
			if !many {
				add("rename")
			}
			if portable {
				sub("复制文本", "text", "copyNames", "localPaths")
			} else {
				add("pathsShortcut", "copyNames")
			}
		}
		if portable || kind == "localEmptyMenu" {
			add("", "systemFolder")
		} else {
			add("", "revealItems")
		}
		if portable || kind == "localEmptyMenu" {
			add("")
			selectMenu()
		}
		properties(true)
		return items
	case "programMenu":
		add("runProgram", "peek", "")
	case "archivesMenu":
		add("openArchive", "peek", "")
	case "foldersMenu":
		add("enter", "")
	case "photosMenu":
		add("external", "chooseViewer", "photo", "")
	case "filesMenu":
		add("editFile", "chooseEditor", "peek", "")
	case "sourceEmptyMenu":
		selectMenu()
		return items
	case "sourcesMenu", "sourceChildMenu":
		add("openLocal")
		copyMenu()
		add("rename")
		if kind == "sourcesMenu" {
			add("removeSources")
		}
		selectMenu()
		properties(false)
		return items
	case "emptyMenu":
		add("up", "", "insert", "insertDir", "paste", "", "unpackAll", "smart", "test", "")
		selectMenu()
		properties(false)
		return items
	case "galleryMenu":
		add("external", "chooseViewer", "extract", "")
		copyMenu()
		add("", "fit", "actual", "rotate", "", "list")
		properties(false)
		return items
	}
	add("extract", "smart", "")
	copyMenu()
	add("")
	if kind != "batchMenu" {
		add("rename")
	}
	if kind == "programMenu" || kind == "filesMenu" || kind == "photosMenu" || kind == "archivesMenu" {
		add("replace")
	}
	add("delete", "")
	selectMenu()
	properties(false)
	return items
}
func contextActions(kind string, portable bool) []menuAction {
	var actions []menuAction
	for _, n := range menuTree(kind, portable) {
		if len(n.Children) == 0 {
			actions = append(actions, n.menuAction)
			continue
		}
		for _, c := range n.Children {
			actions = append(actions, c.menuAction)
		}
	}
	return actions
}
func menuID(group, item int) int { return 100*(group+1) + item + 1 }
func nativeMenus() string {
	var out strings.Builder
	var render func(menuNode)
	render = func(n menuNode) {
		icon := `<div style="width:20px;height:20px;"/>`
		if n.Icon != "" {
			icon = "<!--@" + n.Icon + "-->"
		}
		if len(n.Children) > 0 {
			fmt.Fprintf(&out, "<menu>%s<label>%s</label>\n", icon, n.Label)
			for _, child := range n.Children {
				render(child)
			}
			out.WriteString("</menu>\n")
			return
		}
		if n.Op == "" {
			out.WriteString("<separator/>\n")
			return
		}
		if n.Op == "editFile" || n.Op == "external" || n.Op == "openLocalFile" {
			icon = `<img :src="openerIcon" width="20" height="20" object-fit="contain"/>`
			n.Label = "{{openerLabel}}"
		}
		conditional := ""
		if n.Op == "chooseEditor" || n.Op == "chooseViewer" || n.Op == "chooseLocal" {
			conditional = ` v-if="hasOpener"`
		}
		fmt.Fprintf(&out, `<menuitem id="%d"%s @click="doIt('%s')" shortcut="%s">%s<label>%s</label></menuitem>`+"\n", n.ID, conditional, n.Op, n.Key, icon, n.Label)
	}
	for _, kind := range desktopMenuTypes {
		fmt.Fprintf(&out, "<menu id=\"%s\">\n", kind)
		for _, n := range menuTree(kind, false) {
			render(n)
		}
		out.WriteString("</menu>\n")
	}
	return out.String()
}
func (a *app) menuFor(id int) string {
	if a.sources != nil {
		if id < 0 || id >= len(a.b.items) {
			return "sourceEmptyMenu"
		}
		if !a.selection[id] {
			a.act(command{Op: "select", Index: id})
		}
		if a.nav.dir != rootID {
			return "sourceChildMenu"
		}
		return "sourcesMenu"
	}
	if a.b == nil || id < 0 || id >= len(a.b.items) {
		if len(a.selection) > 0 {
			a.act(command{Op: "none"})
		}
		if a.b != nil && a.b.local {
			return "localEmptyMenu"
		}
		return "emptyMenu"
	}
	if !a.selection[id] {
		a.act(command{Op: "select", Index: id})
	}
	if len(a.selection) > 1 {
		if a.b.local {
			return "localManyMenu"
		}
		return "batchMenu"
	}
	a.anchor = id
	e := a.b.items[id]
	if a.b.local {
		if !e.dir && e.picture {
			return "localPhotoMenu"
		}
		if !e.dir && !nestedArchive(e.name) && archivePath(e.name) {
			return "localPackageMenu"
		}
		if !e.dir && !nestedArchive(e.name) && canChooseEditor(e.name) {
			return "localFileMenu"
		}
		return "localMenu"
	}
	if !e.dir && archiveProgram(e.name) {
		return "programMenu"
	}
	if !e.dir && nestedArchive(e.name) {
		return "archivesMenu"
	}
	if e.dir {
		return "foldersMenu"
	}
	if e.picture {
		return "photosMenu"
	}
	return "filesMenu"
}
func (a *app) actionSelection() map[int]bool {
	if a.v.Screen == "gallery" && a.b != nil && a.pos >= 0 && a.pos < len(a.b.photos) {
		return map[int]bool{a.b.photos[a.pos]: true}
	}
	return a.selection
}
func (a *app) selectedPaths() string { return a.copyText(false) }
func (a *app) copyText(base bool) string {
	selected := a.actionSelection()
	order := a.order
	if a.v.Screen == "gallery" {
		order = []int{a.b.photos[a.pos]}
	}
	var names []string
	for _, id := range order {
		if selected[id] {
			name := a.b.items[id].name
			if base {
				name = path.Base(name)
			} else if a.sources != nil {
				name = a.sources.paths[id]
			} else if a.b.local {
				name = filepath.Join(a.b.file, name)
			}
			names = append(names, name)
		}
	}
	return strings.Join(names, "\r\n")
}

type application struct {
	Name string
	Icon []byte
}

func (a *app) openerLabel(name string) string {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return a.translate("选择应用打开…")
	}
	if r := []rune(name); len(r) > 25 {
		name = string(r[:24]) + "…"
	}
	return fmt.Sprintf(a.translate("使用 %s 打开"), name)
}
