//go:build !portable && amd64

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

type oleMonitorWindow struct{ hwnd, monitor, dpi uintptr }

// No DoDragDrop, pointer input, clipboard, visible window or shell image.
// Use only this thread's two real HWNDs and the registered in-process target.
func TestOLEMixedMonitorDrop(t *testing.T) {
	if os.Getenv("FOLDARC_TEST_OLE_DPI") != "1" {
		t.Skip("opt in on a mixed-DPI desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	awareness := user.NewProc("SetThreadDpiAwarenessContext")
	if awareness.Find() != nil {
		t.Skip("requires per-monitor DPI awareness")
	}
	prev, _, err := awareness.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2
	if prev == 0 {
		t.Fatal(err)
	}
	defer awareness.Call(prev)
	var centers [][2]int32
	cb := syscall.NewCallback(func(_, _ uintptr, r *[4]int32, _ uintptr) uintptr {
		centers = append(centers, [2]int32{r[0] + (r[2]-r[0])/2, r[1] + (r[3]-r[1])/2})
		return 1
	})
	if ok, _, e := user.NewProc("EnumDisplayMonitors").Call(0, 0, cb, 0); ok == 0 {
		t.Fatal(e)
	}
	if len(centers) < 2 {
		t.Skip("requires separate monitors")
	}
	var windows []oleMonitorWindow
	for _, c := range centers {
		h, _, e := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(wide("STATIC"))), 0, 0x80000000, uintptr(c[0]-180), uintptr(c[1]-130), 360, 260, 0, 0, 0, 0)
		if h == 0 {
			t.Fatal(e)
		}
		defer user.NewProc("DestroyWindow").Call(h)
		mon, _, _ := user.NewProc("MonitorFromWindow").Call(h, 0)
		dpi, _, _ := windowDPI.Call(h)
		visible, _, _ := user.NewProc("IsWindowVisible").Call(h)
		if mon == 0 || dpi == 0 || visible != 0 {
			t.Fatalf("invalid hidden HWND monitor=%x dpi=%d visible=%d", mon, dpi, visible)
		}
		windows = append(windows, oleMonitorWindow{h, mon, dpi})
	}
	for _, w := range windows[1:] {
		if w.monitor != windows[0].monitor && w.dpi != windows[0].dpi {
			checkOLEMonitorDrop(t, windows[0], w)
			checkOLEMonitorDrop(t, w, windows[0])
			return
		}
	}
	t.Skip("no pair of monitors with different window DPI")
}

func checkOLEMonitorDrop(t *testing.T, src, dst oleMonitorWindow) {
	t.Helper()
	screen := func(w oleMonitorWindow, x, y int32) uintptr {
		p := [2]int32{x * int32(w.dpi) / 96, y * int32(w.dpi) / 96}
		if ok, _, e := user.NewProc("ClientToScreen").Call(w.hwnd, uintptr(unsafe.Pointer(&p))); ok == 0 {
			t.Fatal(e)
		}
		mon, _, _ := user.NewProc("MonitorFromPoint").Call(uintptr(uint32(p[0]))|uintptr(uint32(p[1]))<<32, 0)
		if mon != w.monitor {
			t.Fatalf("wrong monitor for %v", p)
		}
		return uintptr(uint32(p[0])) | uintptr(uint32(p[1]))<<32
	}
	start := screen(src, 56, 56)
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "文 件 #%.txt"), filepath.Join(dir, "目录 📁")}
	if e := os.WriteFile(paths[0], []byte("sample"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(paths[1], 0700); e != nil {
		t.Fatal(e)
	}
	a := &app{b: &book{local: true, kind: "folder", file: dir}}
	a.v.Screen = "list"
	a.v.Collection, a.v.Local = true, true
	a.cfg.HideTree = true
	a.v.Locations = []locationTile{{Name: t.TempDir()}, {Name: t.TempDir()}}
	m := &listMouse{a: a, enabled: func() bool { return true }}
	m.geometry.Drive = driveLayout{Columns: 2, Tile: 60, Height: 64}
	m.find = func(key string) uintptr { return map[string]uintptr{"driveScroll": 1, "driveTile": 2}[key] }
	// Supply deterministic logical bounds only. Production handles screen
	// conversion, scaling, hit testing, effect negotiation and CF_HDROP.
	m.ui = func(name string, args ...uintptr) uintptr {
		if name == "widget_get_rect" {
			r := map[uintptr]bounds{1: {0, 0, 160, 100}, 2: {20, 20, 80, 84}}[args[1]]
			dragCopyMemory.Call(args[0], uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r))
		}
		return 0
	}
	old := owner
	owner = dst.hwnd
	defer func() { owner = old }()
	var got []string
	var copyOnly, shift bool
	count := 0
	revoke := m.installDropTarget(func(p []string, c, s bool) { count++; got, copyOnly, shift = p, c, s })
	defer revoke()
	// The property is borrowed only while our own registration is alive.
	raw, _, _ := user.NewProc("GetPropW").Call(dst.hwnd, uintptr(unsafe.Pointer(wide("OleDropTargetInterface"))))
	if raw == 0 {
		t.Fatal("registered in-process OLE target unavailable")
	}
	var target *com
	dragCopyMemory.Call(uintptr(unsafe.Pointer(&target)), uintptr(unsafe.Pointer(&raw)), unsafe.Sizeof(raw))
	data, e := newDragData(paths)
	if e != nil {
		t.Fatal(e)
	}
	defer data.call(2)
	for i, x := range []int32{72, 88} {
		drop := screen(dst, x, 48)
		effect := uint32(dropCopy)
		if hr := target.call(3, uintptr(unsafe.Pointer(data)), 1, start, uintptr(unsafe.Pointer(&effect))); hr != 0 {
			t.Fatalf("DragEnter: %#x", hr)
		}
		effect = dropCopy
		if hr := target.call(4, 1, screen(dst, 160-x, 48), uintptr(unsafe.Pointer(&effect))); hr != 0 || effect != dropCopy {
			t.Fatalf("DragOver: %#x effect=%d", hr, effect)
		}
		effect = dropCopy
		if hr := target.call(6, uintptr(unsafe.Pointer(data)), 4, drop, uintptr(unsafe.Pointer(&effect))); hr != 0 || effect != dropCopy || count != i+1 || !copyOnly || shift || !reflect.DeepEqual(paths, got) || m.dropFolder != a.v.Locations[i].Name {
			t.Fatalf("Drop: %#x effect=%d count=%d copy=%t shift=%t paths=%q folder=%q expected=%q", hr, effect, count, copyOnly, shift, got, m.dropFolder, a.v.Locations[i].Name)
		}
		t.Logf("%d -> %d DPI, screen (%d,%d) -> (%d,%d), logical (%d,48), destination=%d, files=%d", src.dpi, dst.dpi, int32(start), int32(start>>32), int32(drop), int32(drop>>32), x, i, len(got))
	}
}
