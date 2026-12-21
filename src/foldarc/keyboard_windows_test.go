//go:build !portable

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"
)

// The real controls and key handlers run on an isolated desktop. No input
// injection into other windows, no persisted preferences or Shell launches.
func TestDesktopKeyboard(t *testing.T) {
	shots := os.Getenv("FOLDARC_KEYBOARD_CHECK")
	if shots == "" {
		t.Skip("set FOLDARC_KEYBOARD_CHECK to the screenshot directory")
	}
	tmp := t.TempDir()
	t.Setenv("FOLDARC_CONFIG_DIR", filepath.Join(tmp, "settings"))
	t.Setenv("FOLDARC_SMOKE", "")
	enterTestDesktop(t)
	sample := filepath.Join(tmp, "sample")
	if err := os.Mkdir(sample, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sample, "example.txt"), []byte("FoldArc"), 0600); err != nil {
		t.Fatal(err)
	}
	a := newApp()
	defer a.shutdown()
	a.cfg.Clip.State, a.cfg.Station.State = installedOff, installedOff
	a.history.launching = true
	a.explore(sample, "", "start")
	awaitOpen(t, a)
	stage := 0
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
			}
			stage++
			if fail != nil || stage > 10 {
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
	if stage != 11 {
		t.Fatal("window closed during keyboard test")
	}
}
