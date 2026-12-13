//go:build !portable

package main

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

// Media Foundation decodes on demand. Only the selected media item is staged,
// under a random file name, and the child window belongs to our own frame.
type mediaPlayer struct {
	player *mfObject
	child  uintptr
	file   string
	rect   bounds
	serial uint64
}
type mfObject struct{ methods *[39]uintptr }

func (p *mfObject) call(index int, args ...uintptr) bool {
	result, _, _ := syscall.SyscallN(p.methods[index], append([]uintptr{uintptr(unsafe.Pointer(p))}, args...)...)
	return int32(result) >= 0
}
func (m *mediaPlayer) close() {
	if m.player != nil {
		m.player.call(38)
		m.player.call(2)
	}
	if m.child != 0 {
		user.NewProc("DestroyWindow").Call(m.child)
	}
	if m.file != "" {
		_ = os.Remove(m.file)
	}
	*m = mediaPlayer{}
}
func (m *mediaPlayer) resize(r bounds) {
	if m.child == 0 || m.rect == r {
		return
	}
	d, _, _ := user.NewProc("GetDpiForWindow").Call(owner)
	px := func(x float32) uintptr { return uintptr(x*float32(max(96, d))/96 + 0.5) }
	user.NewProc("MoveWindow").Call(m.child, px(r.l), px(r.t), px(r.r-r.l), px(r.b-r.t), 1)
	m.rect = r
	if m.player != nil {
		m.player.call(32)
	}
}
func (m *mediaPlayer) playing() bool {
	var state int32
	return m.player != nil && m.player.call(13, uintptr(unsafe.Pointer(&state))) && state == 2
}
func (m *mediaPlayer) toggle(data *previewData, host bounds, restart bool) error {
	if data == nil || len(data.media) == 0 || mediaTypes[data.ext] == "" {
		return nil
	}
	if m.serial != data.Serial || restart {
		m.close()
	}
	if m.player != nil {
		if m.playing() {
			m.player.call(4)
		} else {
			m.player.call(3)
		}
		return nil
	}
	create := syscall.NewLazyDLL("mfplay.dll").NewProc("MFPCreateMediaPlayer")
	if create.Find() != nil {
		return errors.New("当前系统未安装媒体功能")
	}
	f, err := os.CreateTemp("", "FoldArc-*."+data.ext)
	if err != nil {
		return err
	}
	m.file = f.Name()
	m.serial = data.Serial
	_, err = f.Write(data.media)
	if err = errors.Join(err, f.Close()); err != nil {
		m.close()
		return err
	}
	if data.Kind == "video" {
		class := wide("STATIC")
		m.child, _, _ = user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0, 0x54000004, 0, 0, 1, 1, owner, 0, 0, 0)
		runtime.KeepAlive(class)
		if m.child == 0 {
			m.close()
			return errors.New("无法创建播放窗口")
		}
		m.resize(host)
	}
	name := wide(m.file)
	hr, _, _ := create.Call(uintptr(unsafe.Pointer(name)), 1, 0, 0, m.child, uintptr(unsafe.Pointer(&m.player)))
	runtime.KeepAlive(name)
	if int32(hr) < 0 || m.player == nil {
		m.close()
		return errors.New("系统解码器无法播放此媒体")
	}
	return nil
}
