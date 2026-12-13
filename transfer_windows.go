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
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	maxTransferItems = 100000
	maxTransferSize  = 8 << 30
	transferTTL      = 24 * time.Hour
	transferMarker   = ".foldarc-complete"
)

func transferBase() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "FoldArc", "transfers"), nil
}

// A marker lives outside the extracted tree. Ignore unmarked, incomplete and
// unrelated directories, and keep deletion confined to this user's cache.
func cleanTransfers() error { return expireTransfers(time.Time{}) }
func expireTransfers(before time.Time) error {
	base, err := transferBase()
	if err != nil {
		return err
	}
	pending, err := os.ReadDir(base)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	var failures error
	for _, child := range pending {
		name := child.Name()
		suffix, match := strings.CutPrefix(name, "transfer-")
		if !child.IsDir() || child.Type()&os.ModeSymlink != 0 || !match || suffix == "" || strings.Trim(suffix, "0123456789") != "" {
			continue
		}
		marker := filepath.Join(name, transferMarker)
		info, err := root.Lstat(marker)
		if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(name)) || !before.IsZero() && info.ModTime().After(before) {
			continue
		}
		if content, err := root.ReadFile(marker); err == nil && string(content) == name {
			failures = errors.Join(failures, root.RemoveAll(name))
		}
	}
	return failures
}

// Keep only explicit roots. If a selected folder and its descendants are
// both highlighted, Explorer should receive the folder exactly once.
func transferRoots(b *book, explicit map[int]bool) ([]string, error) {
	var names []string
	dirs := make(map[string]bool)
	for _, id := range slices.Sorted(maps.Keys(explicit)) {
		if id < 0 || id >= len(b.items) {
			return nil, errors.New("文件列表已更改，请重新选择")
		}
		item := b.items[id]
		n, err := safeName(item.name)
		if err != nil {
			return nil, err
		}
		if item.dir {
			key := strings.ToUpper(n)
			if n == "." || dirs[key] {
				continue // Some archives repeat the same directory header.
			}
			dirs[key] = true
		}
		names = append(names, n)
	}
	roots := names[:0]
outer:
	for _, name := range names {
		if len(dirs) != 0 {
			for parent := filepath.Dir(name); parent != "."; parent = filepath.Dir(parent) {
				if dirs[strings.ToUpper(parent)] {
					continue outer
				}
			}
		}
		roots = append(roots, name)
	}
	if len(roots) == 0 {
		return nil, errors.New("请先选择文件或目录")
	}
	return roots, nil
}

// Distinct archive paths can share a basename. Disambiguate in the private
// staging directory, without moving an original or replacing any existing item.
func transferPaths(ctx context.Context, base string, roots []string, staged bool) ([]string, error) {
	paths := make([]string, 0, len(roots))
	seen := map[string]int{}
	for _, rel := range roots {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		full := filepath.Join(base, rel)
		name := filepath.Base(rel)
		key := strings.ToUpper(name)
		if staged && seen[key] > 0 {
			ext := filepath.Ext(name)
			for {
				seen[key]++
				next := fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), seen[key], ext)
				if seen[strings.ToUpper(next)] != 0 {
					continue
				}
				dest := filepath.Join(filepath.Dir(full), next)
				err := syscall.MoveFile(wide(full), wide(dest)) // MoveFileW refuses replacement.
				if errors.Is(err, syscall.ERROR_ALREADY_EXISTS) || errors.Is(err, syscall.ERROR_FILE_EXISTS) {
					continue
				}
				if err != nil {
					return nil, fmt.Errorf("无法区分同名文件 %s: %w", name, err)
				}
				full = dest
				key = strings.ToUpper(next)
				break
			}
		}
		seen[key] = 1
		paths = append(paths, full)
	}
	return paths, nil
}

type transferBatch struct {
	dir   string // Empty for an existing local album.
	paths []string
}

func (selection *app) prepareTransfer(ctx context.Context, notify progress) (*transferBatch, error) {
	b := selection.b
	if len(selection.selection) > maxTransferItems {
		return nil, errors.New("一次最多传送 10 万项，请分批选择")
	}
	roots, err := transferRoots(b, selection.selection)
	if err != nil {
		return nil, err
	}
	if b.kind == "folder" {
		paths, err := transferPaths(ctx, b.file, roots, false)
		if err != nil {
			return nil, err
		}
		return &transferBatch{paths: paths}, nil
	}
	ids := selection.selectedIDs()
	if len(ids) > maxTransferItems {
		return nil, errors.New("含子目录一次最多传送 10 万项，请分批选择")
	}
	var size int64
	for id := range ids {
		if e := b.items[id]; !e.dir {
			size += e.size
			if size > maxTransferSize {
				return nil, errors.New("单次拖出或复制上限 8 GiB，请使用解压")
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	base, err := transferBase()
	if err != nil {
		return nil, err
	}
	_ = expireTransfers(time.Now().Add(-transferTTL))
	if err = os.MkdirAll(base, 0700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(base, "transfer-")
	if err != nil {
		return nil, err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(dir)
		}
	}()
	payload := filepath.Join(dir, "files")
	if err = b.unpack(ctx, payload, ids, false, notify); err != nil {
		return nil, err
	}
	paths, err := transferPaths(ctx, payload, roots, true)
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(dir, transferMarker), []byte(filepath.Base(dir)), 0600); err != nil {
		return nil, err
	}
	complete = true
	return &transferBatch{dir: dir, paths: paths}, nil
}

// OLE flushes the formats into system-owned memory so Ctrl+V can still work
// after the archive window closes. Only copied files are offered, never a cut.
func copyTransfer(paths []string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := ole.NewProc("OleInitialize").Call(0)
	if int32(hr) < 0 {
		return fmt.Errorf("无法初始化剪贴板 (%08X)", uint32(hr))
	}
	defer ole.NewProc("OleUninitialize").Call()
	data, err := newDragData(paths)
	if err != nil {
		return err
	}
	defer data.call(2)
	id, _, _ := user.NewProc("RegisterClipboardFormatW").Call(uintptr(unsafe.Pointer(wide("Preferred DropEffect"))))
	if id == 0 {
		return errors.New("无法注册剪贴板文件格式")
	}
	if err = setDragData(data, uint16(id), []uint16{dropCopy, 0}); err != nil {
		return err
	}
	hr, _, _ = ole.NewProc("OleSetClipboard").Call(uintptr(unsafe.Pointer(data)))
	if int32(hr) < 0 {
		return fmt.Errorf("剪贴板暂时不可用，请重试 (%08X)", uint32(hr))
	}
	hr, _, _ = ole.NewProc("OleFlushClipboard").Call()
	if int32(hr) < 0 {
		return fmt.Errorf("写入剪贴板失败，请重试 (%08X)", uint32(hr))
	}
	return nil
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

func (a *app) transfer(copyOnly bool, ready func()) {
	if a.v.Busy || a.b == nil || a.v.Screen != "list" {
		return
	}
	if ready == nil {
		ready = func() {}
	}
	if len(a.selection) == 0 {
		ready()
		a.status("请先选择文件或目录", true)
		return
	}
	if len(a.selection) > maxTransferItems {
		ready()
		a.status("一次最多传送 10 万项，请分批选择", true)
		return
	}
	snapshot := &app{b: a.b, selection: maps.Clone(a.selection)}
	title := "准备拖出，请按住鼠标…"
	if copyOnly {
		title = "正在复制…"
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
				if err := copyTransfer(batch.paths); err != nil {
					a.status(err.Error(), true)
					return
				}
				keep = true
				a.status(fmt.Sprintf("已复制 %d 项，按 Ctrl+V 粘贴", len(batch.paths)), false)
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
