//go:build !portable

package main

import (
	"archive/zip"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func enterTestDesktop(t *testing.T) {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	thread := uintptr(windows.GetCurrentThreadId())
	original, _, err := user.NewProc("GetThreadDesktop").Call(thread)
	if original == 0 {
		t.Fatal(err)
	}
	name := wide(fmt.Sprintf("FoldArcBench-%d-%d", os.Getpid(), time.Now().UnixNano()))
	desk, _, err := user.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x01ff, 0)
	if desk == 0 {
		t.Fatal(err)
	}
	t.Cleanup(func() { user.NewProc("CloseDesktop").Call(desk) })
	set := user.NewProc("SetThreadDesktop")
	if ok, _, err := set.Call(desk); ok == 0 {
		t.Fatal(err)
	}
	t.Cleanup(func() { set.Call(original) })
}

// Run in a dedicated test process with tools/performance.py --dll.
// No SwitchDesktop, global input, clipboard capture or saved preferences.
func TestDesktopPerformance(t *testing.T) {
	if os.Getenv("FOLDARC_BENCH_DESKTOP") != "1" {
		t.Skip("opt-in native desktop benchmark")
	}
	tmp := t.TempDir()
	t.Setenv("FOLDARC_CONFIG_DIR", filepath.Join(tmp, "settings"))
	t.Setenv("FOLDARC_SMOKE", "")
	path := filepath.Join(tmp, "sample.zip")
	writeDesktopFixture(t, path)
	enterTestDesktop(t)

	a := newApp()
	defer a.shutdown()
	a.cfg.Clip.State, a.cfg.Station.State = installedOff, installedOff
	a.history.launching = true
	a.drop([]string{path})
	var bench desktopRun
	if err := runDesktop(a, bench.start, false); err != nil {
		t.Fatal(err)
	}
	if bench.err != nil {
		t.Fatal(bench.err)
	}
	if !bench.done {
		t.Fatal("window closed before benchmark completed")
	}
	for _, key := range slices.Sorted(maps.Keys(bench.samples)) {
		s := bench.samples[key]
		slices.Sort(s)
		fmt.Printf("BenchmarkDesktop/%s-%d %d %d ns/op %d p95-ns %d max-ns\n",
			key, runtime.GOMAXPROCS(0), len(s), s[len(s)/2], s[(95*len(s)-1)/100], s[len(s)-1])
	}
}

func writeDesktopFixture(t *testing.T, path string) {
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := zip.NewWriter(f)
	for i := 0; i < 12080; i++ {
		name := fmt.Sprintf("Report-%02d-%05d.txt", i%100, i)
		if i < 80 {
			name = fmt.Sprintf("Folder-%02d/item.txt", i)
		}
		dst, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprint(dst, i); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

type desktopRun struct {
	samples map[string][]int64
	err     error
	done    bool
}

func (b *desktopRun) start(m *listMouse) {
	const timer = 0x5af2
	const rounds = 24
	a := m.a
	b.samples = map[string][]int64{}
	send, paint := user.NewProc("SendMessageW"), user.NewProc("UpdateWindow")
	kernel := syscall.NewLazyDLL("kernel32.dll")
	var hz int64
	kernel.NewProc("QueryPerformanceFrequency").Call(uintptr(unsafe.Pointer(&hz)))
	counter := kernel.NewProc("QueryPerformanceCounter")
	now := func() int64 {
		var value int64
		counter.Call(uintptr(unsafe.Pointer(&value)))
		return value
	}
	n := 0
	running := false
	// Alternate actions so a no-op (e.g. all when already selected)
	// cannot make an expensive interaction look cheap. Warm up twice.
	step := syscall.NewCallback(func(hwnd, _, _, _ uintptr) uintptr {
		if running || b.done || a.v.Opening || a.v.Busy {
			return 0
		}
		running = true
		defer func() { running = false }()
		if n == rounds+2 || !a.v.listing() || len(a.order) != 12080 {
			b.done = true
			if n != rounds+2 || len(a.order) != 12080 || !a.v.listing() {
				b.err = fmt.Errorf("unexpected view before round %d: %d entries, %s", n, len(a.order), a.v.Status)
			}
			user.NewProc("KillTimer").Call(hwnd, timer)
			m.ui("window_destroy", m.win)
			return 0
		}
		measure := func(key string, c command, point uintptr) {
			start := now()
			if c.Op != "" {
				a.act(c)
			} else {
				send.Call(hwnd, 0x0200, 0, point) // WM_MOUSEMOVE
			}
			m.flushInput()
			paint.Call(hwnd)
			ns := (now() - start) * 1e9 / hz
			if n >= 2 {
				b.samples[key] = append(b.samples[key], ns)
			}
		}
		scale := scaleFor(hwnd)
		for _, id := range []string{"treeScroll", "listBody"} {
			r := m.rect(m.find(id))
			if r.r <= r.l || r.b <= r.t {
				b.err = fmt.Errorf("empty %s viewport", id)
				n = rounds + 2
				return 0
			}
			x, y := uintptr((r.l+70)/scale), uintptr((r.t+88)/scale)
			measure("CrossPane", command{}, x|(y<<16))
		}
		if dirs := a.b.tree.dirs[rootID]; dirs == nil || len(dirs.dirs) != 80 {
			b.err = fmt.Errorf("missing fixture directories")
			n = rounds + 2
			return 0
		}
		dir := a.b.tree.dirs[rootID].dirs[0]
		measure("Select", command{Op: "select", Index: a.order[2+n%12]}, 0)
		ok := len(a.selection) == 1
		measure("All", command{Op: "all"}, 0)
		ok = ok && len(a.selection) == 12080
		measure("None", command{Op: "none"}, 0)
		measure("Sort", command{Op: "sort", Text: "size"}, 0)
		measure("Scroll", command{Op: "scroll", Index: 24 + n*7}, 0)
		ok = ok && len(a.selection) == 0 && a.sortBy == "size" && a.nav.offset > 0
		measure("Search", command{Op: "search", Text: "Report-02"}, 0)
		ok = ok && a.v.MatchCount == 120
		measure("Reset", command{Op: "search"}, 0)
		measure("Folder", command{Op: "dir", Index: dir}, 0)
		ok = ok && a.nav.dir == dir && len(a.order) == 1
		measure("Up", command{Op: "up"}, 0)
		if !ok || a.nav.dir != rootID {
			b.err = fmt.Errorf("view or selection did not follow commands in round %d", n)
			n = rounds + 2
			return 0
		}
		n++
		return 0
	})
	if ok, _, err := user.NewProc("SetTimer").Call(owner, timer, 32, step); ok == 0 {
		b.err = err
		user.NewProc("PostMessageW").Call(owner, 0x0010, 0, 0)
	}
}
