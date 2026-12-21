//go:build !portable

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"foldarc/src/ui"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const useBGRA = true

var markup = ui.Desktop

var brandPNG = ui.Icon
var captionPNG = ui.Caption

func cstr(s string) *byte { p, _ := syscall.BytePtrFromString(s); return p }
func readC(p *byte) []byte {
	if p == nil {
		return nil
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return unsafe.Slice(p, n)
}
func desktop(a *app) error {
	return runDesktop(a, nil, false)
}

// ready runs once on the owning thread after initial layout. This keeps
// desktop benchmarks on the actual input, binding and paint paths.
func runDesktop(a *app, ready func(*listMouse), hidden bool) error {
	dir, _ := os.Executable()
	lib, err := syscall.LoadDLL(filepath.Join(filepath.Dir(dir), "core-ui.dll"))
	if err != nil {
		return err
	}
	bindLocations(lib)
	calls := map[string]*syscall.Proc{}
	// Older / incomplete portable installs may still have an incompatible DLL.
	// Report that at startup before binding any new text or controls.
	for _, name := range []string{"page_load_language_string", "page_set_locale", "text_area_set_text", "text_area_set_selection",
		"foldarc_keyboard", "foldarc_scope", "foldarc_share", "foldarc_details", "foldarc_tab_attach", "foldarc_tab_preview", "foldarc_tab_remember", "foldarc_tab_offer", "foldarc_tab_take", "foldarc_tab_child", "foldarc_tab_reply", "foldarc_tab_confirm"} {
		p, e := lib.FindProc("ui_" + name)
		if e != nil {
			return fmt.Errorf("core-ui.dll 与当前叠卷版本不匹配，请完整解压或重新安装：%w", e)
		}
		calls[name] = p
	}
	ui := func(name string, args ...uintptr) uintptr {
		p := calls[name]
		if p == nil {
			p = lib.MustFindProc("ui_" + name)
			calls[name] = p
		}
		v, _, _ := p.Call(args...)
		return v
	}
	dark := a.cfg.dark()
	var mode uintptr = 1
	if dark {
		mode = 0
	}
	if int32(ui("init_with_theme", mode)) != 0 {
		return errors.New("Core UI 初始化失败")
	}
	defer ui("shutdown")
	accent := ""
	refreshAccent := func() {
		color := systemAccent()
		if accent == color {
			return
		}
		accent = color
		p := cstr(color)
		ui("theme_set_accent_hex", uintptr(unsafe.Pointer(p)))
		runtime.KeepAlive(p)
	}
	refreshAccent()
	assets := &desktopAssets{ui: ui}
	stopWarm := assets.warmIcons(a)
	defer stopWarm()
	assets.update(&a.tiles)
	defer assets.clear()
	defer func() {
		if assets.stopIcons != nil {
			assets.stopIcons()
		}
	}()
	rounded := systemRoundedCorners()
	template, words := bindNativeLabels(nativeMarkup(windowLayout(markup, rounded)))
	src := cstr(template)
	page := ui("page_load_string", uintptr(unsafe.Pointer(src)))
	runtime.KeepAlive(src)
	if page == 0 {
		return errors.New("Core UI 页面加载失败")
	}
	defer ui("page_destroy", page)
	applyLocale := nativeLocale(ui, page, words)
	applyLocale(a)
	// Newer renderers accept the original JSON directly and can reuse
	// immutable list slots. Preserve the ordinary bridge for older builds.
	fastJSON, _ := lib.FindProc("ui_foldarc_set_json")
	if fastJSON != nil {
		calls["foldarc_set_json"] = fastJSON
	}
	send := func(field string, val any, sparse uintptr) bool {
		key := cstr(field)
		js, err := json.Marshal(val)
		if err != nil {
			return false
		}
		js = append(js, 0)
		var result uintptr
		if fastJSON != nil {
			result = ui("foldarc_set_json", page, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&js[0])), sparse)
		} else {
			result = ui("page_set_json", page, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&js[0])))
		}
		runtime.KeepAlive(js)
		runtime.KeepAlive(key)
		return int32(result) == 0
	}
	set := func(field string, val any) {
		send(field, val, 0)
	}
	regions := regionSink{set: set}
	if fastJSON != nil {
		regions.patch = func(field string, val any) bool { return send(field, val, 1) }
	}
	setLevel := func() {
		set("level", a.cfg.Level)
		// TAR.GZ and TAR.ZST do not provide ZIP's store-only option.
		level := a.cfg.Level
		if level == 3 {
			level = 0
		}
		set("streamLevel", level)
	}
	// Bind only non-sensitive form fields to a draft. Mouse side buttons and
	// keyboard shortcuts bypass doIt(), so watch the fields themselves.
	var bound *creationOptions
	var displayedOutput, outputTip, saveSecret string
	// Passwords live only in this window. Never serialize them in the view,
	// the navigation history or preferences, or carry them over after saving.
	secrets := map[*sourceDraft]string{}
	var formOwner *sourceDraft
	bindCreation := func(opt *creationOptions) {
		var owner *sourceDraft
		if t := a.activeTab(); t != nil && opt != nil {
			owner = t.form
		}
		for d := range secrets {
			if d.tab.form != d || a.tab(d.tab.id) == nil {
				delete(secrets, d)
			}
		}
		if owner != formOwner {
			bound = nil
			formOwner = owner
			saveSecret = secrets[owner]
			set("secret", saveSecret)
		}
		if opt != nil && displayedOutput != opt.Destination {
			displayedOutput = opt.Destination
			old := bound
			bound = nil
			set("destination", displayedOutput)
			bound = old
		}
		if bound == opt {
			return
		}
		bound = nil
		if opt != nil {
			set("fmt", formatPosition(opt.Format))
			set("level", opt.Level)
			set("streamLevel", opt.StreamLevel)
			set("volume", opt.Volume)
			set("volumeSize", opt.VolumeSize)
			set("zipStyle", opt.ZipStyle)
			set("rarMode", opt.RarMode)
		}
		bound = opt
	}
	formWatch := syscall.NewCallback(func(_ uintptr, name, value *byte, _ uintptr) uintptr {
		if bound == nil {
			return 0
		}
		data := readC(value)
		d := a.activeTab()
		if d == nil || bound != &d.form.options || a.v.ReadOnly {
			return 0
		}
		prior := *bound
		defer func() {
			if *bound != prior {
				a.treeRows()
				a.revision++
			}
		}()
		switch string(readC(name)) {
		case "secret":
			if json.Unmarshal(data, &saveSecret) == nil {
				if saveSecret == "" {
					delete(secrets, formOwner)
				} else {
					secrets[formOwner] = saveSecret
				}
				if d.hasSecret != (saveSecret != "") {
					d.hasSecret = saveSecret != ""
					a.treeRows()
					a.revision++
				}
			}
		case "fmt":
			var i int
			if json.Unmarshal(data, &i) == nil && i >= 0 && i < len(formatOrder) {
				if bound == &d.form.options {
					d.form.changeFormat(formatOrder[i])
					a.revision++
				}
			}
		case "destination":
			if json.Unmarshal(data, &bound.Destination) == nil {
				if bound == &d.form.options && bound.Destination != displayedOutput {
					d.form.pinned = true
				}
				displayedOutput = bound.Destination
			}
		case "level":
			json.Unmarshal(data, &bound.Level)
		case "streamLevel":
			json.Unmarshal(data, &bound.StreamLevel)
		case "volume":
			json.Unmarshal(data, &bound.Volume)
		case "volumeSize":
			json.Unmarshal(data, &bound.VolumeSize)
		case "zipStyle":
			json.Unmarshal(data, &bound.ZipStyle)
		case "rarMode":
			json.Unmarshal(data, &bound.RarMode)
		}
		return 0
	})
	for _, name := range []string{"secret", "destination", "fmt", "level", "streamLevel", "volume", "volumeSize", "zipStyle", "rarMode"} {
		field := cstr(name)
		ui("page_watch", page, uintptr(unsafe.Pointer(field)), formWatch, 0)
		runtime.KeepAlive(field)
	}
	var prevCfg preferences
	lastMode := time.Now()
	var win uintptr
	transition, _ := lib.FindProc("ui_foldarc_theme_switch")
	applyTheme := func(force bool) {
		isDark := a.cfg.dark()
		if !force && isDark == dark {
			return
		}
		dark = isDark
		mode = 1
		if dark {
			mode = 0
		}
		if !force && transition != nil && clientAnimations() {
			transition.Call(win, page, mode)
		} else {
			ui("theme_set_mode", mode)
			set("night", dark)
		}
	}
	setup := func(force bool) {
		if force || prevCfg != a.cfg {
			if force {
				applyTheme(true)
			}
			if force || prevCfg.Format != a.cfg.Format {
				if bound == nil {
					set("fmt", formatPosition(a.cfg.Format))
				}
				set("defaultFmt", formatPosition(a.cfg.Format))
			}
			if bound == nil && (force || prevCfg.Level != a.cfg.Level) {
				setLevel()
			}
			set("cfg", a.cfg)
			var shown [6]bool
			for i := range shown {
				shown[i] = a.cfg.visibleColumn(i)
			}
			set("shownCols", shown)
			prevCfg = a.cfg
		}
	}
	// Materialize the repeated rows before Core UI applies the initial palette.
	installed := installedHere()
	set("installed", installed)
	set("about", a.aboutPage())
	setup(true)
	lastDialog := 0
	var dialogInput uintptr
	var revealed string
	var maskPasswords = func() {}
	lastPageNumber, lastPageCount := 0, 0
	var plainControl, noticeControl uintptr
	var lastNotice string
	var lastPlain string
	var lastTextSerial uint64
	var mouse *listMouse
	var fileRows fileWindow
	var treeRows repeatedRegion[nodeView]
	var previewLines repeatedRegion[previewLine]
	inSettings := false
	detailsPath := "\x00"
	var lastPanes paneView
	var resetPeer bool
	push := func() {
		focus := false
		if d := a.v.Dialog; d != nil && d.ID != lastDialog {
			maskPasswords()
			lastDialog = d.ID
			if dialogInput != 0 {
				mask := uintptr(0)
				if d.Secret {
					mask = 1
				}
				ui("text_input_set_password", dialogInput, mask)
			}
			set("newName", d.Name)
			focus = d.Input
		} else if d == nil && lastDialog != 0 {
			maskPasswords()
			lastDialog = 0
			set("newName", "")
		}
		v := a.present()
		if v.Failed && a.failureDetail != "" {
			v.FailureMessage, _ = shortCrumb(v.FailureMessage, 286)
		}
		model := a.paneModel()
		assets.decoratePanes(a, &v, &model)
		if mouse != nil {
			mouse.rememberTab(&lastPanes, &model)
			v = mouse.folderView(v)
		}
		if mouse != nil {
			d := a.peek.data
			if !v.listing() || a.previewHidden() || d != nil && d.Serial != v.Preview.Serial {
				d = nil
			}
			if mouse.reading != nil && (d == nil || mouse.reading.serial != d.Serial) {
				mouse.closeReading()
			}
			set("canRead", d.readable())
			set("prevSheet", d.adjacentSheet(false))
			set("nextSheet", d.adjacentSheet(true))
		}
		// Keep selection and scrolling intact on unrelated state updates.
		plain := v.Preview.Plain
		if !v.Preview.Selectable || a.previewHidden() || !v.listing() {
			plain = ""
		}
		v.Preview.Plain = ""
		if v.Preview.Selectable {
			v.Preview.Lines = nil
		}
		// Keep large license texts out of the UI script and preserve selection
		// on theme, layout and background updates.
		notice := ""
		if page := v.About; page != nil {
			notice, page.Text = page.Text, ""
			set("about", page)
			v.About = nil
		}
		// Commit all viewport data synchronously, before the single update
		// that publishes the page. Keep a hover mark attached to the ID
		// across slot reuse, never to the old viewport position.
		treeRows.publish("treeRows", v.Tree, regions)
		previewLines.publish("previewLines", v.Preview.Lines, regions)
		v.markSearchRows(false)
		v.Rows = fileRows.project(v.Rows, v.listing() && !v.Collection)
		if !slices.Equal(fileRows.previous, v.Rows) {
			if mouse != nil {
				mouse.paintHover(mouse.hoverFile, outsideRows)
			}
			fileRows.publish("fileRows", v.Rows, regions)
			if mouse != nil {
				mouse.paintHover(outsideRows, mouse.hoverFile)
			}
		}
		v.Tree, v.Rows, v.Preview.Lines = nil, nil, nil
		if lastPanes.Items == nil || model.changed(&lastPanes) {
			if model.Split && (!lastPanes.Split || model.Stacked != lastPanes.Stacked || model.PeerLeft != lastPanes.PeerLeft || model.PeerPage != lastPanes.PeerPage || model.PeerTitle != lastPanes.PeerTitle) {
				resetPeer = true
			}
			set("panes", model)
			lastPanes = model
		}
		set("v", v)
		var target string
		if v.listing() && !inSettings && !a.previewHidden() && v.Local && !v.Collection && v.Shelf == 0 && v.Selected == 1 {
			if files := a.shellPaths(); len(files) == 1 {
				target = files[0]
			}
		}
		if target != detailsPath {
			ptr := wide(target)
			ui("foldarc_details", win, page, uintptr(unsafe.Pointer(ptr)))
			runtime.KeepAlive(ptr)
			detailsPath = target
		}
		if noticeControl != 0 && notice != lastNotice {
			ptr := wide(notice)
			ui("text_area_set_text", noticeControl, uintptr(unsafe.Pointer(ptr)))
			runtime.KeepAlive(ptr)
			ui("text_area_set_selection", noticeControl, 0, 0)
			lastNotice = notice
		}
		if plainControl != 0 && (lastPlain != plain || plain != "" && lastTextSerial != v.Preview.Serial) {
			ptr := wide(plain)
			ui("text_area_set_text", plainControl, uintptr(unsafe.Pointer(ptr)))
			runtime.KeepAlive(ptr)
			ui("text_area_set_selection", plainControl, 0, 0)
			lastPlain, lastTextSerial = plain, v.Preview.Serial
		}
		if v.Preview.Page != lastPageNumber || v.Preview.Pages != lastPageCount {
			lastPageNumber, lastPageCount = v.Preview.Page, v.Preview.Pages
			set("pageDraft", fmt.Sprint(lastPageNumber))
		}
		if focus && dialogInput != 0 {
			ui("window_relayout", win)
			ui("window_focus_widget", win, dialogInput)
			if d := a.v.Dialog; d != nil && d.Name != "" && !d.Secret {
				ui("text_input_select_all", dialogInput)
			}
		}
	}
	push()
	win = ui("page_prepare_window", page, 0)
	if win == 0 {
		return errors.New("无法创建窗口")
	}
	owner = ui("window_hwnd", win)
	hinst, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	// Use the optically adjusted small sizes for the shell at each DPI.
	dpi, _, _ := user.NewProc("GetDpiForWindow").Call(owner)
	for slot, size := range []uintptr{16, 32} {
		pixels := (size*max(96, dpi) + 48) / 96
		icon, _, _ := user.NewProc("LoadImageW").Call(hinst, 1, 1, pixels, pixels, 0)
		if icon != 0 {
			user.NewProc("SendMessageW").Call(owner, 128, uintptr(slot), icon)
			defer user.NewProc("DestroyIcon").Call(icon)
		}
	}
	root := ui("page_root", page)
	// Only fixed template slots can be retained. Repeated rows and menu
	// widgets may be recreated by a reactive update.
	stable := map[string]uintptr{}
	find := func(id string) uintptr {
		if w := stable[id]; w != 0 {
			return w
		}
		p := cstr(id)
		w := ui("widget_find_by_id", root, uintptr(unsafe.Pointer(p)))
		runtime.KeepAlive(p)
		switch id {
		case "tableHead", "parentRow", "parentTile", "driveScroll", "listBody", "caption", "newTop", "managerTop", "grid", "paneArea", "splitLeft", "splitRight", "splitTop", "splitBottom", "peerTop", "peerBottom", "peerLeft", "peerRight", "browser", "inspector", "directory", "mediaHost", "crumbSpace", "addressBlank", "address", "addressSlot", "destination", "destinationSlot", "pwd", "pwdSlot", "query", "secret", "secretSlot", "treeScroll", "previewScroll", "topGap", "endGap":
			stable[id] = w
		}
		return w
	}
	noticeControl = find("noticeBody")
	ui("text_area_set_read_only", noticeControl, 1)
	plainControl = find("plainPreview")
	ui("text_area_set_read_only", plainControl, 1)
	ui("text_area_set_read_only", find("readBody"), 1)
	dialogInput = find("editInput")
	maskPasswords = func() {
		if revealed == "" {
			return
		}
		ui("text_input_set_password", find(revealed), 1)
		revealed = ""
		set("revealed", "")
		ui("window_invalidate", win)
	}
	var commands []command
	// Post one UI-thread wake-up per burst. A command must run after the
	// native input callback returns, without waiting for the polling timer.
	var pending atomic.Bool
	post := user.NewProc("PostMessageW")
	hwnd := owner
	a.wake = func() {
		if pending.CompareAndSwap(false, true) {
			if ok, _, _ := post.Call(hwnd, wakeInput, 0, 0); ok == 0 {
				pending.Store(false)
			}
		}
	}
	enqueue := func(c command) {
		commands = append(commands, c)
		if c.Op != "seekMedia" && c.Op != "volumeMedia" && c.Op != "search" {
			a.wake()
		}
	}

	refreshMenus := false
	bar := find("caption")
	// Core UI defaults to the large EXE artwork even on a 20 DIP title bar.
	if im, err := decodePhoto(captionPNG); err == nil {
		f := takeDecodedPreview(im)
		ui("titlebar_set_icon_pixels", bar, uintptr(unsafe.Pointer(&f.pixels[0])), uintptr(f.w), uintptr(f.h))
		runtime.KeepAlive(f)
	}
	// The browser owns the caption. An inspector only changes the content below it.
	renderCaption := installCaption(ui, win, bar, find("tabViewport"), enqueue)
	syncCaption := func() {
		renderCaption(a, dark, inSettings, lastPanes.Open && !inSettings && (mouse == nil || !mouse.finder.Pane), mouse != nil && mouse.captionOpen)
	}
	syncCaption()
	mouse, mouseErr := installListMouse(a, ui, win, find, func() bool { return !inSettings && !a.v.Busy && a.v.Dialog == nil && a.v.listing() }, enqueue)
	if mouseErr != nil {
		return mouseErr
	}
	defer mouse.input.release()
	mouse.page = page
	mouse.setField = set
	mouse.captionChanged = syncCaption
	defer mouse.finder.halt()
	mouse.installViewPicker()
	mouse.installHomeGlow(rounded)
	mouse.installScrollLayer()
	// Portable folders can still contain an older compatible Core UI.
	// In that case keep using the UIX bindings and regular widget lookup.
	hover, _ := lib.FindProc("ui_foldarc_row_hover")
	childRect, _ := lib.FindProc("ui_foldarc_child_rect")
	if hover != nil && childRect != nil && mouse.glide.steady != 0 {
		calls["foldarc_row_hover"] = hover
		calls["foldarc_child_rect"] = childRect
		mouse.fastRows = true
	}
	mouse.assets = assets
	mouse.installAddress()
	mouse.creating = func() bool { return !inSettings && !a.v.Busy && a.v.Dialog == nil && a.v.Options != nil }
	for _, id := range []string{"secret", "volumeSize", "destination"} {
		input := find(id)
		ui("widget_on_focus", input, syscall.NewCallback(func(_, _ uintptr) uintptr {
			mouse.sourceInput = input
			if id == "volumeSize" && mouse.volumeOpen {
				enqueue(command{Op: "setVolume", Index: 6})
			}
			return 0
		}), 0)
		ui("widget_on_blur", input, syscall.NewCallback(func(_, _ uintptr) uintptr {
			if mouse.sourceInput == input {
				mouse.sourceInput = 0
			}
			return 0
		}), 0)
	}
	mouse.gallery = func() bool { return !inSettings && !a.v.Busy && a.v.Dialog == nil && a.v.Screen == "gallery" }
	mouse.menus = make(map[string]uintptr)
	for _, name := range append(desktopMenuTypes, "editPopup") {
		menuName := cstr(name)
		mouse.menus[name] = ui("page_menu", page, uintptr(unsafe.Pointer(menuName)))
		runtime.KeepAlive(menuName)
	}
	setHints := func() {
		for id, tip := range hints {
			if w := find(id); w != 0 {
				t := wide(a.translate(tip))
				ui("widget_set_tooltip", w, uintptr(unsafe.Pointer(t)))
				runtime.KeepAlive(t)
			}
		}
	}
	setHints()
	canvas := find("canvas")
	peekCanvas := find("peekCanvas")
	ui("gh_img_view_set_shadow", peekCanvas, 0)
	ui("gh_img_view_set_wheel_zoom_enabled", peekCanvas, 0)
	ui("gh_img_view_set_wheel_zoom_enabled", canvas, 0)
	ui("gh_img_view_set_wheel_zoom_smooth_ms", peekCanvas, 0x42b40000)
	var lastPeekRect bounds
	var lastPage *previewData
	player := mediaPlayer{level: 75}
	defer player.close()
	var hosted previewWindow
	hosted.proc, _ = lib.FindProc("ui_foldarc_host_preview")
	defer hosted.stop(set)
	var previewSerial uint64
	var playing bool

	resetScroll := false
	ui("text_input_set_password", find("pwd"), 1)
	ui("text_input_set_password", find("secret"), 1)
	ui("gh_img_view_set_shadow", canvas, 0)
	ui("gh_img_view_set_wheel_zoom_smooth_ms", canvas, 0x42b40000)

	showSettings := func(on bool) {
		maskPasswords()
		inSettings = on
		mouse.hoverSettings(-1, -1)
		// The view carries both Settings and Screen. Only the single set("v")
		// in push publishes visibility, never a separate hide before loading.
		if on {
			set("tab", max(0, a.v.Settings-1))
			refreshMenus = a.v.Settings == 2
		} else {
			set("password", "")
		}
		ui("window_relayout", win)
	}
	var drops []string
	var dropCtrl, dropShift bool
	watch := syscall.NewCallback(func(_ uintptr, _ *byte, js *byte, _ uintptr) uintptr {
		var c command
		if json.Unmarshal(readC(js), &c) == nil && c.Op != "" {
			enqueue(c)
		}
		return 0
	})
	action := cstr("action")
	ui("page_watch", page, uintptr(unsafe.Pointer(action)), watch, 0)
	runtime.KeepAlive(action)
	// The input owns its text and caret. Only submit the most recent edit
	// after a short pause. A navigation or an explicit submit supersedes it.
	var pendingSearch string
	var searchDue time.Time
	var searchVisit uint64
	queryField := cstr("q")
	ui("page_watch", page, uintptr(unsafe.Pointer(queryField)), syscall.NewCallback(func(_ uintptr, _ *byte, js *byte, _ uintptr) uintptr {
		searchDue = time.Time{}
		if mouse.queryFocused && json.Unmarshal(readC(js), &pendingSearch) == nil {
			value := strings.TrimSpace(pendingSearch)
			mouse.finder.editingQuery(value)
			if value != a.query || mouse.finder.editing {
				searchVisit = a.v.Visit
				searchDue = time.Now().Add(160 * time.Millisecond)
			}
		}
		return 0
	}), 0)
	runtime.KeepAlive(queryField)
	ui("combobox_on_changed", find("formatSelect"), syscall.NewCallback(func(_ uintptr, index int32, _ uintptr) uintptr {
		if index >= 0 && int(index) < len(formatOrder) && formatOrder[index] != a.cfg.Format {
			enqueue(command{Op: "pref", Text: "format", Index: formatOrder[index]})
		}
		return 0
	}), 0)
	ui("window_on_drop", win, syscall.NewCallback(func(_ uintptr, s *uint16, _ uintptr) uintptr {
		if len(drops) == 0 {
			dropCtrl, dropShift = keyDown(17), keyDown(16)
		}
		drops = append(drops, readWide(s))
		return 0
	}), 0)
	revokeDrop := mouse.installDropTarget(func(files []string, ctrl, shift bool) {
		drops, dropCtrl, dropShift = files, ctrl, shift
		if a.wake != nil {
			a.wake()
		}
	})
	defer revokeDrop()
	ui("window_on_key", win, syscall.NewCallback(func(_ uintptr, k uintptr, _ uintptr) uintptr {
		if a.v.Dialog != nil {
			if k == 27 {
				enqueue(command{Op: "answer", Request: a.v.Dialog.ID})
			}
			return 0
		}
		if k == 'O' && keyDown(17) {
			enqueue(command{Op: "open"})
			return 0
		}
		if k == 188 {
			down, _, _ := user.NewProc("GetKeyState").Call(17)
			if down&0x8000 != 0 {
				enqueue(command{Op: "settings"})
				return 0
			}
		}
		if keyDown(18) && (k == 37 || k == 39) {
			mouse.historyKey(k == 39)
			return 0
		}
		if inSettings {
			if k == 27 && a.v.Settings == aboutTab+1 && a.changeID != 0 {
				enqueue(command{Op: "changes"})
			} else if k == 27 && a.v.Settings == aboutTab+1 && a.noticeID != 0 {
				enqueue(command{Op: "notice"})
			} else if k == 27 {
				enqueue(command{Op: "settings"})
			}
			return 0
		}
		if mouse.volumeOpen || mouse.pickerKey(k) {
			return 0
		}
		if mouse.shortcut(k, keyDown(17), keyDown(16), keyDown(18)) {
			return 0
		}
		if a.v.Screen == "gallery" {
			switch k {
			case 37, 33:
				enqueue(command{Op: "step", Index: -1})
			case 39, 34, 32:
				enqueue(command{Op: "step", Index: 1})
			case 27:
				enqueue(command{Op: "list"})
			}
		}
		if k == 78 && a.v.Screen == "home" && keyDown(17) {
			enqueue(command{Op: "new"})
		}
		return 0
	}), 0)
	ui("window_on_close_request", win, syscall.NewCallback(func(_, _ uintptr) uintptr {
		if a.v.Dialog != nil {
			return 0
		}
		if a.edit.exit {
			return 1
		}
		if a.v.Busy {
			a.closing = true
			a.cancel()
			return 0
		}
		if len(a.edit.copies) > 0 || a.unsavedCount() > 0 {
			enqueue(command{Op: "quit"})
			return 0
		}
		return 1
	}), 0)
	var lastBook *book
	var last, frameID uint64
	var ticking, fitNext bool
	var smoke string
	var next time.Time
	coldOpen := a.v.Opening
	stage := 0
	expected := 0
	var smokeErr error
	snap := func(name string) {
		file := filepath.Join(smoke, name)
		p := wide(file + ".png")
		rc := ui("debug_screenshot", win, uintptr(unsafe.Pointer(p)))
		runtime.KeepAlive(p)
		data := ui("debug_dump_tree", win)
		if data != 0 {
			ptr := *(**byte)(unsafe.Pointer(&data))
			_ = os.WriteFile(file+".json", readC(ptr), 0600)
			ui("debug_free", data)
		}
		fmt.Println(name, "screenshot", int32(rc), "screen", a.v.Screen, "status", a.v.Status, "canvas", canvas, "commands", len(commands))
	}
	var lastVisit uint64
	if dir := os.Getenv("FOLDARC_RESIZE_TRACE"); dir != "" {
		mouse.resizeTrace = &resizeTrace{dir: dir}
	}
	var folderSync directorySync
	defer folderSync.close()
	var lastModal, lastArea bounds
	var treeFocus treeViewport
	maximized := user.NewProc("IsZoomed")
	var layoutNext bool

	var refreshUntil time.Time
	tickFn := func(_, _, _, _ uintptr) uintptr {
		if ticking {
			return 0
		}
		ticking = true
		if !refreshUntil.IsZero() && !time.Now().Before(refreshUntil) {
			refreshUntil = time.Time{}
			set("refreshPulse", false)
			ui("window_invalidate", win)
		}
		if mouse.tabInbox.msg != 0 && !inSettings {
			mouse.receiveTab()
		}
		if mouse.hotGrip != 0 && mouse.splitter == nil && (!mouse.enabled() || mouse.expanded) {
			mouse.setHotGrip("")
		}
		if t := mouse.resizeTrace; t != nil && t.active {
			defer t.tick()()
		}
		if mouse.input.raised && (a.v.Busy || !time.Now().Before(mouse.input.until)) {
			mouse.input.release()
		}
		defer func() {
			// SHDoDragDrop runs a modal message loop. Start it only after
			// this tick has committed and released its reentrancy guard so
			// the normal UI timer can still navigate and paint during drag.
			ticking = false
			if start := mouse.pendingDrag; start != nil {
				mouse.pendingDrag = nil
				start()
			}
		}()
		if fitNext && !inSettings {
			ui("gh_img_view_fit", canvas)
			fitNext = false
		}
		a.drain()
		a.pluginTick()
		if assets.iconTimeout(time.Now()) {
			a.revision++
		}
		if !searchDue.IsZero() && len(commands)+len(drops) == 0 && !time.Now().Before(searchDue) {
			searchDue = time.Time{}
			if searchVisit == a.v.Visit && mouse.enabled() && !mouse.expanded && !a.v.Vacant && (mouse.finder.editing || a.query != strings.TrimSpace(pendingSearch)) {
				enqueue(command{Op: "search", Index: 1, Text: pendingSearch})
			}
		}
		// Only real directory listings need filesystem notifications. A hidden
		// or busy window keeps a single pending change until safe to commit.
		if a.v.Screen == "list" && a.sources == nil && smoke == "" {
			folderSync.follow(a.b)
		} else {
			folderSync.follow(nil)
		}
		var followScroll float32 = -1
		if folderSync.dir != "" {
			ready := lastBook == a.b && lastVisit == a.v.Visit && mouse.enabled() &&
				len(commands)+len(drops) == 0 && !mouse.minimized && !mouse.sizingWindow &&
				!mouse.expanded && !mouse.glide.active && mouse.gesture == nil &&
				mouse.column == nil && mouse.splitter == nil && mouse.dragOrigin == nil &&
				mouse.hoverDir.preview == nil && mouse.pendingDrag == nil && !mouse.pathBar.editing
			if snapshot, ok := folderSync.poll(a, time.Now(), ready); ok {
				y, h, across := mouse.scrollPosition(), max(1, mouse.rowHeight()), mouse.across()
				top := max(0, int(y/h)*across-a.v.leadingSlots())
				next := snapshot.install(a, top)
				if next != top {
					followScroll = max(0, y+float32((next+a.v.leadingSlots())/across-(top+a.v.leadingSlots())/across)*h)
				}
				// The listing changed in place. Do not reset the view or steal focus.
				lastBook, lastVisit = a.b, a.v.Visit
			}
		}
		if mouse.minimized && !a.closing && !a.edit.exit && len(commands) == 0 && len(drops) == 0 {
			// Background jobs keep running. Commit any new view on restore.
			return 0
		}
		if assets.book != a.tiles.book || assets.revision != a.tiles.next {
			assets.update(&a.tiles)
		}
		if mouse.accentChanged {
			mouse.accentChanged = false
			refreshAccent()
		}
		mouse.syncDevices()
		mouse.autoScroll()
		mouse.checkCaptionDrag()
		mouse.checkFolderHover()
		if a.v.listing() && !inSettings && last == a.revision {
			before := a.v.Offset
			mouse.updateWindow()
			if before != a.v.Offset && mouse.glideRows(before, dark) {
				// This revision only changes the visible rows. The layer reads
				// them directly until the scroll thumb comes to rest.
				last = a.revision
			}
		}
		if mouse.glide.active && (a.revision != last || len(commands)+len(drops) != 0 || !mouse.enabled() ||
			mouse.gesture != nil || mouse.splitter != nil || mouse.column != nil ||
			mouse.rect(root) != lastArea || time.Since(mouse.glide.changed) > 85*time.Millisecond) {
			mouse.endGlide()
		}
		a.syncTiles()
		themeBefore := dark
		if a.cfg.Theme == 0 && time.Since(lastMode) > 1500*time.Millisecond {
			applyTheme(false)
			lastMode = time.Now()
		}
		if (a.closing || a.edit.exit) && !a.v.Busy {
			a.closing = false
			user.NewProc("PostMessageW").Call(owner, 16, 0, 0)
			return 0
		}
		if len(commands) > 0 || len(drops) > 0 {
			mouse.captureTabScroll()
		}
		if len(drops) > 0 && inSettings && a.v.Settings == 6 {
			a.installPluginFile(drops)
			mouse.dropTree, mouse.dropShelf, mouse.dropPeer, mouse.dropTab = false, 0, false, false
			drops = nil
		}
		if len(drops) > 0 {
			mouse.finish(true)
			if mouse.dropShelf == 0 && !a.v.Draft && !a.v.Busy && !a.v.Local {
				set("q", "")
			}
			if mouse.dropTab {
				if len(drops) == 1 {
					a.openFolderTab(drops[0])
				}
			} else if mouse.dropShelf != 0 {
				a.receiveShelf(mouse.dropShelf, drops)
			} else if mouse.dropPeer {
				a.dropIntoPeer(drops, mouse.dropFolder, dropCtrl, dropShift)
			} else if mouse.dropTree && a.v.Local && !a.v.inWorkspace() {
				a.dropFolder(drops, mouse.dropFolder, dropCtrl, dropShift)
			} else if mouse.dropTree {
				a.dropOnTree(drops)
			} else {
				a.dropWithKeys(drops, dropCtrl, dropShift)
			}
			mouse.dropTree, mouse.dropShelf, mouse.dropPeer, mouse.dropTab = false, 0, false, false
			drops = nil
		}
		queue := commands
		commands = nil
		var previewTarget string
		area := mouse.rect(root)
		// An idle tick only needs to drain worker updates and observe geometry.
		// Keep a second layout pass after state changes for Core UI flex inputs.
		mouse.finder.poll(a)
		layout := mouse.finder.dirty || last != a.revision || area != lastArea || len(queue) > 0 || mouse.splitter != nil || mouse.typing || mouse.sourceInput != 0 || a.v.Dialog != nil
		if area.b-area.t != lastArea.b-lastArea.t {
			set("windowHeight", int(area.b-area.t))
		}
		if area.r-area.l != lastArea.r-lastArea.l {
			set("windowWidth", int(area.r-area.l))
			inset := 0
			if zoomed, _, _ := maximized.Call(owner); rounded && zoomed == 0 {
				inset = 8
			}
			set("railInset", inset)
		}
		areaChanged := lastArea != area
		lastArea = area
		needsLayout := layout || layoutNext
		layoutNext = layout
		if d := a.peek.data; d != nil && d.animation != nil && !inSettings && a.v.listing() && !a.previewHidden() && previewSerial == d.Serial {
			g := d.animation
			if i := g.advance(time.Now()); i != g.displayed {
				g.displayed = i
				f := g.frames[i]
				ui("gh_img_view_set_preview", peekCanvas, win, uintptr(unsafe.Pointer(&f.pixels[0])), uintptr(f.w), uintptr(f.h), uintptr(f.w*4))
				runtime.KeepAlive(f)
				set("canSeek", true)
				playing = !g.paused
				set("playing", playing)
				set("mediaStep", int(10000*g.elapsed/g.total))
				set("mediaTime", fmt.Sprintf("%.2f / %.2f s", g.elapsed.Seconds(), g.total.Seconds()))
			}
		}
		if p := &mouse.picker; p.open {
			if !mouse.enabled() || areaChanged {
				mouse.closeViewPicker()
			} else if p.advance(time.Now(), dark) {
				ui("window_invalidate", win)
			}
		}
		mouse.tickGlow((inSettings || a.v.Screen == "home") && a.v.Dialog == nil, dark)
		if !needsLayout && hosted.child == 0 && player.player == nil && !fitNext && (a.v.Screen != "gallery" || frameID == a.frameID) && smoke == "" && !a.v.Busy && themeBefore == dark {
			return 0
		}
		for i, c := range queue {
			if c.Op == "togglePattern" {
				value, on := strings.CutPrefix(c.Text, "re:")
				if !on {
					value = "re:" + c.Text
				}
				set("q", value)
				ui("window_focus_widget", win, mouse.query)
				c = command{Op: "search", Text: value, Index: 1}
			}
			if c.Op == "refreshDir" && !inSettings && a.v.Local {
				refreshUntil = time.Now().Add(170 * time.Millisecond)
				set("refreshPulse", true)
				ui("window_invalidate", win)
			}
			if mouse.finder.Pane && !inSettings {
				// Grid operations carry IDs from the folder underneath the
				// search panel. Never apply one to an unrelated folder entry.
				switch c.Op {
				case "up":
					c = command{Op: "search"}
				case "refreshDir":
					c = command{Op: "lookupRetry"}
				case "remove", "delete", "permanent", "rename", "cutFiles", "copyFiles", "paste",
					"drag", "enter", "select", "all", "none", "invert", "batch", "marquee",
					"properties", "newFolder", "addStation", "pack", "deleteLocal", "deleteForever",
					"packSelection", "sendStation", "joinDraft", "packNow", "packEach", "packSeven",
					"pasteInto", "folderTab", "tabDuplicate", "tabRight", "tabBottom", "tabDetach", "tabKeep", "tabClose", "tabNew", "tabCopyPath", "viewMenu", "newMenu", "undoBin":
					continue
				}
			}
			if mouse.lookupAction(c) {
				continue
			}
			if c.TabID != 0 {
				a.act(c)
				continue
			}
			if !inSettings && !a.browserCommands().allows(c.Op) {
				continue
			}
			// Send at most one decoder update per group of slider events in this tick.
			if (c.Op == "seekMedia" || c.Op == "volumeMedia") && i+1 < len(queue) && queue[i+1].Op == c.Op {
				continue
			}
			switch c.Op {
			case "readPreview":
				mouse.toggleReading()
				continue
			case "readFind":
				mouse.findReading(c.Text, c.Index != 0)
				continue
			case "sheetJump":
				if c.Index > 0 {
					a.pagePreview(c.Index - a.v.Preview.Page)
				}
				continue
			}
			if c.Op == "textEdit" {
				mouse.applyTextEdit(c.Index)
				continue
			}
			if c.Op == "maskPasswords" {
				maskPasswords()
				continue
			}
			if c.Op == "tab" {
				a.act(c)
				if c.Index == 4 {
					previewTarget = c.Text
				}
				if inSettings && c.Index == 1 {
					refreshMenus = true
				}
				maskPasswords()
				continue
			}
			if c.Op == "togglePassword" {
				d := a.v.Dialog
				if d != nil && (!d.Secret || c.Request != d.ID || c.Text != "editInput") ||
					d == nil && (c.Request != 0 || !(inSettings && c.Text == "pwd" || !inSettings && a.v.Options != nil && c.Text == "secret")) {
					continue
				}
				show := revealed != c.Text
				maskPasswords()
				w := find(c.Text)
				if show {
					revealed = c.Text
					ui("text_input_set_password", w, 0)
					set("revealed", revealed)
				}
				ui("window_focus_widget", win, w)
				ui("window_invalidate", win)
				continue
			}
			if a.v.Dialog != nil && c.Op != "answer" || a.edit.exit {
				continue
			}
			// A focus change into the list can start a drag in the same tick.
			if c.Op == "endAddress" {
				mouse.editAddress(false)
				continue
			}
			if mouse.gesture != nil {
				mouse.finish(true)
			}
			if mouse.volumeOpen && c.Op != "volumeMenu" && c.Op != "setVolume" && c.Op != "setZipStyle" {
				mouse.closeVolume()
			}
			if mouse.picker.open && c.Op != "viewMenu" && !(c.Op == "sort" && c.Index == 1) && !(c.Op == "pref" && (c.Text == "column" || c.Text == "zoom" || c.Text == "compact" || c.Text == "columnsReset")) {
				mouse.closeViewPicker()
			}
			switch c.Op {
			case "manageInstall":
				if installed && a.v.Settings == aboutTab+1 {
					if err := launch("ms-settings:appsfeatures"); err != nil {
						a.status(err.Error(), true)
					}
				}
			case "jumpPreview":
				lastPageNumber = -1
				a.act(c)
			case "editAddress":
				if mouse.enabled() {
					mouse.editAddress(true)
				}
			case "volumeMenu":
				mouse.toggleVolume(area)
			case "setVolume":
				if mouse.volumeOpen && c.Index >= 0 && c.Index <= 6 {
					set("volume", c.Index)
					if c.Index == 0 {
						mouse.closeVolume()
					}
				}
			case "setZipStyle":
				if mouse.volumeOpen && (c.Index == 0 || c.Index == 1) {
					set("zipStyle", c.Index)
				}
			case "viewMenu", "newMenu":
				mouse.toggleViewPicker(area, c, dark)
			case "contextView", "contextNew":
				op := "viewMenu"
				if c.Op == "contextNew" {
					op = "newMenu"
					mouse.treeFocused = false
				}
				mouse.toggleViewPicker(area, command{Op: op, Text: "header", Index: mouse.menuLeft, End: mouse.menuTop}, dark)
			case "deleteLocal", "deleteForever", "undoBin", "binOpen", "binProperties", "binEmpty", "deletePrefs", "folderTab", "tabDuplicate", "tabRight", "tabBottom", "tabDetach", "tabKeep", "tabClose", "tabNew", "tabCopyPath", "pasteInto", "copyBranch", "windowTarget", "linkLocation", "packNow", "packEach", "packSeven", "archiveSmart", "archiveQuick", "archiveTest", "sortName", "sortType", "sortSize", "sortDate", "sortAsc", "sortDesc":
				if mouse.enabled() || inSettings && (c.Op == "binOpen" || c.Op == "binProperties") {
					mouse.fileCommand(c.Op)
				}
			case "parentsMenu":
				if mouse.enabled() {
					mouse.parentsMenu()
				}
			case "revealPacked", "copyPacked", "copyPackedPath", "sharePacked":
				if paths := a.publishedFiles(); len(paths) > 0 && !a.v.Busy && !inSettings {
					var err error
					switch c.Op {
					case "sharePacked":
						mouse.startShellDialog(paths, "shareFiles")
						continue
					case "revealPacked":
						a.showOutputs(paths, false)
						continue
					case "copyPacked":
						err = copyTransfer(paths, dropCopy)
					case "copyPackedPath":
						err = copyPathText(strings.Join(paths, "\r\n"))
					}
					if err != nil {
						a.status(err.Error(), true)
					} else {
						a.status("已复制", false)
					}
				}
			case "copyAddress", "copyDrive":
				if mouse.enabled() {
					address := a.v.Address
					if c.Op == "copyDrive" {
						address = a.v.locationPaths()
						if address == "" {
							continue
						}
					} else if a.v.Options != nil {
						address = a.v.Options.Destination
					}
					if err := copyPathText(address); err != nil {
						a.status(err.Error(), true)
					} else {
						a.status("已复制路径", false)
					}
				}
			case "backDir", "forwardDir":
				a.act(c)
			case "page", "sort", "search", "dir", "up", "enter", "address":
				mouse.editAddress(false)
				before := a.nav.dir
				f := &mouse.finder
				here := a.b != nil && f.Here && f.root == a.b.file && !a.v.Collection
				c.searchInPane = c.Op == "search" && !here && a.v.Shelf == 0
				a.act(c)
				if c.Op == "search" {
					f.start(a, c.Index == 0, here)
				}
				if c.Op == "search" || before != a.nav.dir {
					mouse.setExpanded(false)
				}
				if (c.Op != "address" || !a.v.Failed) && (c.Op != "enter" || before != a.nav.dir) {
					resetScroll = true
				}
				if c.Op != "sort" && c.Op != "page" {
					searchDue = time.Time{}
					if !(c.Op == "search" && c.Index == 1) {
						set("q", a.query)
					}
				}
			case "paste":
				if mouse.enabled() && a.v.Shelf != 0 {
					a.act(command{Op: "shelfPaste"})
					continue
				}
				if a.denyWrite() {
					continue
				}
				if mouse.enabled() && a.v.Local {
					a.pasteLocalFiles()
				} else if mouse.creating() {
					a.pasteFromClipboard()
				}
			case "quit":
				a.act(c)
			case "stepLook":
				if mouse.enabled() && mouse.expanded && (c.Index == -1 || c.Index == 1) {
					mouse.stepLook(c.Index)
				}
			case "expandPeek", "collapsePeek", "dockPeek", "hidePreview":
				if mouse.enabled() && !mouse.finder.Pane {
					mouse.previewCommand(c.Op)
				}
			case "demoZoom", "demoReset", "demoFit", "demoActual":
				mouse.demoControl(c)
			case "peekFit", "peekActual":
				if c.Op == "peekFit" {
					ui("gh_img_view_fit", peekCanvas)
				} else {
					ui("gh_img_view_reset", peekCanvas)
				}
			case "playMedia", "restartMedia", "seekMedia", "volumeMedia", "muteMedia":
				data := a.peek.data
				if data != nil && data.animation != nil && mouse.enabled() && (c.Text == "" || c.Text == fmt.Sprint(data.Serial)) {
					data.animation.control(c.Op, c.Index)
					continue
				}
				if !mouse.enabled() || a.previewHidden() || data == nil || len(data.media) == 0 || (c.Text != "" && c.Text != fmt.Sprint(data.Serial)) {
					continue
				}
				var mediaErr error
				switch c.Op {
				case "volumeMedia", "muteMedia":
					player.adjustVolume(c.Op == "muteMedia", c.Index)
					set("soundLevel", player.level)
					set("muted", player.muted || player.level == 0)
				case "seekMedia":
					if player.serial == data.Serial {
						mediaErr = player.seek(c.Index)
						if mediaErr == nil {
							set("mediaStep", c.Index)
						}
					}
				default:
					mediaErr = player.toggle(data, mouse.rect(find("mediaHost")), c.Op == "restartMedia", a.cfg.TempRoot)
					if c.Op == "restartMedia" {
						set("mediaStep", 0)
					}
				}
				if mediaErr != nil {
					a.v.Preview.Note = mediaErr.Error()
					a.revision++
				} else if a.v.Preview.Note != data.Note {
					a.v.Preview.Note = data.Note
					a.revision++
				}
			case "zipOn", "zipOff", "shellOn", "shellOff", "modernOn", "modernOff":
				a.act(c)
				refreshMenus = true
			case "settings":
				a.act(c)
			case "answer":
				maskPasswords()
				a.act(c)
				set("newName", "")
				set("action", nil)
			case "toggleLock":
				maskPasswords()
				c.Password = saveSecret
				a.act(c)
			case "save":
				if a.v.Options != nil {
					c = a.v.Options.saveCommand(saveSecret)
				}
				maskPasswords()
				a.act(c)
				set("action", nil)
			case "changes":
				a.act(c)
				ui("debug_scroll_set", find("releaseScroll"), 0)
			case "peek":
				if mouse.enabled() && a.v.Selected == 1 {
					mouse.setExpanded(true)
				} else {
					a.act(c)
				}
				ui("debug_scroll_set", find("previewScroll"), 0)
			case "copyPreview":
				if lastPlain != "" && a.v.Preview.Selectable && lastTextSerial == a.v.Preview.Serial {
					var lo, hi int32
					part := ui("text_area_get_selection", plainControl, uintptr(unsafe.Pointer(&lo)), uintptr(unsafe.Pointer(&hi))) != 0
					value := lastPlain
					if part {
						buf, _ := syscall.UTF16FromString(lastPlain)
						if lo < 0 || hi <= lo || int(hi) >= len(buf) {
							continue
						}
						value = syscall.UTF16ToString(buf[lo:hi])
					}
					if err := copyPathText(value); err != nil {
						a.status(err.Error(), true)
					} else {
						a.status("已复制文本", false)
					}
				}
			case "openMember", "memberProps", "memberCopy", "systemFolder", "showTarget", "properties", "moreShell", "shareFiles", "targetProps", "targetShell", "copyTarget", "openTarget", "pinTarget", "exploreTarget":
				if mouse.enabled() || mouse.gallery() {
					mouse.locationAction(c.Op)
				}
			case "copyPaths", "copyNames":
				if !a.v.Busy && (a.v.listing() || a.v.Screen == "gallery") && len(a.actionSelection()) > 0 {
					if err := copyPathText(a.copyText(c.Op == "copyNames")); err != nil {
						a.status(err.Error(), true)
					} else {
						if c.Op == "copyNames" {
							a.status("已复制文件名", false)
						} else {
							if a.b.local || a.sources != nil {
								a.status("已复制路径", false)
							} else {
								a.status("已复制包内路径", false)
							}
						}
					}
				}
			case "dragFiles", "copyFiles", "cutFiles":
				if c.Op == "cutFiles" && a.v.Shelf != 0 {
					a.status("插件项目可复制，移除请使用删除按钮", false)
					continue
				}
				if !a.v.Busy && (a.v.listing() || a.v.Screen == "gallery") && len(a.actionSelection()) > 0 {
					if c.Op == "dragFiles" {
						if c.dragVisit == a.v.Visit && a.selection[c.Index] && mouse.dragOrigin == nil {
							mouse.prepareFileDrag(c.Index)
						}
					} else {
						a.transfer(c.Op, nil)
					}
				}
			case "actual":
				ui("gh_img_view_reset", canvas)
			case "viewer":
				if paths := a.pick("viewer", ""); len(paths) > 0 {
					if !strings.EqualFold(filepath.Ext(paths[0]), ".exe") || strings.EqualFold(paths[0], dir) {
						a.status("请选择其他看图软件的可执行文件", true)
						break
					}
					viewerProgram = paths[0]
					a.status("本次外部看图使用 "+filepath.Base(viewerProgram), false)
					ui("page_set_text", page, uintptr(unsafe.Pointer(cstr("player"))), uintptr(unsafe.Pointer(wide(filepath.Base(viewerProgram)))))
				}
			case "resetviewer":
				viewerProgram = ""
				a.status("已恢复系统默认看图程序", false)
				set("player", "")
			case "fit":
				ui("gh_img_view_fit", canvas)
			case "rotate":
				ui("gh_img_view_set_rotation", canvas, (ui("gh_img_view_get_rotation", canvas)+90)%360)
				ui("gh_img_view_fit", canvas)
			default:
				a.act(c)
			}
		}
		// A fast folder read posts its own wake-up. Leave the previous frame
		// intact for one tick instead of rebuilding it solely for a busy label.
		// Slow I/O still gets progress and cancellation on the next timer tick.
		if len(queue) == 1 && (queue[0].Op == "enter" || queue[0].Op == "up" || queue[0].Op == "dir") &&
			a.v.Busy && a.v.Local && !inSettings && !areaChanged && smoke == "" {
			return 0
		}
		if (a.v.Settings != 0) != inSettings {
			showSettings(a.v.Settings != 0)
		}
		if prevCfg.Language != a.lang {
			applyLocale(a)
			setHints()
			set("about", a.aboutPage())
			if viewerProgram == "" {
				set("player", "")
			}
			outputTip = ""
			refreshMenus = inSettings && a.v.Settings == 2
			ui("window_relayout", win)
		}
		if refreshMenus && inSettings && !a.v.Busy {
			refreshMenus = false
			if program, err := os.Executable(); err == nil {
				dir := filepath.Dir(program)
				set("zipMenu", a.translate(zipStatus(dir)))
				set("classicMenu", a.translate(classicStatus(dir)))
				if modernSupported() {
					state, _ := modernStatus(dir)
					set("modernMenu", a.translate(state))
				}
			}
		}
		if last != a.revision {
			switched := a.v.listing() && (lastBook != a.b || lastVisit != a.v.Visit)
			lastVisit = a.v.Visit
			if switched || !mouse.enabled() {
				mouse.closeVolume()
				mouse.closeViewPicker()
				mouse.editAddress(false)
			}
			if switched || !a.v.listing() || a.previewHidden() {
				mouse.setExpanded(false)
			}
			if revealed == "secret" && (a.v.Options == nil || switched) {
				maskPasswords()
			}
			bindCreation(a.v.Options)
			if !a.v.listing() {
				lastBook = nil
			}
			if switched {
				lastBook = a.b
				set("q", a.query)
				resetScroll = true
			}
			themeChanged := prevCfg.Theme != a.cfg.Theme
			setup(false)
			push()
			if previewTarget != "" && a.v.Settings == 5 {
				// Resolve the current row, not an index from before a plugin was disabled.
				for i, row := range a.previewSettings() {
					if fmt.Sprint(row.ID) == previewTarget {
						ui("window_relayout", win)
						ui("debug_scroll_set", find("previewOptions"), dip(float32(63*i)))
						break
					}
				}
			}
			// Resolve new bindings before collecting visible controls. Rebinding
			// a row during the transition would override its animated paint.
			if themeChanged {
				applyTheme(false)
			}
			if a.v.listing() {
				mouse.setPadding()
				if resetPeer && lastPanes.Split {
					id := "peerScroll" + lastPanes.PeerSide
					offset := float32(lastPanes.PeerScroll)
					if lastPanes.PeerView.Collection {
						id = "peerDriveScroll" + lastPanes.PeerSide
					} else if first := lastPanes.PeerView.Offset; first > 0 {
						offset -= float32((first+1)/mouse.across()) * mouse.rowHeight()
					}
					if scroll := find(id); scroll != 0 {
						ui("debug_scroll_set", scroll, dip(max(float32(0), offset)))
					}
					resetPeer = false
				}
				if mouse.hoverDir.preview != nil {
					ui("debug_scroll_set", mouse.scroll, 0)
				} else if mouse.hoverDir.restoring && !switched {
					ui("debug_scroll_set", mouse.scroll, dip(mouse.hoverDir.scroll))
				}
				mouse.hoverDir.restoring = false
				if followScroll >= 0 && !resetScroll {
					ui("debug_scroll_set", mouse.scroll, dip(followScroll))
				}
				if resetScroll {
					offset := float32(0)
					scroll := mouse.scroll
					if a.v.Collection {
						scroll = find("driveScroll")
					}
					if switched && a.v.ScrollDIP > 0 {
						offset = float32(a.v.ScrollDIP)
					} else if switched && a.v.ScrollRow > 0 {
						if a.v.Collection {
							grid := mouse.geometry.Drive
							offset = float32(a.v.ScrollRow / max(1, grid.Columns) * grid.Height)
						} else {
							offset = float32((a.v.ScrollRow+a.v.leadingSlots())/mouse.across()) * mouse.rowHeight()
						}
					}
					ui("debug_scroll_set", scroll, uintptr(math.Float32bits(offset)))
					resetScroll = false
				}
			}
			last = a.revision
			if a.v.Screen != "gallery" && frameID != 0 {
				ui("gh_img_view_clear", canvas)
				frameID = 0
			}
		}
		mouse.publishFinder()
		syncCaption()
		mouse.syncDemo()
		if inSettings {
			if a.v.Settings == 4 {
				mouse.sizeInput("pwd")
			}
		} else if a.v.Options != nil {
			mouse.sizePanels()
			mouse.sizeInput("secret")
			if mouse.pathBar.editing {
				mouse.sizePath()
			} else {
				mouse.sizeInput("destination")
			}
			if displayedOutput != outputTip {
				outputTip = displayedOutput
				tip := wide(a.translate("保存位置和文件名") + "\n" + outputTip)
				ui("widget_set_tooltip", find("destination"), uintptr(unsafe.Pointer(tip)))
				runtime.KeepAlive(tip)
			}
			if revealed == "secret" && ui("debug_widget_is_visible", find("secret")) == 0 {
				maskPasswords()
			}
		} else if a.v.listing() {
			mouse.sizePanels()
			mouse.sizePath()
		}
		if a.v.Dialog != nil {
			area := mouse.rect(root)
			if area != lastModal && area.r > area.l && area.b > area.t+36 {
				lastModal = area
				set("modalW", area.r-area.l)
				set("modalH", area.b-area.t-36)
				ui("window_relayout", win)
			}
		}
		if inSettings || a.v.Dialog != nil || !a.v.listing() || a.previewHidden() || player.serial != a.peek.serial {
			if player.player != nil {
				player.close()
				set("canSeek", false)
				set("mediaStep", 0)
				set("mediaTime", "00:00  /  --:--")
			}
		}
		if !inSettings && a.v.listing() {
			mouse.sizeTable()
			if tab := a.panes.active; tab != nil && tab.quickLook && !mouse.expanded && a.managerVisible() && mouse.enabled() && !mouse.finder.Pane {
				mouse.setExpanded(true)
			}
			mouse.restoreList()
			if !a.cfg.HideTree && !mouse.expanded {
				treeFocus.sync(mouse)
			} else if !mouse.expanded {
				treeFocus = treeViewport{}
			}
			if player.player != nil {
				player.resize(mouse.rect(find("mediaHost")))
				player.poll(time.Now(), set)
			}
			if on := player.updatePlaying(); !a.v.Preview.Animated && playing != on {
				playing = on
				set("playing", on)
			}
		}
		hosted.sync(mouse, inSettings || a.v.Dialog != nil || a.v.Busy, dark)
		if !a.v.listing() || a.previewHidden() || a.peek.data == nil {
			if previewSerial != 0 {
				ui("gh_img_view_clear", peekCanvas)
				previewSerial = 0
				lastPage = nil
			}
		} else if !inSettings && a.peek.serial != previewSerial {
			var relative, pan float32
			d := a.peek.data
			if d.Page > 0 && lastPage != nil && lastPage.frame != nil && lastPeekRect.r > lastPeekRect.l && (d.source.back == lastPage.frame || d.source.next == lastPage.frame) {
				relative = mouse.zoomOf(peekCanvas) * float32(lastPage.frame.w) / (lastPeekRect.r - lastPeekRect.l)
				pan, _ = mouse.panOf(peekCanvas)
			}
			if d.Outline != nil {
				ui("debug_scroll_set", find("zipScroll"), 0)
			} else {
				ui("debug_scroll_set", find("previewScroll"), 0)
			}
			ui("gh_img_view_clear", peekCanvas)
			if f := a.peek.data.frame; f != nil {
				info := [8]uint32{uint32(f.w), uint32(f.h), 256, 1}
				ui("window_relayout", win)
				ui("gh_img_view_begin", peekCanvas, win, uintptr(unsafe.Pointer(&info)))
				ui("gh_img_view_set_preview", peekCanvas, win, uintptr(unsafe.Pointer(&f.pixels[0])), uintptr(f.w), uintptr(f.h), uintptr(f.w*4))
				runtime.KeepAlive(f)
				lastPeekRect = mouse.rect(peekCanvas)
				mouse.layoutPage(peekCanvas, d, bounds{}, lastPeekRect, true, relative)
				if relative > 0 {
					xMax := panLimit(f.w, mouse.zoomOf(peekCanvas), lastPeekRect.r-lastPeekRect.l)
					if xMax > 0 {
						if d.SheetName != lastPage.SheetName {
							pan = xMax
						}
						_, y := mouse.panOf(peekCanvas)
						mouse.ui("gh_img_view_set_pan", peekCanvas, dip(min(xMax, max(-xMax, pan))), dip(y))
					}
				}
			}
			lastPage = d
			previewSerial = a.peek.serial
		}
		if !inSettings && a.v.listing() && !a.previewHidden() && a.peek.data != nil && a.peek.data.frame != nil {
			if r := mouse.rect(peekCanvas); r != lastPeekRect {
				mouse.layoutPage(peekCanvas, a.peek.data, lastPeekRect, r, false, 0)
				lastPeekRect = r
			}
		}
		if !inSettings && a.v.Screen == "gallery" && frameID != a.frameID {
			f := a.current
			if f != nil && f.pos == a.pos {
				info := [8]uint32{uint32(f.w), uint32(f.h), 256, 1}
				bgra := f.pixels
				ui("window_relayout", win)
				if frameID == 0 {
					fitNext = true
				}
				ui("gh_img_view_begin", canvas, win, uintptr(unsafe.Pointer(&info)))
				ui("gh_img_view_set_preview", canvas, win, uintptr(unsafe.Pointer(&bgra[0])), uintptr(f.w), uintptr(f.h), uintptr(f.w*4))
				runtime.KeepAlive(bgra)
				ui("gh_img_view_fit", canvas)
				frameID = a.frameID
			} else if f == nil {
				ui("gh_img_view_clear", canvas)
				frameID = a.frameID
			}
		}
		if smoke != "" && time.Now().After(next) && !a.v.Busy {
			next = time.Now().Add(210 * time.Millisecond)
			click := func(id string) {
				ui("window_relayout", win)
				w := find(id)
				fmt.Println("click", id, w, int32(ui("debug_click", win, w)))
			}
			if os.Getenv("FOLDARC_QA152") == "1" {
				if a.v.Preview.Kind == "loading" {
					return 0
				}
				switch stage {
				case 0:
					snap("home")
					a.stage([]string{smoke, filepath.Join(smoke, "demo.zip")})
				case 1:
					snap("sources")
					a.explore(systemRoot().address, "", "start")
				case 2:
					snap("drives")
					a.explore(smoke, "demo.zip", "dir")
				case 3:
					snap("zip")
					if a.v.Preview.Outline == nil {
						smokeErr = errors.New("ZIP directory missing")
					}
					click("zipUsage")
				case 4:
					snap("zip-usage")
					if z := a.v.Preview.Outline; z == nil || !z.BySize || a.v.Selected != 1 {
						smokeErr = errors.New("archive size preview lost selection")
					}
					click("viewMode")
				case 5:
					snap("panel")
					if !mouse.picker.open {
						smokeErr = errors.New("picker not visible")
					}
					mouse.closeViewPicker()
					a.explore(smoke, "motion.gif", "dir")
				case 6:
					snap("motion")
					if a.peek.data == nil || a.peek.data.animation == nil {
						smokeErr = errors.New("GIF missing")
					}
					click("playMedia")
				case 7:
					snap("paused")
					if d := a.peek.data; d != nil && d.animation != nil && !d.animation.paused {
						smokeErr = errors.New("pause failed")
					}
					enqueue(command{Op: "seekMedia", Index: 8500})
				case 8:
					snap("seek")
					if d := a.peek.data; d == nil || d.animation == nil || d.animation.displayed != 1 {
						smokeErr = errors.New("seek failed")
					}
					ui("window_destroy", win)
					return 0
				}
				stage++
				return 0
			}
			switch stage {
			case 0:
				if coldOpen {
					if a.v.Failed || (a.v.Screen != "list" && a.v.Screen != "gallery") {
						smokeErr = errors.New("direct open failed: " + a.v.Status)
					}
					ui("window_destroy", win)
					return 0
				}
				if a.v.Draft && len(a.files) > 0 {
					// A staged Explorer selection should still be editable and idle.
					snap("shell-create")
					set("secret", "layout-sample")
					set("volume", 6)
					ui("window_relayout", win)
					mouse.sizeInput("secret")
					snap("shell-create-encrypted")
					if a.v.Failed || a.v.Result != "" || a.edit.exit {
						smokeErr = errors.New("unexpected shell create result")
					}
					ui("window_destroy", win)
					return 0
				}
				snap("home")
				// Hit-test through the decorative canvas without opening an OS dialog.
				before := len(commands)
				click("open")
				if len(commands) != before+1 || commands[before].Op != "open" {
					smokeErr = errors.New("首页打开文件按钮未响应")
				}
				commands = commands[:before]
				click("new")
			case 1:
				snap("create")
				if !a.v.Draft {
					smokeErr = errors.New("创建页未响应")
				}
				a.open(filepath.Join(smoke, "demo.zip"), "")
			case 2:
				snap("list")
				click("firstrow")
			case 3:
				snap("selected")
				if len(a.selection) != 1 {
					smokeErr = errors.New("select")
				}
				enqueue(command{Op: "photo", Index: -1})
			case 4:
				snap("photo")
				if a.b != nil && len(a.b.photos) > 0 {
					expected = (a.pos + 1) % len(a.b.photos)
				}
				if a.current == nil || a.v.Screen != "gallery" {
					smokeErr = errors.New("未加载图片")
				}
				click("next")
			case 5:
				snap("next")
				if a.current == nil || a.current.pos != expected {
					smokeErr = errors.New("翻页未响应")
				}
				click("back")
			case 6:
				snap("back")
				if a.v.Screen != "list" {
					smokeErr = errors.New("未返回列表")
				}
				click("settings")
			case 7:
				snap("options")
				click("backSettings")
			case 8:
				enqueue(command{Op: "photo", Index: -1})
			case 9:
				if a.b != nil && len(a.b.photos) > 0 {
					expected = (a.pos + 1) % len(a.b.photos)
				}
				ui("debug_key", win, 39)
			case 10:
				if a.current == nil || a.current.pos != expected {
					smokeErr = errors.New("快捷键未响应")
				}
				ui("debug_key", win, 27)
			case 11:
				if a.v.Screen != "list" {
					smokeErr = errors.New("Esc 未返回列表")
				}
				click("settings")
			case 12:
				click("theme1")
			case 13:
				snap("light")
				if dark || a.cfg.Theme != 1 || ui("theme_get_mode") != 1 {
					smokeErr = errors.New("light")
				}
				click("listDensity")
			case 14:
				click("hidePacked")
			case 15:
				if !a.cfg.Compact || !a.cfg.HidePacked {
					smokeErr = errors.New("density")
				}
				click("backSettings")
			case 16:
				snap("compact")
				click("settings")
			case 17:
				click("tab1")
			case 18:
				ui("window_relayout", win)
				fmt.Println("combo", int32(ui("debug_combo_select", win, find("formatSelect"), uintptr(formatPosition(1)))))
			case 19:
				click("level2")
			case 20:
				snap("compression")
				if a.cfg.Format != 1 || a.cfg.Level != 2 {
					smokeErr = errors.New("format")
				}
				click("tab2")
			case 21:
				snap("viewing")
				click("loopPics")
			case 22:
				if a.cfg.Loop {
					smokeErr = errors.New("loop")
				}
				click("tab3")
			case 23:
				snap("privacy")
				click("tab0")
			case 24:
				click("theme2")
			case 25:
				snap("dark")
				if !dark || a.cfg.Theme != 2 || ui("theme_get_mode") != 0 {
					smokeErr = errors.New("dark")
				}
				ui("debug_key", win, 27)
			case 26:
				snap("darkList")
				click("home")
			case 27:
				snap("darkHome")
				click("toLight")
			case 28:
				snap("lightHome")
				click("settings")
			case 29:
				click("restore")
			case 30:
				if a.cfg != defaults() {
					smokeErr = errors.New("reset")
				}
				click("backSettings")
			case 31:
				click("resume")
			case 32:
				enqueue(command{Op: "photo", Index: -1})
			case 33:
				click("settings")
			case 34:
				if !inSettings {
					smokeErr = errors.New("看图设置未打开")
				}
				ui("debug_key", win, 27)
			case 35:
				if inSettings || a.v.Screen != "gallery" || a.current == nil {
					smokeErr = errors.New("看图设置返回失败")
				}
				snap("photoBack")
				click("back")
			case 36:
				click("all")
			case 37:
				if a.v.Selected != len(a.order) || !a.v.AllSelected {
					smokeErr = errors.New("全选未覆盖全部结果")
				}
				snap("all")
				click("all")
			case 38:
				if a.v.Selected != 0 {
					smokeErr = errors.New("取消全选失败")
				}
				ui("window_relayout", win)
				r := mouse.rect(find("firstrow"))
				fmt.Println("row", r)
				h := r.b - r.t
				if h <= 0 || !mouse.press(501, r.t+4, 1, false) {
					smokeErr = errors.New("列表命中失败")
				} else {
					mouse.move(190, r.t+2*h+10)
				}
			case 39:
				snap("box")
				if a.v.Selected != 3 {
					smokeErr = fmt.Errorf("框选 %d 项", a.v.Selected)
				}
				mouse.release()
				mouse.shortcut('A', true, false, false)
			case 40:
				if !a.v.AllSelected {
					smokeErr = errors.New("Ctrl+A 未响应")
				}
				mouse.shortcut('I', true, false, false)
			case 41:
				if a.v.Selected != 0 {
					smokeErr = errors.New("反选未响应")
				}
				r := mouse.rect(find("firstrow"))
				for _, pt := range []struct {
					index int
					flags uintptr
				}{{0, 1}, {3, 5}, {1, 9}} {
					mouse.press(r.l+125, r.t+(r.b-r.t)*float32(pt.index)+10, pt.flags, false)
					mouse.release()
				}
			case 42:
				if a.v.Selected != 3 || a.selection[a.v.Rows[1].ID] {
					smokeErr = errors.New("Ctrl/Shift 未响应")
				}
				snap("multi")
				for _, kind := range desktopMenuTypes {
					if mouse.menus[kind] == 0 {
						smokeErr = errors.New("未加载右键菜单 " + kind)
					}
				}
				r := mouse.rect(find("firstrow"))
				mouse.press(r.l+90, r.t+10, 1, false)
				mouse.move(r.l+115, r.t+13)
				if len(commands) == 0 || commands[len(commands)-1].Op != "dragFiles" || a.v.Selected != 3 {
					smokeErr = errors.New("拖出手势未保留多选")
				}
				commands = nil
				mouse.finish(false)
				p := filepath.Join(smoke, "fixture.zip")
				if _, err := os.Stat(p); err == nil {
					a.open(p, "")
				} else {
					ui("window_destroy", win)
				}
			case 43:
				snap("reference")
				r := mouse.rect(find("firstrow"))
				if mouse.press(510, r.t+211, 1, false) {
					mouse.move(116, r.t+43)
				}
			case 44:
				snap("referenceBox")
				mouse.release()
				a.ask(decision{Title: "输入压缩包密码", Detail: "第 2 层   ·   示例文档.zip", Primary: "打开", Input: true, Secret: true}, func(_ int, _ string) {})
			case 45:
				set("newName", "Sample-314")
			case 46:
				snap("passwordMasked")
				click("editInputEye")
			case 47:
				snap("passwordVisible")
				if revealed != "editInput" {
					smokeErr = errors.New("password toggle")
				}
				click("cancelEdit")
			case 48:
				if revealed != "" {
					smokeErr = errors.New("unmasked after close")
				}
				click("settings")
			case 49:
				click("tab3")
			case 50:
				snap("tempOptions")
				a.act(command{Op: "settings"})
				p := filepath.Join(smoke, "media.zip")
				if _, err := os.Stat(p); err == nil {
					a.changeTempRoot(smoke)
					a.open(p, "")
				} else {
					ui("window_destroy", win)
				}
			case 51:
				a.act(command{Op: "select", Index: 0})
			case 52:
				snap("audio")
				click("playMedia")
			case 53:
				next = time.Now().Add(650 * time.Millisecond)
			case 54:
				snap("playing")
				if !player.playing() || player.duration != 120000000 {
					smokeErr = errors.New("audio playback " + a.v.Preview.Note)
				}
				click("playMedia")
			case 55:
				if player.playing() {
					smokeErr = errors.New("audio pause")
				}
				ui("debug_slider_set", win, find("mediaVolume"), uintptr(math.Float32bits(42)))
				ui("debug_slider_set", win, find("mediaSeek"), uintptr(math.Float32bits(6500)))
			case 56:
				if time.Now().Before(player.seekingUntil) {
					return 0
				}
				snap("paused")
				var level float32
				if player.player != nil {
					player.player.call(19, uintptr(unsafe.Pointer(&level)))
				}
				if pos := player.clock(8); pos < 77_000_000 || pos > 79_000_000 || player.playing() || level < 0.419 || level > 0.421 {
					smokeErr = fmt.Errorf("seek or volume %d %.2f", pos, level)
				}
				click("muteMedia")
			case 57:
				snap("muted")
				var mute int32
				if player.player != nil {
					player.player.call(23, uintptr(unsafe.Pointer(&mute)))
				}
				if !player.muted || mute == 0 {
					smokeErr = errors.New("audio mute")
				}
				click("restartMedia")
			case 58:
				if !player.playing() || player.clock(8) > 25_000_000 {
					smokeErr = errors.New("audio restart")
				}
				a.act(command{Op: "select", Index: 1})
			case 59:
				snap("imagePreview")
				click("expandPeek")
			case 60:
				snap("imageLarge")
				if !mouse.expanded {
					smokeErr = errors.New("expand")
				}
				mouse.shortcut(27, false, false, false)
			case 61:
				if mouse.expanded {
					smokeErr = errors.New("collapse")
				}
				a.act(command{Op: "select", Index: 2})
			case 62:
				snap("videoReady")
				click("playMedia")
			case 63:
				next = time.Now().Add(1100 * time.Millisecond)
			case 64:
				if !player.playing() || player.duration < 79_000_000 {
					smokeErr = errors.New("video playback " + a.v.Preview.Note)
				}
				click("expandPeek")
			case 65:
				snap("videoLarge")
				if player.rect.r-player.rect.l < 1000 {
					smokeErr = errors.New("video width")
				}
				click("playMedia")
			case 66:
				if player.playing() {
					smokeErr = errors.New("video pause")
				}
				ui("debug_slider_set", win, find("mediaSeek"), uintptr(math.Float32bits(5000)))
				click("muteMedia")
			case 67:
				if time.Now().Before(player.seekingUntil) {
					return 0
				}
				if pos := player.clock(8); pos < 37_000_000 || pos > 43_000_000 || player.muted {
					smokeErr = fmt.Errorf("video seek %d", pos)
				}
				click("playMedia")
			case 68:
				if !player.playing() {
					smokeErr = errors.New("video resume")
				}
				click("hidePreview")
			case 69:
				if player.player != nil || mouse.expanded {
					smokeErr = errors.New("preview close")
				}
				ui("window_destroy", win)
			}
			stage++
		}
		return 0
	}
	if coldOpen {
		// Widget creation overlaps directory indexing. Commit any result that
		// is ready before first paint, without sleeping or blocking on I/O.
		tickFn(0, 0, 0, 0)
		ui("window_relayout", win)
		if a.v.listing() && !a.v.Opening {
			tickFn(0, 0, 0, 0)
		}
	}
	// Request a shorter interval only while drawing moving content. A 20ms
	// Windows timer can round up to two scheduler ticks during thumb drags.
	// Keep the default system timer resolution for other applications.
	setTimer := user.NewProc("SetTimer")
	const timerID = 0x5af1
	var tick uintptr
	period := uintptr(20)
	tick = syscall.NewCallback(func(h, msg, id, stamp uintptr) uintptr {
		if ticking {
			return 0
		}
		result := tickFn(h, msg, id, stamp)
		next := uintptr(20)
		switch {
		case mouse.minimized:
			next = 80
		case mouse.glow.animating() || !inSettings && (mouse.glide.active || mouse.splitter != nil || mouse.column != nil ||
			mouse.gesture != nil || mouse.picker.animating() ||
			playing && a.peek.data != nil && a.peek.data.animation != nil):
			next = 15
		}
		if next != period {
			if t, _, _ := setTimer.Call(owner, timerID, next, tick); t != 0 {
				period = next
			}
		}
		return result
	})
	mouse.flushInput = func() {
		pending.Store(false)
		if !ticking && !mouse.minimized && smoke == "" {
			tickFn(0, 0, 0, 0)
		}
	}
	// Drive hidden UI checks only after the initial layout is complete.
	smoke = os.Getenv("FOLDARC_SMOKE")
	if smoke == "" && !hidden {
		showMainWindow(ui, win, owner, modernSupported())
	} else {
		if coldOpen {
			snap("first-paint")
		}
		next = time.Now().Add(260 * time.Millisecond)
	}
	timer, _, ex := setTimer.Call(owner, timerID, period, tick)
	if timer == 0 {
		return ex
	}
	mouse.linkTabs()
	defer ui("foldarc_tab_attach", owner, 0)
	if ready != nil {
		ready(mouse)
	}
	ui("run")
	user.NewProc("KillTimer").Call(owner, timer)
	return smokeErr
}

func hideHelper(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }
