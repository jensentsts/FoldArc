//go:build !portable

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The real controls and key handlers run on an isolated desktop. No input
// injection into other windows, no persisted preferences or Shell launches.
func TestDesktopKeyboard(t *testing.T) {
	shots := os.Getenv("FOLDARC_KEYBOARD_CHECK")
	if shots == "" {
		t.Skip("set FOLDARC_KEYBOARD_CHECK to the screenshot directory")
	}
	// The menu renderer creates windows on its own thread. Give the entire
	// child process an isolated desktop so the two HWNDs can share an owner.
	if os.Getenv("FOLDARC_TEST_DESKTOP") == "" {
		runKeyboardDesktop(t, shots)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	tmp := t.TempDir()
	t.Setenv("FOLDARC_CONFIG_DIR", filepath.Join(tmp, "settings"))
	t.Setenv("FOLDARC_SMOKE", "")
	sample := filepath.Join(tmp, "sample")
	if err := os.Mkdir(sample, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(sample, "Dir", "Nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sample, "Dir", "Nested", "small.txt"), []byte("FoldArc"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sample, "example.txt"), []byte("first line\n"+strings.Repeat("a line of text\n", 120)+"last line"), 0600); err != nil {
		t.Fatal(err)
	}
	a := newApp()
	defer a.shutdown()
	a.cfg.Clip.State, a.cfg.Station.State = installedOff, installedOff
	a.history.launching = true
	a.explore(sample, "", "start")
	awaitOpen(t, a)
	stage := -2
	var waitProvidersUntil time.Time
	const timer = 0x5af3
	var fail error
	err := runDesktop(a, func(m *listMouse) {
		key := func(msg, k, flags uintptr) uintptr {
			return m.ui("foldarc_keyboard", m.win, m.page, msg, k, 0, flags)
		}
		tapAlt := func() { key(0x104, 18, 4); key(0x105, 18, 0) }
		click := func(name string) { m.ui("debug_click", m.win, m.find(name)) }
		shot := func(name string) {
			p := wide(filepath.Join(shots, name+".png"))
			m.ui("debug_screenshot", m.win, uintptr(unsafe.Pointer(p)))
		}
		check := func(ok bool, why string) {
			if !ok && fail == nil {
				fail = fmt.Errorf("step %d %s, %s", stage, why, a.v.Status)
			}
		}
		var running bool
		step := syscall.NewCallback(func(hwnd, _, _, _ uintptr) uintptr {
			if running || a.v.Busy || a.v.Opening {
				return 0
			}
			running = true
			defer func() { running = false }()

			switch stage {
			case 0:
				check(m.tabsReady(), "tabs missing")
				check(key(0x100, 9, 0) == 1 && key(0x100, 9, 2) == 1, "Tab cycle failed")
				check(key(0x100, 9, 1) == 0 && key(0x104, 0x73, 4) == 0, "system/tab shortcuts intercepted")
				tapAlt()
			case 1:
				shot("go-keys")
				key(0x100, 'T', 0)
			case 2:
				check(len(a.panes.tabs) == 2, "Alt, T did not create tab")
				click("expandPeek")
			case 3:
				shot("go-look")
				check(m.expanded && m.ui("debug_widget_is_visible", m.find("tabViewport")) != 0, "look lost tab strip")
				m.shortcut(9, true, true, false)
			case 4:
				check(!m.expanded, "quick look leaked across tabs")
				m.shortcut('2', true, false, false)
			case 5:
				check(m.expanded, "quick look was not restored")
				click("dockPeek")
			case 6:
				check(!m.expanded && !a.cfg.HidePreview, "dock")
				key(0x100, 'P', 3)
			case 7:
				shot("go-commands")
				for _, r := range "快速" {
					user.NewProc("SendMessageW").Call(hwnd, 0x102, uintptr(r), 0)
				}
			case 8:
				shot("go-filter")
				key(0x100, 13, 0)
			case 9:
				check(m.expanded, "failed search and invoke")
				click("hidePreview")
			case 10:
				check(!m.expanded && a.cfg.HidePreview, "close")
				a.cfg.HidePreview = false
				m.shortcut('1', true, false, false)
			case 11:
				m.moveFocus(36, false)
			case 12:
				check(a.v.Selected == 1 && !a.v.ParentFocus, fmt.Sprintf("Home should pick first file (%d rows, %d selected)", len(a.order), a.v.Selected))
				m.moveFocus(38, false)
			case 13:
				check(a.v.ParentFocus && a.v.Selected == 0, "parent is not a file")
				shot("go-parent")
				m.moveFocus(40, false)
			case 14:
				check(!a.v.ParentFocus && a.v.Selected == 1 && a.anchor == a.order[0], "down to first")
			case 16:
				shot("go-properties")
				check(m.ui("debug_widget_is_visible", m.find("itemProperties")) != 0, "no properties button")
				m.moveFocus(35, false)
			case 20:
				check(a.v.Preview.Selectable, "no plain text")
				m.ui("window_focus_widget", m.win, m.find("plainPreview"))
				shot("go-text-start")
				for _, k := range []uintptr{40, 34, 35} {
					check(key(0x100, k, 0) == 1, "text did not consume scroll key")
				}
			case 21:
				shot("go-text-end")
				check(a.anchor == a.order[1], "scroll changed selection")
				for _, k := range []uintptr{38, 33, 36} {
					check(key(0x100, k, 0) == 1, "text did not consume scroll key")
				}
				key(0x100, 27, 0)
				click("viewMode")
			case 23:
				check(m.picker.open, "view panel missing")
				check(key(0x100, 35, 40) == 1, "End in view panel")
				shot("go-picker-end")
				check(key(0x100, 13, 40) == 1, "activate last control")
			case 25:
				check(a.v.SortKey != "name", "sorting not reached")
				m.closeViewPicker()
				m.ui("debug_set_menu_autoclose", 0)
			case 26:
				check(m.popup(a.menuFor(-1), 90, 130), "empty menu not found")
			case 27:
				path := wide(filepath.Join(shots, "go-background.png"))
				isOpen := m.ui("debug_menu_is_open", m.win)
				count := int32(m.ui("debug_menu_item_count", m.win))
				rc := int32(m.ui("debug_screenshot_menu", m.win, uintptr(unsafe.Pointer(path))))
				check(count > 6 && rc == 0, fmt.Sprintf("menu items=%d shot=%d open=%d", count, rc, isOpen))
				if os.Getenv("FOLDARC_TEST_PROVIDERS") == "1" {
					index := count - 1
					check(int32(m.ui("debug_menu_open_submenu_path", m.win, uintptr(unsafe.Pointer(&index)), 1)) == 0, "provider menu did not expand")
					waitProvidersUntil = time.Now().Add(5 * time.Second)
				}
			case 28:
				if !waitProvidersUntil.IsZero() {
					index := int32(m.ui("debug_menu_item_count", m.win)) - 1
					child := uintptr(unsafe.Pointer(&index))
					items := int32(m.ui("debug_menu_item_count_at", m.win, child, 1))
					if items == 1 && time.Now().Before(waitProvidersUntil) {
						return 0
					}
					check(items > 1, fmt.Sprintf("provider menu still empty (%d rows)", items))
					path := wide(filepath.Join(shots, "go-extensions.png"))
					check(int32(m.ui("debug_screenshot_submenu_path", m.win, child, 1, uintptr(unsafe.Pointer(path)))) == 0, "provider menu screenshot")
				}
				m.ui("menu_close", m.win)
				m.ui("debug_set_menu_autoclose", 1)
				check(m.shortcut(36, false, false, true), "Alt+Home not handled")
			case 30:
				check(a.v.Screen == "home", "Alt+Home did not return home")
			}
			stage++
			if fail != nil || stage > 30 {
				if fail != nil {
					t.Log(fail)
				}
				user.NewProc("KillTimer").Call(hwnd, timer)
				m.ui("window_destroy", m.win)
			}
			return 0
		})
		if ok, _, err := user.NewProc("SetTimer").Call(owner, timer, 130, step); ok == 0 {
			fail = err
			user.NewProc("PostMessageW").Call(owner, 0x0010, 0, 0)
		}
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if fail != nil {
		t.Fatal(fail)
	}
	if stage != 31 {
		t.Fatal("window closed during keyboard test")
	}
}

func runKeyboardDesktop(t *testing.T, shots string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("FoldArcKeys-%d-%d", os.Getpid(), time.Now().UnixNano())
	t.Setenv("FOLDARC_TEST_DESKTOP", name)
	d := wide(name)
	desk, _, err := user.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(d)), 0, 0, 0, 0x01ff, 0)
	if desk == 0 {
		t.Fatal(err)
	}
	defer user.NewProc("CloseDesktop").Call(desk)
	si := windows.StartupInfo{Desktop: d, Flags: windows.STARTF_USESHOWWINDOW, ShowWindow: windows.SW_HIDE}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	log := filepath.Join(shots, "keyboard-test.log")
	cmd := windows.ComposeCommandLine([]string{exe, "-test.run", "^TestDesktopKeyboard$", "-test.timeout", "18s", "-test.v"})
	out, err := os.Create(log)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	handle := windows.Handle(out.Fd())
	if err = windows.SetHandleInformation(handle, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
		t.Fatal(err)
	}
	si.Flags |= windows.STARTF_USESTDHANDLES
	si.StdOutput, si.StdErr = handle, handle
	if err = windows.CreateProcess(wide(exe), wide(cmd), nil, nil, true, windows.CREATE_NO_WINDOW, nil, nil, &si, &pi); err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(pi.Thread)
	defer windows.CloseHandle(pi.Process)
	status, err := windows.WaitForSingleObject(pi.Process, 21000)
	if err != nil || status != windows.WAIT_OBJECT_0 {
		windows.TerminateProcess(pi.Process, 1)
		t.Fatalf("keyboard test process timeout %v", err)
	}
	var exit uint32
	if err = windows.GetExitCodeProcess(pi.Process, &exit); err != nil || exit != 0 {
		data, _ := os.ReadFile(log)
		t.Fatalf("keyboard process %d %v %s", exit, err, data)
	}
}
