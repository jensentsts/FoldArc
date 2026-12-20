//go:build !portable

package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"time"
	"unsafe"
)

const dropMove = 2
const preparingDrag = "准备拖出，请按住鼠标…"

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

// Only physical folders in the user's file system can offer a move.
// A draft can keep a staged directory open as a normal-looking folder.
func (a *app) movableDrag() bool {
	b := a.b
	return b != nil && b.kind == "folder" && b.local && b.shelf == nil &&
		a.sources == nil && !a.v.Collection && !a.temporaryInput(b.file)
}

// Keep hit testing independent of selection changes during Shell navigation.
// Only local directory targets need an index. Never stat files on DragOver.
type dragSource struct {
	pane *book
	dirs map[string]bool
}

func (a *app) dragSource() *dragSource {
	b := a.b
	s := &dragSource{pane: b}
	if b != nil && b.local && b.shelf == nil && a.sources == nil {
		s.dirs = map[string]bool{fileKey(b.file): true}
		for i := range a.selection {
			if i >= 0 && i < len(b.items) && b.items[i].dir {
				s.dirs[fileKey(filepath.Join(b.file, b.items[i].name))] = true
			}
		}
	}
	return s
}

// Ordinary local paths are already usable by the Shell. Other sources use
// the same bounded, cancellable preparation as clipboard transfers.
func (m *listMouse) prepareFileDrag(id int) {
	a, origin := m.a, m.a.b
	if origin == nil || a.v.Collection || m.pendingDrag != nil || m.dragOrigin != nil {
		return
	}
	card := m.makeDragCard(&gesture{id: id})
	local := a.movableDrag()
	source := a.dragSource()
	status := a.v.Status
	if a.v.Failed {
		status = ""
	}
	a.transfer("dragFiles", func(batch *transferBatch, info os.FileInfo) {
		m.pendingDrag = func() {
			// Releasing over the same pane must not re-add a file to itself.
			// The target reads only the system IDataObject, never the current
			// selection, which can change as the title bar switches views.
			m.dragOrigin, m.dragConsumed = source, false
			defer func() { m.dragOrigin = nil; m.dragConsumed = false }()
			dropped := false
			defer func() {
				if batch.dir == "" {
					return
				}
				switch {
				case !dropped:
					go os.RemoveAll(batch.dir)
				case m.dragConsumed && a.v.inWorkspace():
					a.treeCopies = append(a.treeCopies, treeCopy{batch.dir, info})
				default:
					treeCopy{batch.dir, info}.release()
				}
			}()
			if a.closing || a.b != origin || !m.enabled() {
				return
			}
			effect, err := dragOut(owner, batch.paths, card, local)
			dropped = effect != 0
			if err != nil {
				a.status(err.Error(), true)
				return
			}
			if a.closing || m.dragConsumed || a.v.Busy || a.v.Dialog != nil {
				return
			}
			if effect == dropMove && a.b == origin && a.v.listing() {
				a.explore(origin.file, "", "refresh")
			} else if dropped {
				a.status(fmt.Sprintf("已拖出 %d 项", len(batch.paths)), false)
			} else if a.b == origin && a.v.Status == preparingDrag {
				a.status(status, false)
			}
		}
	})
}

func (a *app) transfer(op string, send func(*transferBatch, os.FileInfo)) {
	drag := op == "dragFiles"
	cut := op == "cutFiles"
	if cut && (!a.v.listing() || !a.v.Local || a.v.Collection || a.b == nil || !a.b.local) {
		return
	}
	if a.v.Busy || a.b == nil || (!a.v.listing() && (drag || a.v.Screen != "gallery")) {
		return
	}
	selected := a.actionSelection()
	if len(selected) == 0 {
		a.status("请先选择文件或目录", true)
		return
	}
	if len(selected) > maxTransferItems {
		a.status("一次最多传送 10 万项，请分批选择", true)
		return
	}
	snapshot := &app{b: a.b, sources: a.sources, selection: selected}
	// No I/O, preview invalidation or progress panel for a normal local drag.
	if drag && a.b.kind == "folder" && a.b.shelf == nil && a.sources == nil && len(selected) <= 256 {
		batch, err := snapshot.prepareTransfer(context.Background(), nil)
		if err != nil {
			a.status(err.Error(), true)
			return
		}
		send(batch, nil)
		return
	}
	snapshot.selection = maps.Clone(selected)
	var owned pasteFiles
	title := "正在复制…"
	if cut {
		title = "剪切"
	}
	if drag {
		title = preparingDrag
		owned = maps.Clone(a.pasted)
	}
	a.run(title, func(ctx context.Context, notify progress) (func(), error) {
		if drag {
			ctx, stop := context.WithCancelCause(ctx)
			defer stop(nil)
			go watchDrag(ctx, stop)
			batch, info, err := snapshot.prepareDelivery(ctx, notify, owned)
			if cause := context.Cause(ctx); cause != nil {
				if batch != nil && batch.dir != "" {
					_ = os.RemoveAll(batch.dir)
				}
				return func() { a.status("已取消", false) }, nil
			}
			if err != nil {
				return nil, err
			}
			return func() { send(batch, info) }, nil
		}
		batch, err := snapshot.prepareTransfer(ctx, notify)
		if err != nil {
			return nil, err
		}
		return func() {
			keep := false
			defer func() {
				if !keep && batch.dir != "" {
					go os.RemoveAll(batch.dir)
				}
			}()
			if a.closing {
				return
			}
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
		}, nil
	})
}
