//go:build !portable

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	cfHDROP      = 15
	tymedHGlobal = 1
	dropCopy     = 1
	dragDropOK   = 0x40100 // DRAGDROP_S_DROP
)

// Win32 FORMATETC and STGMEDIUM, respectively. The target device and
// pUnkForRelease are NULL. OLE owns the HGLOBAL once SetData succeeds.
type dragFormat struct {
	id     uint16
	device uintptr
	aspect uint32
	index  int32
	medium uint32
}
type dragMedium struct {
	kind            uint32
	handle, release uintptr
}

var (
	dragKernel     = syscall.NewLazyDLL("kernel32.dll")
	dragAlloc      = dragKernel.NewProc("GlobalAlloc")
	dragLock       = dragKernel.NewProc("GlobalLock")
	dragUnlock     = dragKernel.NewProc("GlobalUnlock")
	dragFree       = dragKernel.NewProc("GlobalFree")
	dragCopyMemory = dragKernel.NewProc("RtlMoveMemory")
)

// DROPFILES followed by NUL-terminated UTF-16 paths and a final extra NUL.
func dragPayload(paths []string) ([]uint16, error) {
	if len(paths) == 0 {
		return nil, errors.New("请先选择要拖出的文件")
	}
	buf := make([]uint16, 10)
	buf[0] = 20 // pFiles, in bytes
	buf[8] = 1  // fWide
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			return nil, errors.New("拖出需要完整文件路径")
		}
		u, err := syscall.UTF16FromString(filepath.Clean(path))
		if err != nil {
			return nil, err
		}
		buf = append(buf, u...)
	}
	return append(buf, 0), nil
}

func setDragData(data *com, id uint16, payload []uint16) error {
	size := uintptr(len(payload)) * 2
	h, _, err := dragAlloc.Call(0x42, size) // GMEM_MOVEABLE | GMEM_ZEROINIT
	if h == 0 {
		return fmt.Errorf("无法分配拖放缓冲区: %w", err)
	}
	p, _, err := dragLock.Call(h)
	if p == 0 {
		dragFree.Call(h)
		return fmt.Errorf("无法写入拖放缓冲区: %w", err)
	}
	dragCopyMemory.Call(p, uintptr(unsafe.Pointer(&payload[0])), size)
	dragUnlock.Call(h)
	format := dragFormat{id: id, aspect: 1, index: -1, medium: tymedHGlobal}
	medium := dragMedium{kind: tymedHGlobal, handle: h}
	// IDataObject::SetData(..., TRUE). No pointer to Go memory is retained.
	hr, _, _ := syscall.SyscallN(data.vt[7], uintptr(unsafe.Pointer(data)), uintptr(unsafe.Pointer(&format)), uintptr(unsafe.Pointer(&medium)), 1)
	if int32(hr) < 0 {
		dragFree.Call(h)
		return fmt.Errorf("无法设置拖放数据 (%08X)", uint32(hr))
	}
	return nil
}

func newDragData(paths []string) (*com, error) {
	payload, err := dragPayload(paths)
	if err != nil {
		return nil, err
	}
	iid := guid{0x10e, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}} // IID_IDataObject
	var data *com
	hr, _, _ := shell.NewProc("SHCreateDataObject").Call(0, 0, 0, 0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&data)))
	if int32(hr) < 0 || data == nil {
		return nil, fmt.Errorf("无法创建拖放对象 (%08X)", uint32(hr))
	}
	if err = setDragData(data, cfHDROP, payload); err != nil {
		data.call(2)
		return nil, err
	}
	return data, nil
}

// Call on the UI thread during the mouse gesture, with extracted paths that
// remain usable after a drop. Some shell targets finish copying asynchronously.
func dragOut(hwnd uintptr, paths []string, card *dragCard, local bool) (result uint32, err error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := ole.NewProc("OleInitialize").Call(0)
	if int32(hr) < 0 {
		return 0, fmt.Errorf("无法初始化拖放 (%08X)", uint32(hr))
	}
	defer ole.NewProc("OleUninitialize").Call()
	data, err := newDragData(paths)
	if err != nil {
		return 0, err
	}
	defer data.call(2)

	// Extraction can outlast the gesture. Never start a drag after button-up.
	button := uintptr(1)
	if swap, _, _ := user.NewProc("GetSystemMetrics").Call(23); swap != 0 {
		button = 2
	}
	if state, _, _ := user.NewProc("GetAsyncKeyState").Call(button); state&0x8000 == 0 {
		return 0, nil
	}

	attachDragImage(data, paths, card)
	// Only regular files in a local directory may be moved. Never let a
	// recipient move a reference, plugin record, draft input or extraction.
	allowed := uintptr(dropCopy)
	if local {
		if id := dropEffectFormat(); id != 0 && setDragData(data, uint16(id), []uint16{dropCopy, 0}) == nil {
			allowed |= dropMove
		}
	}
	var effect uint32
	hr, _, _ = shell.NewProc("SHDoDragDrop").Call(hwnd, uintptr(unsafe.Pointer(data)), 0, allowed, uintptr(unsafe.Pointer(&effect)))
	if int32(hr) < 0 {
		return 0, fmt.Errorf("拖放失败 (%08X)", uint32(hr))
	}
	if uint32(hr) != dragDropOK {
		return 0, nil
	}
	return effect & uint32(allowed), nil
}
