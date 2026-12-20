//go:build !portable

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"
)

func (a *app) dropLocal(paths []string, ctrl, shift bool) {
	if len(paths) == 0 || a.b == nil || sameDropLocation(paths, a.b.file) {
		return
	}
	if ctrl != shift {
		a.putLocalFiles(paths, shift, 0)
		return
	}
	detail := filepath.Base(paths[0])
	if len(paths) > 1 {
		detail = fmt.Sprintf("%s  ·  %d 项", detail, len(paths))
	}
	dir := a.b.file
	if !describeLocation(dir).filesystem() {
		dir = "请选择目标文件夹"
	}
	a.ask(decision{Transfer: true, Title: "如何处理拖入的文件？", Detail: detail, Note: dir, Primary: "复制", Secondary: "移动"}, func(choice int, _ string) {
		if choice == 1 || choice == 2 {
			a.putLocalFiles(paths, choice == 2, 0)
		}
	})
}

func clipboardCut(effect []byte) bool {
	// Only an explicit move is a cut. Unknown and combined effects are copies.
	return len(effect) >= 4 && binary.LittleEndian.Uint32(effect) == dropMove
}

func (a *app) pasteLocalFiles() { a.pasteToFolder("") }
func (a *app) pasteToFolder(dest string) {
	if ok, _, _ := user.NewProc("OpenClipboard").Call(owner); ok == 0 {
		a.status("剪贴板暂时不可用", true)
		return
	}
	paths, err := readDropFiles()
	effect, _ := clipboardBytes(dropEffectFormat())
	seq, _, _ := user.NewProc("GetClipboardSequenceNumber").Call()
	user.NewProc("CloseClipboard").Call()
	if err != nil {
		a.status(err.Error(), true)
		return
	}
	a.transferToFolder(paths, clipboardCut(effect), seq, dest)
}

// Never clear a clipboard replaced while the Shell was working.
func finishCut(seq uintptr) {
	if seq == 0 {
		return
	}
	if ok, _, _ := user.NewProc("OpenClipboard").Call(owner); ok == 0 {
		return
	}
	defer user.NewProc("CloseClipboard").Call()
	if n, _, _ := user.NewProc("GetClipboardSequenceNumber").Call(); n == seq {
		user.NewProc("EmptyClipboard").Call()
	}
}

func (a *app) putLocalFiles(paths []string, move bool, seq uintptr) {
	a.transferToFolder(paths, move, seq, "")
}
func (a *app) transferToFolder(paths []string, move bool, seq uintptr, destination string) {
	if !a.v.listing() || a.b == nil || !a.b.local || !a.v.Local || a.v.Busy || a.v.Dialog != nil || len(paths) == 0 {
		return
	}
	source := a.b.file
	dest, op := source, "refresh"
	if destination != "" {
		dest = destination
	}
	if !describeLocation(dest).filesystem() {
		pick := a.pick("folder", "")
		if len(pick) == 0 {
			return
		}
		dest, op = pick[0], "dir"
	}
	title := "正在复制…"
	if move {
		title = "正在移动…"
	}
	hwnd := owner
	a.run(title, func(ctx context.Context, _ progress) (func(), error) {
		focus := filepath.Base(paths[0])
		if _, err := os.Lstat(filepath.Join(dest, focus)); !os.IsNotExist(err) {
			// A collision may cause Explorer to choose a different name.
			// Do not select the old file as if we just pasted it.
			focus = ""
		}
		if err := shellTransfer(ctx, hwnd, dest, paths, move); err != nil {
			return nil, err
		}
		if move && seq != 0 {
			for _, p := range paths {
				if _, err := os.Lstat(p); !os.IsNotExist(err) {
					seq = 0
					break
				}
			}
		}
		return func() {
			if move {
				finishCut(seq)
			}
			if destination != "" && fileKey(source) != fileKey(dest) {
				a.disk.resetFolders()
				a.exploreThen(source, "", "refresh", func() { a.status("操作完成  ·  "+dest, false) })
			} else {
				a.explore(dest, focus, op)
			}
		}, nil
	})
}

func transferError(hr uintptr) error {
	return fmt.Errorf("文件操作失败 · 0x%08X", uint32(hr))
}

func filesystemItem(path string) (*com, error) {
	iid := guid{0x43826d1e, 0xe718, 0x42ee, [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
	var item *com
	hr, _, _ := shell.NewProc("SHCreateItemFromParsingName").Call(uintptr(unsafe.Pointer(wide(path))), 0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&item)))
	if int32(hr) < 0 || item == nil {
		return nil, fmt.Errorf("%s · %w", filepath.Base(path), transferError(hr))
	}
	return item, nil
}

// Queue the whole batch before touching disk. Let Explorer handle cross-volume
// moves, progress and cancellation. Conflicts keep both items, including folders.
func shellTransfer(ctx context.Context, hwnd uintptr, dest string, paths []string, move bool) error {
	if len(paths) > maxTransferItems || !filepath.IsAbs(dest) {
		return errors.New("请选择有效的文件或文件夹")
	}
	// FOF_RENAMEONCOLLISION | FOFX_PRESERVEFILEEXTENSIONS
	flags := uintptr(8 | 0x00200000)
	if hwnd != 0 {
		flags |= 0x20000000
	} // FOFX_ADDUNDORECORD
	return fileOperation(ctx, hwnd, flags, func(op *com) error {
		var hr uintptr
		target, err := filesystemItem(dest)
		if err != nil {
			return err
		}
		defer target.call(2)
		method := 16 // CopyItem
		if move {
			method = 14
		} // MoveItem
		seen := make(map[string]bool, len(paths))
		count := 0
		for _, src := range paths {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !filepath.IsAbs(src) || filepath.Dir(src) == src {
				return errors.New("请选择有效的文件或文件夹")
			}
			key := fileKey(src)
			if seen[key] || move && fileKey(filepath.Dir(src)) == fileKey(dest) {
				continue
			}
			seen[key] = true
			if rel, err := filepath.Rel(src, dest); err == nil && filepath.IsLocal(rel) {
				return errors.New("目标位于源目录内")
			}
			item, err := filesystemItem(src)
			if err != nil {
				return err
			}
			hr = op.call(method, uintptr(unsafe.Pointer(item)), uintptr(unsafe.Pointer(target)), 0, 0)
			item.call(2)
			if int32(hr) < 0 {
				return transferError(hr)
			}
			count++
		}
		if count == 0 {
			return errNoQueuedItems
		}
		return nil
	})
}

var errNoQueuedItems = errors.New("empty Shell operation")

// All items are validated and queued before PerformOperations. Keep the
// apartment, owner, cancellation and abort handling identical for all verbs.
func fileOperation(ctx context.Context, hwnd, flags uintptr, queue func(*com) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
	if int32(hr) < 0 {
		return transferError(hr)
	}
	defer ole.NewProc("CoUninitialize").Call()
	cls := guid{0x3ad05575, 0x8857, 0x4850, [8]byte{0x92, 0x77, 0x11, 0xb8, 0x5b, 0xdb, 0x8e, 0x09}}
	iid := guid{0x947aab5f, 0x0a5c, 0x4c13, [8]byte{0xb4, 0xd6, 0x4b, 0xf7, 0x83, 0x6f, 0xc9, 0xf8}}
	var op *com
	hr, _, _ = ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&op)))
	if int32(hr) < 0 || op == nil {
		return transferError(hr)
	}
	defer op.call(2)
	if hwnd != 0 {
		if hr = op.call(9, hwnd); int32(hr) < 0 {
			return transferError(hr)
		}
	} else {
		flags |= 0x4 | 0x400
	}
	if hr = op.call(5, flags); int32(hr) < 0 {
		return transferError(hr)
	}
	if err := queue(op); err != nil {
		if err == errNoQueuedItems {
			return ctx.Err()
		}
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if hr = op.call(21); int32(hr) < 0 {
		return transferError(hr)
	}
	var aborted int32
	if hr = op.call(22, uintptr(unsafe.Pointer(&aborted))); int32(hr) < 0 {
		return transferError(hr)
	}
	if aborted != 0 {
		return context.Canceled
	}
	return nil
}
