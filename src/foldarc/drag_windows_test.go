//go:build !portable

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

func TestDragInvalidPaths(t *testing.T) {
	for _, paths := range [][]string{nil, {""}, {"relative.txt"}, {"C:\\a\x00b"}} {
		if _, err := dragPayload(paths); err == nil {
			t.Fatalf("accepted %q", paths)
		}
	}
}

// An OLE refusal must not be retried through the legacy HDROP receiver.
func TestManagerDropSingleReceiver(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const acceptFiles = 0x10 // WS_EX_ACCEPTFILES
	hwnd, _, err := user.NewProc("CreateWindowExW").Call(acceptFiles, uintptr(unsafe.Pointer(wide("STATIC"))), 0, 0, 0, 0, 10, 10, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer user.NewProc("DestroyWindow").Call(hwnd)
	old := owner
	owner = hwnd
	defer func() { owner = old }()
	revoke := (&listMouse{}).installDropTarget(nil)
	defer revoke()
	style, _, _ := user.NewProc("GetWindowLongW").Call(hwnd, ^uintptr(19)) // GWL_EXSTYLE
	if legacy := style&acceptFiles != 0; legacy != (unsafe.Sizeof(uintptr(0)) != 8) {
		t.Fatalf("unexpected legacy file receiver, exstyle=%#x", style)
	}
}

func TestShellDragMovePolicy(t *testing.T) {
	a := newApp()
	dir := t.TempDir()
	a.b = &book{kind: "folder", file: dir, local: true}
	if !a.movableDrag() {
		t.Fatal("local drag cannot be moved")
	}
	a.b.shelf = &shelfListing{}
	if a.movableDrag() {
		t.Fatal("plugin records must be copy-only")
	}
	a.b.shelf = nil
	a.sources = &sourceBrowser{}
	if a.movableDrag() {
		t.Fatal("draft sources must be copy-only")
	}
	a.sources = nil
	a.treeCopies = []treeCopy{{dir: dir}}
	if a.movableDrag() {
		t.Fatal("staged inputs must be copy-only")
	}
	a.treeCopies = nil
	a.b.local = false
	if a.movableDrag() {
		t.Fatal("virtual folders must be copy-only")
	}
	a.b = &book{kind: "zip", file: filepath.Join(dir, "a.zip")}
	if a.movableDrag() {
		t.Fatal("archive members must be copy-only")
	}
}

// Exercise OLE and the receiving shell's decoder without controlling the
// pointer, displaying a window or changing the clipboard.
func TestShellDragData(t *testing.T) {
	root := t.TempDir()
	paths := []string{filepath.Join(root, "相册 📁"), filepath.Join(root, "文件 1.txt")}
	if err := os.Mkdir(paths[0], 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths[1], []byte("copy"), 0600); err != nil {
		t.Fatal(err)
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := ole.NewProc("OleInitialize").Call(0)
	if int32(hr) < 0 {
		t.Fatalf("OleInitialize: %08X", uint32(hr))
	}
	defer ole.NewProc("OleUninitialize").Call()
	data, err := newDragData(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer data.call(2)
	if !attachDragImage(data, paths, nil) {
		t.Fatal("missing multiple-file drag image")
	}
	format := dragFormat{id: cfHDROP, aspect: 1, index: -1, medium: tymedHGlobal}
	hr, _, _ = syscall.SyscallN(data.vt[5], uintptr(unsafe.Pointer(data)), uintptr(unsafe.Pointer(&format)))
	if hr != 0 {
		t.Fatalf("QueryGetData: %08X", uint32(hr))
	}
	// The target may request and release the same format more than once.
	for range 2 {
		var medium dragMedium
		hr, _, _ = syscall.SyscallN(data.vt[3], uintptr(unsafe.Pointer(data)), uintptr(unsafe.Pointer(&format)), uintptr(unsafe.Pointer(&medium)))
		if hr != 0 {
			t.Fatalf("GetData: %08X", uint32(hr))
		}
		checkShellPaths(t, &medium, paths)
	}
}

func checkShellPaths(t *testing.T, medium *dragMedium, paths []string) {
	t.Helper()
	defer ole.NewProc("ReleaseStgMedium").Call(uintptr(unsafe.Pointer(medium)))
	if medium.kind != tymedHGlobal || medium.handle == 0 {
		t.Fatalf("unexpected STGMEDIUM: %+v", medium)
	}
	query := shell.NewProc("DragQueryFileW")
	n, _, _ := query.Call(medium.handle, 0xffffffff, 0, 0)
	if int(n) != len(paths) {
		t.Fatalf("expected %d paths, got %d", len(paths), n)
	}
	for i, want := range paths {
		length, _, _ := query.Call(medium.handle, uintptr(i), 0, 0)
		buf := make([]uint16, length+1)
		query.Call(medium.handle, uintptr(i), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if got := syscall.UTF16ToString(buf); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}
