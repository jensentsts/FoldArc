//go:build !portable

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Only keep opaque IDs returned by the Shell. Looking up deleted files by
// name or date can restore a stranger's copy of a different file.
type binReceipt struct {
	recycled string
	original string
}

const (
	fofAllowUndo       = 0x0040
	fofNoConnected     = 0x2000
	fofWantNukeWarning = 0x4000
	fofRecycle         = 0x80000
	fofAddUndo         = 0x20000000
	tsfRecycle         = 0x80
	abortOperation     = 0x80004004
)

func removalFlags(mode int) uintptr {
	flags := uintptr(fofNoConnected | fofWantNukeWarning)
	switch mode {
	case deleteSystem:
		return flags | fofAllowUndo
	case deleteRecycle:
		return flags | fofRecycle | fofAddUndo
	}
	// FA already got an explicit confirmation for these exact items.
	// Never add FOF_ALLOWUNDO to a permanent operation.
	return fofNoConnected | 0x10
}

var (
	errCannotRecycle = errors.New("无法移入回收站，已停止删除")
	errBinGone       = errors.New("无法还原，请在回收站中查看")
	errDeleteTarget  = errors.New("文件已变动，请刷新后重试")
	binFree          = ole.NewProc("CoTaskMemFree")
)

// IFileOperationProgressSink. The shell may use another thread for
// progress. No UI callback touches a Go view or the selected rows.
type binSink struct {
	vt      *[19]uintptr
	refs    atomic.Int32
	ctx     context.Context
	mode    int
	refused atomic.Bool
	mu      sync.Mutex
	entries []binReceipt
}

func binQuery(s *binSink, id *guid, out *uintptr) uintptr {
	unknown := guid{D: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	progress := guid{0x04b0f1a7, 0x9490, 0x44bc, [8]byte{0x96, 0xe1, 0x42, 0x96, 0xa3, 0x12, 0x52, 0xe2}}
	if out == nil {
		return 0x80004003
	}
	*out = 0
	if id == nil || *id != unknown && *id != progress {
		return 0x80004002
	}
	s.refs.Add(1)
	*out = uintptr(unsafe.Pointer(s))
	return 0
}
func binPreDelete(s *binSink, flags uintptr, _ *com) uintptr {
	if s.ctx.Err() != nil {
		return abortOperation
	}
	if s.mode == deleteRecycle && flags&tsfRecycle == 0 {
		s.refused.Store(true)
		return abortOperation
	}
	return 0
}
func binPostDelete(s *binSink, _ uintptr, src *com, hr uintptr, dst *com) uintptr {
	if int32(hr) < 0 || dst == nil {
		return 0
	}
	if src == nil {
		return 0
	}
	original, recycled := shellItemPath(src), shellItemPath(dst)
	if !filepath.IsAbs(original) || !filepath.IsAbs(recycled) {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, binReceipt{recycled, original})
	return 0
}
func binProgress(s *binSink, _, _ uintptr) uintptr {
	if s.ctx.Err() != nil {
		return abortOperation
	}
	return 0
}

var binVTable = sync.OnceValue(func() *[19]uintptr {
	cb := syscall.NewCallback
	one := cb(func(uintptr) uintptr { return 0 })
	four := cb(func(uintptr, uintptr, uintptr, uintptr) uintptr { return 0 })
	five := cb(func(uintptr, uintptr, uintptr, uintptr, uintptr) uintptr { return 0 })
	seven := cb(func(uintptr, uintptr, uintptr, uintptr, uintptr, uintptr, uintptr) uintptr { return 0 })
	return &[19]uintptr{
		cb(binQuery), cb(func(s *binSink) uintptr { return uintptr(s.refs.Add(1)) }), cb(func(s *binSink) uintptr { return uintptr(s.refs.Add(-1)) }),
		one, cb(func(uintptr, uintptr) uintptr { return 0 }),
		four, cb(func(uintptr, uintptr, uintptr, uintptr, uintptr, uintptr) uintptr { return 0 }),
		five, seven, five, seven, cb(binPreDelete), cb(binPostDelete),
		four, cb(func(uintptr, uintptr, uintptr, uintptr, uintptr, uintptr, uintptr, uintptr) uintptr { return 0 }),
		cb(binProgress), one, one, one,
	}
})

// Explicitly reject roots, device paths and virtual locations. A list
// selection and a tree target share this check, even in quick mode.
func removablePath(p string) bool {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p || filepath.Dir(p) == p || !filepath.IsLocal(filepath.Base(p)) {
		return false
	}
	v := filepath.VolumeName(p)
	if len(v) > 2 && (len(v) < 5 || v[2] == '?' || v[2] == '.') {
		return false
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(p[len(v):], `\`), `\`)
	return !strings.EqualFold(first, "$Recycle.Bin") && validLeaf(filepath.Base(p))
}
func removeWithShell(ctx context.Context, hwnd uintptr, items []deleteItem, mode int) ([]binReceipt, error) {
	if len(items) == 0 || len(items) > maxTransferItems || mode < deleteSystem || mode > deletePermanent {
		return nil, errDeleteTarget
	}
	sink := &binSink{vt: binVTable(), ctx: ctx, mode: mode}
	sink.refs.Store(1)
	var pins runtime.Pinner
	pins.Pin(sink)
	defer pins.Unpin()
	err := fileOperation(ctx, hwnd, removalFlags(mode), func(op *com) error {
		for _, target := range items {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !target.valid() {
				return errDeleteTarget
			}
			item, err := filesystemItem(target.file)
			if err != nil {
				return err
			}
			hr := op.call(18, uintptr(unsafe.Pointer(item)), uintptr(unsafe.Pointer(sink))) // DeleteItem
			item.call(2)
			if int32(hr) < 0 {
				return transferError(hr)
			}
		}
		return nil
	})
	if sink.refused.Load() {
		err = errCannotRecycle
	} else if ctx.Err() != nil {
		err = ctx.Err()
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	return sink.entries, err
}

func restoreFromBin(ctx context.Context, hwnd uintptr, items []binReceipt) error {
	if len(items) == 0 {
		return errBinGone
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := ole.NewProc("OleInitialize").Call(0); int32(hr) < 0 {
		return transferError(hr)
	}
	defer ole.NewProc("OleUninitialize").Call()
	defer retainShellProcess()()
	for _, r := range items {
		if !removablePath(r.original) || r.recycled == "" {
			return errBinGone
		}
		if _, err := os.Lstat(r.original); !os.IsNotExist(err) {
			return errors.New("原位置已有同名项目，请在回收站中还原")
		}
	}
	folder, err := shellFolder(recyclePath)
	if err != nil {
		return err
	}
	defer folder.call(2)
	children, err := binChildren(ctx, folder, items)
	defer func() {
		for _, id := range children {
			binFree.Call(id)
		}
	}()
	if err != nil {
		return err
	}
	var obj *com
	iid := guid{0x214e4, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	hr := folder.call(10, hwnd, uintptr(len(children)), uintptr(unsafe.Pointer(&children[0])), uintptr(unsafe.Pointer(&iid)), 0, uintptr(unsafe.Pointer(&obj)))
	if int32(hr) < 0 || obj == nil {
		return errBinGone
	}
	defer obj.call(2)
	return invokeBinVerb(obj, hwnd, "undelete")
}
func invokeBinVerb(obj *com, hwnd uintptr, action string) error {
	h, _, e := user.NewProc("CreatePopupMenu").Call()
	if h == 0 {
		return e
	}
	defer user.NewProc("DestroyMenu").Call(h)
	if hr := obj.call(3, h, 0, 1, 0x7fff, 0); int32(hr) < 0 {
		return errBinGone
	}
	verb := append([]byte(action), 0)
	invoke := menuInvocation{window: hwnd, mask: 0x100, show: 1, verb: uintptr(unsafe.Pointer(&verb[0]))}
	invoke.size = uint32(unsafe.Sizeof(invoke))
	hr := obj.call(4, uintptr(unsafe.Pointer(&invoke)))
	runtime.KeepAlive(verb)
	if int32(hr) < 0 {
		return transferError(hr)
	}
	return nil
}

// The progress sink returns a filesystem item. The "undelete" verb
// belongs to its virtual sibling under FOLDERID_RecycleBinFolder. Match
// the exact Shell parsing path, never the original filename.
var strRetToBuf = windows.NewLazySystemDLL("shlwapi.dll").NewProc("StrRetToBufW")

func binName(f *com, id uintptr, buf []uint16) string {
	var ret [36]uint64
	if hr := f.call(11, id, 0x8000, uintptr(unsafe.Pointer(&ret[0]))); int32(hr) < 0 {
		return ""
	}
	hr, _, _ := strRetToBuf.Call(uintptr(unsafe.Pointer(&ret[0])), id, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if int32(hr) < 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}
func binChildren(ctx context.Context, f *com, items []binReceipt) ([]uintptr, error) {
	wanted := make(map[string]bool, len(items))
	for _, r := range items {
		wanted[fileKey(r.recycled)] = true
	}
	var iter *com
	if hr := f.call(4, 0, 0x20|0x40|0x80, uintptr(unsafe.Pointer(&iter))); int32(hr) < 0 || iter == nil {
		return nil, errBinGone
	}
	defer iter.call(2)
	var children []uintptr
	buf := make([]uint16, 32768)
	for len(wanted) > 0 {
		if ctx.Err() != nil {
			return children, ctx.Err()
		}
		var id uintptr
		if hr := iter.call(3, 1, uintptr(unsafe.Pointer(&id)), 0); hr != 0 || id == 0 {
			return children, errBinGone
		}
		key := fileKey(binName(f, id, buf))
		if wanted[key] {
			delete(wanted, key)
			children = append(children, id)
		} else {
			binFree.Call(id)
		}
	}
	return children, nil
}
