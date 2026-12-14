//go:build !portable

package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// Media Foundation decodes on demand. Only the selected media item is staged,
// under a random file name, and the child window belongs to our own frame.
type mediaPlayer struct {
	player                 *mfObject
	child                  uintptr
	file                   string
	rect                   bounds
	serial                 uint64
	level                  int
	muted                  bool
	duration, seekTarget   int64
	nextPoll, seekingUntil time.Time
	startingUntil          time.Time
	pauseOnStart           bool
	lastTick               int
	lastTime               string
}
type mfObject struct{ methods *[39]uintptr }

//go:uintptrescapes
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
	*m = mediaPlayer{level: m.level, muted: m.muted}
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

// Playback starts asynchronously. Keep a second click during decoder startup
// as a pause request instead of submitting another Play command.
func (m *mediaPlayer) start() error {
	if !m.player.call(3) {
		return errors.New("无法播放此媒体")
	}
	m.startingUntil = time.Now().Add(4 * time.Second)
	m.pauseOnStart = false
	return nil
}
func (m *mediaPlayer) updatePlaying() bool {
	playing := m.playing()
	if m.startingUntil.IsZero() {
		return playing
	}
	if !playing && time.Now().Before(m.startingUntil) {
		return !m.pauseOnStart
	}
	m.startingUntil = time.Time{}
	if playing && m.pauseOnStart {
		m.pauseOnStart = false
		return !m.player.call(4)
	}
	return playing
}
func (m *mediaPlayer) toggle(data *previewData, host bounds, restart bool, root tempRoot) error {
	if data == nil || len(data.media) == 0 || mediaTypes[data.ext] == "" {
		return nil
	}
	if m.serial != data.Serial {
		m.close()
	}
	if m.player != nil {
		if !restart && time.Now().Before(m.startingUntil) {
			m.pauseOnStart = !m.pauseOnStart
			return nil
		}
		m.pauseOnStart = false
		if !restart && m.playing() {
			if !m.player.call(4) {
				return errors.New("无法暂停此媒体")
			}
			return nil
		}
		if restart {
			if err := m.seek(0); err != nil {
				return err
			}
		}
		if !m.playing() {
			return m.start()
		}
		return nil
	}
	create := syscall.NewLazyDLL("mfplay.dll").NewProc("MFPCreateMediaPlayer")
	if create.Find() != nil {
		return errors.New("当前系统未安装媒体功能")
	}
	f, err := root.newFile("media", "FoldArc-*."+data.ext)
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
	if err = os.Chmod(m.file, 0400); err != nil {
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
	hr, _, _ := create.Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, m.child, uintptr(unsafe.Pointer(&m.player)))
	runtime.KeepAlive(name)
	if int32(hr) < 0 || m.player == nil {
		m.close()
		return errors.New("系统解码器无法播放此媒体")
	}
	m.applyVolume()
	m.duration = m.clock(9)
	if err := m.start(); err != nil {
		m.close()
		return err
	}
	return nil
}

// MFPlay uses a VT_I8 PROPVARIANT and the null GUID for 100 ns units.
type mediaPosition struct {
	kind  uint16
	_     [6]byte
	ticks int64
	_     [8]byte
}

var position100ns syscall.GUID

const mediaSteps = 10000

func (m *mediaPlayer) clock(method int) int64 {
	var p mediaPosition
	if m.player != nil && m.player.call(method, uintptr(unsafe.Pointer(&position100ns)), uintptr(unsafe.Pointer(&p))) && (p.kind == 20 || p.kind == 21) {
		return max(int64(0), p.ticks)
	}
	return 0
}
func playbackTime(ticks int64) string {
	s := max(int64(0), ticks) / 10_000_000
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}
func (m *mediaPlayer) seek(step int) error {
	if m.player == nil || (m.duration == 0 && step != 0) {
		return errors.New("此媒体暂不支持定位")
	}
	step = min(mediaSteps, max(0, step))
	ticks := int64(float64(m.duration) * (float64(step) / mediaSteps))
	p := mediaPosition{kind: 20, ticks: ticks}
	if !m.player.call(7, uintptr(unsafe.Pointer(&position100ns)), uintptr(unsafe.Pointer(&p))) {
		m.seekingUntil = time.Time{}
		m.lastTick = -1
		return errors.New("此媒体暂不支持定位")
	}
	// SetPosition completes asynchronously. Do not pull the thumb back to a
	// stale playback position while the decoder catches up.
	m.seekTarget = ticks
	m.seekingUntil = time.Now().Add(2 * time.Second)
	m.nextPoll = time.Time{}
	m.lastTick = step
	return nil
}
func (m *mediaPlayer) applyVolume() bool {
	if m.player == nil {
		return true
	}
	mute := uintptr(0)
	if m.muted {
		mute = 1
	}
	ok := m.player.call(20, uintptr(math.Float32bits(float32(m.level)/100)))
	return m.player.call(24, mute) && ok
}
func (m *mediaPlayer) adjustVolume(toggle bool, level int) {
	if toggle {
		if m.level == 0 {
			m.level = 75
			m.muted = false
		} else {
			m.muted = !m.muted
		}
	} else {
		m.level = min(100, max(0, level))
		m.muted = false
	}
	m.applyVolume()
}

// The decoder may briefly report zero or the old time after a seek. Allow
// for a running clock, but never keep a failed seek on the timeline forever.
func (m *mediaPlayer) displayPosition(now time.Time, reported int64) int64 {
	if now.Before(m.seekingUntil) {
		delta := reported - m.seekTarget
		if delta < -1_000_000 || delta > 15_000_000 {
			return m.seekTarget
		}
	}
	m.seekingUntil = time.Time{}
	return min(m.duration, reported)
}
func (m *mediaPlayer) poll(now time.Time, set func(string, any)) {
	if m.player == nil || now.Before(m.nextPoll) {
		return
	}
	m.nextPoll = now.Add(125 * time.Millisecond)
	if m.duration == 0 {
		m.duration = m.clock(9)
	}
	var label string
	if m.duration > 0 {
		elapsed := m.displayPosition(now, m.clock(8))
		step := int(math.Round(float64(elapsed) * mediaSteps / float64(m.duration)))
		if step != m.lastTick {
			set("mediaStep", step)
			m.lastTick = step
		}
		label = playbackTime(elapsed) + "  /  " + playbackTime(m.duration)
	} else {
		label = playbackTime(m.clock(8)) + "  /  --:--"
	}
	if m.lastTime != label {
		set("mediaTime", label)
		set("canSeek", m.duration > 0)
		m.lastTime = label
	}
}
