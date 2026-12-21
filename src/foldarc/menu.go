package main

import (
	"fmt"
	"path"
	"strings"
)

// Shared actions plus platform-specific Shell commands for the native UI.
type menuAction struct{ Op, Label, Icon, Key string }

var menuActions = map[string]menuAction{
	"unlockMenu":    {"toggleLock", "解锁编辑", "lock", ""},
	"trashLocal":    {"trashLocal", "移入回收站", "trash", "Del"},
	"binOpen":       {"binOpen", "打开回收站", "trash", ""},
	"binEmpty":      {"binEmpty", "清空回收站…", "trash", ""},
	"binProperties": {"binProperties", "回收站属性", "info", ""},
	"undoBin":       {"undoBin", "撤销删除", "back", "Ctrl+Z"},
	"deletePrefs":   {"deletePrefs", "删除设置", "gear", ""},
	"deleteLocal":   {"deleteLocal", "删除", "trash", "Del"},
	"deleteForever": {"deleteForever", "永久删除…", "trash", "Shift+Del"},
	"restoreClip":   {"shelfRestore", "还原到剪切板", "paste", "Ctrl+C"},
	"removeRecord":  {"shelfDelete", "移除记录…", "trash", "Del"},
	"addShelf":      {"shelfAdd", "放入文件或文件夹…", "plus", ""},
	"rootStation":   {"rootStation", "放入中转站", "station", ""},
	"rootHistory":   {"rootHistory", "加入剪切板历史", "paste", ""},
	"sendStation":   {"sendStation", "放入中转站", "station", ""},
	"joinDraft":     {"joinDraft", "加入清单", "plus", ""},
	"folderTab":     {"folderTab", "在新标签页中打开", "plus", ""},
	"tabNew":        {"tabNew", "新建标签页", "plus", "Ctrl+T"},
	"tabDuplicate":  {"tabDuplicate", "复制标签页", "copy", ""},
	"tabCopyPath":   {"tabCopyPath", "复制路径", "path", ""},
	"tabRight":      {"tabRight", "左右分栏", "grid", ""},
	"tabBottom":     {"tabBottom", "上下分栏", "grid", ""},
	"tabDetach":     {"tabDetach", "解除分栏", "list", ""},
	"tabKeep":       {"tabKeep", "关闭其他标签页", "close", ""},
	"tabClose":      {"tabClose", "关闭标签页", "close", ""},
	"pasteInto":     {"pasteInto", "粘贴到此文件夹", "paste", ""},
	"copyBranch":    {"copyBranch", "复制文件夹", "copy", ""},
	"windowTarget":  {"windowTarget", "在新窗口中打开", "app", ""},
	"linkLocation":  {"linkLocation", "打开目标位置", "compass", ""},
	"openShortcut":  {"enter", "打开快捷方式", "external", "Enter"},
	"openApp":       {"enter", "打开", "app", "Enter"},
	"packNow":       {"packNow", "快速压缩为 ZIP", "zip", ""},
	"packSeven":     {"packSeven", "快速压缩为 7Z", "zip", ""},
	"packEach":      {"packEach", "分别压缩为 ZIP", "zip", ""},
	"archiveSmart":  {"archiveSmart", "智能解压", "smart", ""},
	"archiveQuick":  {"archiveQuick", "解压到…", "extract", ""},
	"archiveTest":   {"archiveTest", "校验压缩包", "verify", ""},
	"newMenu":       {"contextNew", "新建…", "newCircle", ""},
	"viewMenu":      {"contextView", "视图…", "grid", ""},
	"sortName":      {"sortName", "名称", "file", ""},
	"sortDate":      {"sortDate", "修改时间", "restore", ""},
	"sortSize":      {"sortSize", "大小", "columns", ""},
	"sortType":      {"sortType", "类型", "list", ""},
	"sortAsc":       {"sortAsc", "升序", "up", ""},
	"sortDesc":      {"sortDesc", "降序", "down", ""},
	"addToBook":     {"pickSources", "添加文件或文件夹…", "plus", ""},
	"copyHere":      {"copyAddress", "复制当前路径", "path", ""},
	"folderPaste":   {"paste", "粘贴", "paste", "Ctrl+V"},
	"localCopy":     {"copyFiles", "复制", "copy", "Ctrl+C"},
	"workOpen":      {"open", "打开文件或文件夹…", "folder", "Ctrl+O"},
	"lookSource":    {"enter", "打开", "file", "Enter"},
	"archiveDrop":   {"delete", "从压缩包移除…", "trash", "Del"},

	"openMember":       {"openMember", "打开文件夹", "folder", ""},
	"memberProps":      {"memberProps", "属性", "info", ""},
	"memberCopy":       {"memberCopy", "复制包内路径", "path", ""},
	"quickLook":        {"peek", "快速查看", "expand", "Space"},
	"properties":       {"properties", "属性", "info", "Alt+Enter"},
	"shareFiles":       {"shareFiles", "分享", "external", ""},
	"moreShell":        {"moreShell", "显示完整系统菜单…", "more", "Shift+F10"},
	"openTarget":       {"openTarget", "打开", "folder", "Enter"},
	"openSystemRoot":   {"openTarget", "打开", systemRoot().icon, "Enter"},
	"exploreTarget":    {"exploreTarget", "在文件资源管理器中打开", "explorer", ""},
	"copyTarget":       {"copyTarget", "复制路径", "path", ""},
	"pinTarget":        {"pinTarget", "加入文件工作台", "adddir", ""},
	"targetProps":      {"targetProps", "属性", "info", "Alt+Enter"},
	"targetShell":      {"targetShell", "系统菜单", "more", "Shift+F10"},
	"rootProps":        {"targetProps", "系统属性", "info", "Alt+Enter"},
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
	"chooseLocal":   {"chooseLocal", "打开方式…", "app", ""},
	"openLocal":     {"enter", "打开文件夹", "folder", "Enter"},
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
var menuTypes = []string{"filesMenu", "foldersMenu", "photosMenu", "batchMenu", "emptyMenu", "galleryMenu", "archivesMenu", "localMenu", "localManyMenu", "localEmptyMenu", "programMenu", "localFileMenu", "localPhotoMenu", "sourcesMenu", "sourceChildMenu", "sourceEmptyMenu", "rootMenu", "treeMenu", "localPackageMenu", "folderRootMenu", "shelfMenu", "parentMenu"}

// Virtual locations and Windows Shell nodes have their own commands. Keep
// Windows verbs out of the browser frontend.
var desktopMenuTypes = append(append([]string(nil), menuTypes...), "driveMenu", "locationMenu", "locationGroupMenu", "rootLocationMenu", "rootBackgroundMenu", "savedRootMenu", "mixedFilesMenu", "diskFolderMenu", "memberMenu",
	"diskArchiveMenu", "diskLinkMenu", "diskProgramMenu", "diskOtherMenu", "binMenu", "treeFolderMenu", "treeSourceMenu", "workspaceEmptyMenu", "clipEmptyMenu", "stationEmptyMenu", "clipItemMenu", "stationItemMenu", "shelfChildMenu", "shelfChildManyMenu", "shelfManyMenu", "localGalleryMenu", "tabMenu")

type menuNode struct {
	menuAction
	ID       int
	Toolbar  bool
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
	properties := func() {
		if !portable {
			add("", "properties")
		}
	}
	sortMenu := func() {
		sub("排序", "sort", "sortName", "sortDate", "sortType", "sortSize", "", "sortAsc", "sortDesc")
	}
	// Keep frequent commands in stable positions. Put destination choices,
	// less common open verbs and system extensions one level down.
	toolbar := func() {
		paste := "folderPaste"
		if kind == "diskFolderMenu" {
			paste = "pasteInto"
		}
		for _, key := range []string{"cutFiles", "localCopy", paste, "rename", "shareFiles", "deleteLocal"} {
			command := entry(key)
			command.Toolbar = true
			items = append(items, command)
		}
		add("")
	}
	localFiles := func(many bool) {
		sub("复制路径或文件名", "path", "pathsShortcut", "copyNames")
		add("sendStation")
		if many {
			sub("压缩", "box", "packSelection", "packNow", "packSeven", "packEach", "joinDraft")
		} else {
			sub("压缩", "box", "packSelection", "packNow", "packSeven", "joinDraft")
		}
		add("properties")
		var other []string
		switch kind {
		case "diskFolderMenu":
			other = []string{"windowTarget", "pinTarget"}
		case "diskArchiveMenu":
			other = []string{"windowTarget"}
		}
		other = append(other, "revealItems", "deleteForever")
		sub("更多", "more", other...)
		sub("应用扩展", "more", "moreShell")
	}
	if kind == "parentMenu" {
		add("up")
		return items
	}
	if !portable {
		switch kind {
		case "tabMenu":
			add("tabNew", "tabDuplicate", "windowTarget", "tabCopyPath", "", "tabRight", "tabBottom", "tabDetach", "", "tabClose", "tabKeep")
			return items
		case "binMenu":
			add("binOpen", "undoBin", "", "binEmpty", "", "deletePrefs", "binProperties")
		case "workspaceEmptyMenu":
			add("new", "workOpen", "openFolderRoot", "", "shelfSettings")
		case "treeSourceMenu":
			add("exploreTarget", "copyTarget", "targetProps")
		case "treeFolderMenu":
			add("openTarget", "folderTab", "windowTarget", "pinTarget", "", "copyBranch", "copyTarget", "pasteInto", "", "targetProps")
			sub("更多", "more", "exploreTarget", "targetShell")
		case "localEmptyMenu":
			toolbar()
			add("newMenu", "undoBin", "", "viewMenu")
			sortMenu()
			add("refreshDir")
			selectMenu()
			add("", "properties")
			add("copyHere", "pinFolder", "systemFolder", "")
			sub("应用扩展", "more", "moreShell")
		case "clipEmptyMenu", "stationEmptyMenu":
			if kind == "stationEmptyMenu" {
				add("addShelf", "folderPaste", "")
			}
			add("viewMenu")
			sortMenu()
			add("refreshDir")
			selectMenu()
			add("", "shelfSettings")
		case "clipItemMenu", "stationItemMenu", "shelfManyMenu", "shelfChildMenu", "shelfChildManyMenu":
			if kind == "clipItemMenu" {
				add("restoreClip")
			}
			if kind != "shelfManyMenu" && kind != "shelfChildManyMenu" {
				add("lookSource", "peek", "rename")
			}
			add("localCopy")
			sub("复制路径或文件名", "path", "pathsShortcut", "copyNames")
			add("revealItems", "sendStation")
			sub("压缩", "box", "packSelection", "joinDraft")
			if kind != "shelfChildMenu" && kind != "shelfChildManyMenu" {
				add("", "removeRecord")
			}
			add("properties")
		case "localPhotoMenu", "localFileMenu", "localPackageMenu", "localMenu", "diskFolderMenu", "localManyMenu", "mixedFilesMenu", "diskArchiveMenu", "diskLinkMenu", "diskProgramMenu", "diskOtherMenu":
			many := kind == "localManyMenu" || kind == "mixedFilesMenu"
			toolbar()
			if !many && kind != "diskFolderMenu" {
				add("chooseLocal")
			}
			switch kind {
			case "diskFolderMenu":
				add("openLocal", "folderTab", "")
			case "diskArchiveMenu":
				add("openArchive", "archiveSmart", "archiveQuick", "archiveTest", "")
			case "localPhotoMenu", "localFileMenu", "localPackageMenu":
				add("openLocalFile")
				if kind == "localPackageMenu" {
					add("openAsArchive")
				} else if kind == "localPhotoMenu" {
					add("photo")
				} else {
					add("peek")
				}
				add("")
			case "diskLinkMenu":
				add("openShortcut", "linkLocation", "")
			case "diskProgramMenu":
				add("openApp", "")
			case "diskOtherMenu":
				add("peek", "")
			case "localManyMenu":
				add("openSelected", "")
			case "localMenu":
				add("openLocal", "")
			}
			localFiles(many)
		case "localGalleryMenu":
			add("list", "external", "", "localCopy", "rotate")
			sub("查看", "picture", "fit", "actual")
			add("properties")
			sub("更多", "more", "chooseViewer", "pathsShortcut", "revealItems", "", "moreShell")
		}
		if len(items) > 0 {
			return items
		}
	}
	switch kind {
	case "memberMenu":
		add("openMember", "memberCopy", "", "memberProps")
		return items
	case "locationMenu":
		add("openTarget", "copyTarget")
		return items
	case "locationGroupMenu":
		add("copyTarget")
		return items
	case "driveMenu":
		add("openTarget", "folderTab", "windowTarget", "pinTarget", "", "copyTarget", "pasteInto", "", "targetProps")
		sub("更多", "more", "exploreTarget", "targetShell")
		return items
	case "rootLocationMenu":
		add("openSystemRoot", "exploreTarget", "", "rootProps")
		return items
	case "rootBackgroundMenu":
		add("refreshDir", "exploreTarget", "binOpen", "", "rootProps")
		return items
	case "rootMenu", "savedRootMenu":
		add("switchRoot", "renameRoot", "closeRoot", "")
		if kind == "savedRootMenu" || portable {
			add("rootStation", "rootHistory")
		}
		sub("文件工作台", "box", "new", "open", "openFolderRoot")
		if kind == "savedRootMenu" {
			add("copyTarget", "targetProps")
			sub("更多", "more", "windowTarget", "showTarget", "targetShell")
		}
		return items
	case "shelfMenu":
		add("shelfHome", "shelfSettings")
		return items
	case "folderRootMenu":
		add("switchFolder", "removeFolderRoot", "")
		sub("文件工作台", "box", "new", "open", "openFolderRoot")
		if !portable {
			add("copyTarget", "targetProps")
			sub("更多", "more", "windowTarget", "exploreTarget", "targetShell")
		}
		return items
	case "treeMenu":
		add("new", "open", "openFolderRoot", "", "shelfSettings")
		return items
	case "localMenu", "localManyMenu", "localEmptyMenu", "localFileMenu", "localPhotoMenu", "localPackageMenu":
		// Browser frontend can only offer its own portable actions.
		if kind == "localEmptyMenu" {
			add("newMenu", "viewMenu", "refreshDir", "pinFolder", "binOpen")
		} else {
			switch kind {
			case "localManyMenu":
				add("openSelected")
			case "localMenu":
				add("openLocal")
			default:
				add("openLocalFile", "chooseLocal")
				if kind == "localPhotoMenu" {
					add("photo")
				}
				if kind == "localPackageMenu" {
					add("openAsArchive")
				}
			}
			add("", "localCopy")
			if kind != "localManyMenu" {
				add("rename")
			}
			add("trashLocal", "packSelection")
			sub("复制文本", "text", "copyNames", "localPaths")
		}
		add("", "systemFolder")
		if kind == "localEmptyMenu" {
			selectMenu()
		}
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
		if !portable {
			add("unlockMenu", "addToBook", "folderPaste", "newMenu", "", "viewMenu")
			sortMenu()
		}
		selectMenu()
		return items
	case "sourcesMenu", "sourceChildMenu":
		if !portable {
			add("lookSource", "peek", "localCopy", "unlockMenu")
		} else {
			add("openLocal", "copyFiles")
		}
		add("rename")
		if kind == "sourcesMenu" {
			add("removeSources")
		}
		sub("复制文本", "text", "copyNames", "copyPaths")
		selectMenu()
		properties()
		return items
	case "emptyMenu":
		if portable {
			add("up", "", "insert", "insertDir", "paste", "", "unpackAll", "smart", "test", "")
		} else {
			add("unlockMenu", "addToBook", "newMenu", "folderPaste", "viewMenu")
			sortMenu()
			sub("解压", "extract", "unpackAll", "smart", "test")
		}
		selectMenu()
		properties()
		return items
	case "galleryMenu":
		if !portable {
			add("list", "external", "extract", "localCopy", "rotate")
			sub("查看", "picture", "fit", "actual")
			add("properties")
			sub("更多", "more", "chooseViewer", "copyPaths", "copyNames")
			return items
		}
		add("external", "chooseViewer", "extract", "")
		copyMenu()
		add("", "fit", "actual", "rotate", "", "list")
		properties()
		return items
	}
	if !portable {
		add("extract", "localCopy", "unlockMenu")
		if kind != "batchMenu" {
			add("rename")
		}
		if kind != "batchMenu" && kind != "foldersMenu" {
			add("replace")
		}
		add("archiveDrop", "")
		sub("更多", "more", "copyPaths", "copyNames", "sendStation", "smart")
		add("properties")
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
	properties()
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
		switch n.Op {
		case "enter":
			conditional = ` v-if="menuEnabled.enter"`
		case "toggleLock":
			conditional = ` v-if="v.TabID&&v.ReadOnly&&!v.FixedLock"`
		case "none", "peek", "rename":
			conditional = ` v-if="menuEnabled.` + n.Op + `"`
		case "replace", "delete", "removeSources", "pickSources", "contextNew":
			conditional = ` v-if="!v.ReadOnly"`
		case "deleteForever":
			conditional = ` v-if="cfg.DeleteMode!=2"`
		case "joinDraft":
			conditional = ` v-if="v.HasDraft"`
		case "rootStation":
			conditional = ` v-if="v.CanStoreFiles"`
		case "rootHistory":
			conditional = ` v-if="v.CanRecordPaths"`
		case "sendStation":
			conditional = ` v-if="v.CanStoreFiles&&!(v.Shelf>=2)"`
		case "moreShell":
			conditional = ` data-providers="true"`
		case "undoBin":
			conditional = ` v-if="canUndoRemoval"`
		case "deleteLocal":
			n.Label = "{{deleteLabel}}"
		}
		if n.Op == "chooseEditor" || n.Op == "chooseViewer" {
			conditional = ` v-if="hasOpener"`
		}
		if n.Toolbar {
			// A disabled action keeps its slot. Dynamic hints use bound attributes,
			// since menu attributes are not interpolated text nodes.
			title := "title"
			if n.Op == "deleteLocal" {
				title, n.Label = ":title", "deleteLabel"
			}
			fmt.Fprintf(&out, `<menuitem id="%d" data-toolbar="true" %s="%s" :enabled="menuEnabled.%s" @click="doIt('%s')"><div class="menuActionCell">%s</div></menuitem>`+"\n", n.ID, title, n.Label, n.Op, n.Op, icon)
			return
		}
		shortcut := `shortcut="` + n.Key + `"`
		if n.Op == "deleteForever" || n.Op == "deleteLocal" {
			shortcut = `:shortcut="cfg.DisableDeleteKeys?'':'` + n.Key + `'"`
		}
		fmt.Fprintf(&out, `<menuitem id="%d"%s :enabled="menuEnabled.%s" @click="doIt('%s')" %s>%s<label>%s</label></menuitem>`+"\n", n.ID, conditional, n.Op, n.Op, shortcut, icon, n.Label)
	}
	for _, kind := range desktopMenuTypes {
		fmt.Fprintf(&out, "<menu id=\"%s\" defer-items=\"true\">\n", kind)
		for _, n := range menuTree(kind, false) {
			render(n)
		}
		out.WriteString("</menu>\n")
	}
	return out.String()
}
func (a *app) menuFor(id int) string {
	if a.sources != nil {
		if a.b == nil || id < 0 || id >= len(a.b.items) {
			if len(a.selection) > 0 {
				a.act(command{Op: "none"})
			}
			return "sourceEmptyMenu"
		}
		if !a.selection[id] {
			a.act(command{Op: "select", Index: id})
		}
		a.anchor = id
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
				name = a.checkedLocal(name)
				if name == "" {
					return ""
				}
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
