//go:build !portable

package main

import (
	"syscall"
	"unsafe"
)

func systemDark() bool {
	var key syscall.Handle
	err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, wide("Software\\Microsoft\\Windows\\CurrentVersion\\Themes\\Personalize"), 0, syscall.KEY_QUERY_VALUE, &key)
	if err != nil {
		return false
	}
	defer syscall.RegCloseKey(key)
	var v, kind uint32
	size := uint32(4)
	err = syscall.RegQueryValueEx(key, wide("AppsUseLightTheme"), nil, &kind, (*byte)(unsafe.Pointer(&v)), &size)
	return err == nil && kind == syscall.REG_DWORD && size == 4 && v == 0
}
func (p preferences) dark() bool { return p.Theme == 2 || p.Theme == 0 && systemDark() }

func clientAnimations() bool {
	var enabled int32
	// SPI_GETCLIENTAREAANIMATION respects the Windows accessibility setting.
	ok, _, _ := user.NewProc("SystemParametersInfoW").Call(0x1042, 0, uintptr(unsafe.Pointer(&enabled)), 0)
	return ok != 0 && enabled != 0
}

// Keep the custom non-client layout, but let DWM animate the prepared window.
func showMainWindow(ui uiCall, win, hwnd uintptr, win11 bool) {
	if win11 {
		const (
			gwlStyle                    = ^uintptr(15)
			wsPopup                     = 0x80000000
			wsCaption                   = 0x00c00000
			wsBorder                    = 0x00800000
			frameChanged                = 0x20 | 0x10 | 0x04 | 0x02 | 0x01
			dwmTransitionsForceDisabled = 3
			dwmWindowCornerPreference   = 33
			dwmCornerRound              = 2
		)
		// Core UI briefly uses a layered window to present its first frame.
		// A full WS_CAPTION leaves a legacy top-only clipping region behind.
		// Keep the resize frame and a plain border, and let DWM round all
		// four corners or square them when maximized or snapped.
		style, _, _ := user.NewProc("GetWindowLongW").Call(hwnd, gwlStyle)
		if style != 0 {
			user.NewProc("SetWindowLongW").Call(hwnd, gwlStyle, style&^(wsPopup|wsCaption)|wsBorder)
			user.NewProc("SetWindowPos").Call(hwnd, 0, 0, 0, 0, 0, frameChanged)
		}
		setDWM := syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
		corner := int32(dwmCornerRound)
		setDWM.Call(hwnd, dwmWindowCornerPreference, uintptr(unsafe.Pointer(&corner)), unsafe.Sizeof(corner))
		var disabled int32
		if !clientAnimations() {
			disabled = 1
		}
		setDWM.Call(hwnd, dwmTransitionsForceDisabled, uintptr(unsafe.Pointer(&disabled)), unsafe.Sizeof(disabled))
	}
	// ShowImmediate commits a complete first frame. Show would disable DWM
	// again and start a separate layered-window slide.
	if win11 || !clientAnimations() {
		ui("window_show_immediate", win)
	} else {
		ui("window_show", win)
	}
}

var hints = map[string]string{
	"findPreview": "查找与复制文字", "matchPrev": "上一处", "matchNext": "下一处", "closeFind": "关闭查找",
	"previousSheet": "上一工作表", "followingSheet": "下一工作表",
	"copyPreview": "复制选区，无选区时复制预览全文", "shelfRestore": "还原到系统剪切板", "shelfAdd": "放入文件或文件夹", "shelfOptions": "插件设置", "shelfDelete": "移除所选记录  Del", "sendStation": "放入文件中转站", "pluginScan": "刷新用量", "p1settings": "剪切板设置", "p2settings": "中转站设置", "addPlugin": "选择 JSON 插件清单", "p1Folder": "打开剪切板目录", "p2Folder": "打开中转站目录", "showEdits": "打开编辑副本", "tempScan": "刷新用量", "clearAlbums": "清理外部相册", "clearTransfers": "清理拖出副本",
	"removeSources": "从清单移除所选来源，保留原文件  Del", "chooseOutput": "选择保存位置和文件名", "destination": "保存位置和文件名", "jumpLocation": "转到路径  Ctrl+L", "cipherLevel": "文件名可见 · ≤ 120 MiB", "save": "保存压缩包  Ctrl+S", "openFolderRoot": "打开文件夹…", "newRoot": "独立压缩包  Ctrl+N", "readOnly": "只读 · 锁定内容和临时副本",
	"volume": "分卷大小", "zipStyle": "ZIP 分卷命名", "createFormat": "压缩格式", "createLevel": "压缩级别", "streamLevel": "压缩级别",
	"add": "添加文件或文件夹", "joinDraft": "加入清单",
	"pasteSource": "粘贴文件、图片或文字  Ctrl+V",
	"zipUsage":    "按解压后大小查看占用", "zipRoot": "压缩包根目录", "zipUp": "返回上一级目录", "zipPrev": "上一页", "zipNext": "下一页",
	"viewSmaller": "缩小", "viewLarger": "放大", "viewResetZoom": "重置缩放", "prevPreviewPage": "上一页", "nextPreviewPage": "下一页", "openPreview": "用默认程序打开", "viewMode": "视图与列设置", "cut": "剪切  Ctrl+X",
	"modernOn":     "Win11 新版菜单 · 可在「自定义菜单」调整位置",
	"shellOn":      "经典右键菜单 · Shift+F10",
	"addressBlank": "编辑路径  Ctrl+L / F4", "copyAddress": "复制当前路径  Ctrl+Shift+C", "goAddress": "转到路径  Enter", "pathParents": "上级目录列表",
	"newItem": "新建", "refreshDir": "刷新  F5", "systemFolder": "在系统文件管理器中打开", "packSelection": "压缩所选…",
	"insert": "添加文件", "insertDir": "添加文件夹", "paste": "粘贴文件  Ctrl+V", "delete": "删除所选项目", "review": "检查修改",
	"treeGrip": "拖动调整目录宽度 · 双击恢复默认", "previewGrip": "拖动调整预览宽度 · 双击恢复默认",
	"smart":      "智能解压到压缩包旁 · 单文件直接解出，单目录不套娃，重名自动编号",
	"treeSwitch": "显示 / 隐藏目录树", "previewSwitch": "显示 / 隐藏预览  Alt+P", "hidePreview": "收起预览", "collapse": "折叠全部",
	"historyBack": "后退  Alt+←", "historyNext": "前进  Alt+→",
	"up": "上一级  Backspace", "backDir": "后退  Alt+← · 鼠标侧键 1", "forwardDir": "前进  Alt+→ · 鼠标侧键 2",
	"pwdEye": "显示 / 隐藏密码", "secretEye": "显示 / 隐藏密码", "editInputEye": "显示 / 隐藏密码",
	"pickTemp": "选择临时解压根目录", "showTemp": "打开临时目录", "resetTemp": "恢复系统默认目录",
	"expandPeek": "快速查看  Space", "itemProperties": "属性  Alt+Enter", "copyDrive": "复制路径", "enterDrive": "打开驱动器  Enter", "lookClose": "关闭快速查看  Esc", "lookPrev": "上一项  ←", "lookNext": "下一项  →", "demoFit": "适应窗口", "demoActual": "预览原始比例", "demoSmaller": "缩小", "demoLarger": "放大", "demoReset": "重置", "peekFit": "适应窗口", "peekActual": "预览原始比例",
	"mediaSeek": "播放进度", "mediaVolume": "音量", "muteMedia": "静音 / 取消静音",
	"playMedia": "播放 / 暂停  Space", "restartMedia": "从头播放", "extract": "选择目标位置",

	"holdLock": "修改保留至退出，解锁可继续", "holdDraft": "修改保留至退出，解锁可继续", "renameItem": "重命名  F2", "pasteLocal": "粘贴文件  Ctrl+V", "copyFiles": "复制为文件  Ctrl+C", "invert": "反选  Ctrl+I", "dense": "紧凑行距", "clearSel": "取消选择  Esc", "clearSearch": "清空搜索",
	"paneNew": "新建标签页  Ctrl+T", "paneSplit": "分栏 / 解除分栏", "peerUpLeft": "上一级", "peerUpRight": "上一级", "peerUpTop": "上一级", "peerUpBottom": "上一级",
	"settings": "设置  Ctrl+,", "backSettings": "返回  Esc", "toDark": "深色模式", "toLight": "浅色模式", "home": "首页",
	"newTop": workspaceTitle, "managerTop": "返回资源管理器", "resume": "文件列表", "openTop": "打开  Ctrl+O", "quick": "就地解压",
	"togglePattern": "正则表达式 · 匹配文件名", "find": "搜索  Enter", "test": "测试压缩包", "all": "全选 / 取消选择", "previousPage": "上一页", "nextPage": "下一页",
	"back": "文件列表  Esc", "fit": "适应窗口", "rotate": "顺时针旋转 90°", "actual": "原始大小",
	"prev": "上一张  ←", "next": "下一张  →", "clear": "清理外部相册和拖出缓存", "reveal": "打开目录", "resetViewer": "系统默认",
	"pickViewer": "选择看图软件", "cancel": "取消任务", "gallerySettings": "设置  Ctrl+,", "restore": "恢复默认设置",
	"listDensity": "紧凑列表", "hidePacked": "隐藏压缩后大小", "passwordOpen": "使用密码打开",
}
