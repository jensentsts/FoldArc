//go:build !portable

package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime"
	"time"
	"unsafe"
)

const dropMove = 2

func dropEffectFormat() uintptr {
	id, _, _ := user.NewProc("RegisterClipboardFormatW").Call(uintptr(unsafe.Pointer(wide("Preferred DropEffect"))))
	return id
}

func readDropFiles() ([]string, error) {
	h, _, _ := user.NewProc("GetClipboardData").Call(cfHDROP)
	return dropFilePaths(h)
}

func dropFilePaths(h uintptr) ([]string, error) {
	if h == 0 {
		return nil, errors.New("剪贴板没有文件")
	}
	query := shell.NewProc("DragQueryFileW")
	count, _, _ := query.Call(h, 0xffffffff, 0, 0)
	if count == 0 || count > maxTransferItems {
		return nil, errors.New("剪贴板文件数异常")
	}
	files := make([]string, 0, count)
	for i := uintptr(0); i < count; i++ {
		n, _, _ := query.Call(h, i, 0, 0)
		if n == 0 || n > 32767 {
			return nil, errors.New("剪贴板文件路径无效")
		}
		p := make([]uint16, n+1)
		read, _, _ := query.Call(h, i, uintptr(unsafe.Pointer(&p[0])), n+1)
		if read != n {
			return nil, errors.New("剪贴板文件路径无效")
		}
		files = append(files, readWide(&p[0]))
	}
	return files, nil
}

// CF_HDROP is eagerly rendered. The file list stays usable after the app exits.
func copyTransfer(paths []string, effect uint16) error {
	payload, err := dragPayload(paths)
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	return setClipboardBytes(cfHDROP, payload, effect)
}

var errDragReleased = errors.New("已松开鼠标，可用 Ctrl+C 复制后粘贴")

func watchDrag(ctx context.Context, cancel context.CancelCauseFunc) {
	button := uintptr(1)
	if swap, _, _ := user.NewProc("GetSystemMetrics").Call(23); swap != 0 {
		button = 2
	}
	poll := user.NewProc("GetAsyncKeyState")
	t := time.NewTicker(40 * time.Millisecond)
	defer t.Stop()
	for {
		if pressed, _, _ := poll.Call(button); pressed&0x8000 == 0 {
			cancel(errDragReleased)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (a *app) transfer(op string, ready func()) {
	copyOnly := op != "dragFiles"
	cut := op == "cutFiles"
	if cut && (!a.v.listing() || !a.v.Local || a.v.Computer || a.b == nil || !a.b.local) {
		return
	}
	if a.v.Busy || a.b == nil || (!a.v.listing() && (!copyOnly || a.v.Screen != "gallery")) {
		return
	}
	if ready == nil {
		ready = func() {}
	}
	if len(a.actionSelection()) == 0 {
		ready()
		a.status("请先选择文件或目录", true)
		return
	}
	if len(a.actionSelection()) > maxTransferItems {
		ready()
		a.status("一次最多传送 10 万项，请分批选择", true)
		return
	}
	snapshot := &app{b: a.b, sources: a.sources, selection: maps.Clone(a.actionSelection())}
	title := "准备拖出，请按住鼠标…"
	if copyOnly {
		title = "正在复制…"
		if cut {
			title = "剪切"
		}
	}
	a.run(title, func(ctx context.Context, notify progress) (func(), error) {
		ctx, stop := context.WithCancelCause(ctx)
		defer stop(nil)
		if !copyOnly {
			go watchDrag(ctx, stop)
		}
		batch, err := snapshot.prepareTransfer(ctx, notify)
		if cause := context.Cause(ctx); cause != nil {
			if batch != nil && batch.dir != "" {
				_ = os.RemoveAll(batch.dir)
			}
			return func() {
				ready()
				if errors.Is(cause, errDragReleased) {
					a.status(errDragReleased.Error(), false)
				} else {
					a.status("已取消", false)
				}
			}, nil
		}
		if err != nil {
			return func() {
				ready()
				a.status("准备文件失败 · "+err.Error(), true)
			}, nil
		}
		return func() {
			ready()
			keep := false
			defer func() {
				if !keep && batch.dir != "" {
					go os.RemoveAll(batch.dir)
				}
			}()
			if a.closing {
				return
			}
			if copyOnly {
				effect, label := uint16(dropCopy), "已复制"
				if cut {
					effect, label = dropMove, "已剪切"
				}
				if err := copyTransfer(batch.paths, effect); err != nil {
					a.status(err.Error(), true)
					return
				}
				keep = true
				a.status(fmt.Sprintf("%s %d 项，按 Ctrl+V 粘贴", label, len(batch.paths)), false)
				return
			}
			dropped, err := dragOut(owner, batch.paths)
			if err != nil {
				a.status(err.Error(), true)
				return
			}
			if !dropped {
				a.status("已取消拖出，可用 Ctrl+C 复制后粘贴", false)
				return
			}
			keep = true
			a.status(fmt.Sprintf("已拖出 %d 项", len(batch.paths)), false)
		}, nil
	})
}
