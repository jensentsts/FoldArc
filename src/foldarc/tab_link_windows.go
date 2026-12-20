//go:build !portable

package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"unsafe"
)

// Only the transport deals with HWNDs. Pane creation and rollback use the
// same commands as a local tab, including all directory access checks.
const (
	tabOffer       = 0x8000 + 0x65a
	tabAccepted    = tabOffer + 1
	incomingTabEnv = "FOLDARC_INCOMING_TAB"
)

type tabEnvelope struct{ msg, other, key uintptr }
type tabSnapshot struct {
	id      int
	payload string
}

func (m *listMouse) captureTabScroll() {
	a := m.a
	if !a.v.listing() || !m.enabled() || m.expanded {
		return
	}
	if peer := a.panes.peerTab(); peer != nil && a.managerVisible() && !m.finder.Pane {
		side := a.panes.peerSide()
		clip, body := "peerScroll"+side, "peer"+side+"_steadyRows"
		extra := float32(0)
		if describeLocation(peer.at.file).collection() {
			clip, body = "peerDriveScroll"+side, "peerDriveArea"+side
		} else if peer.page > 0 {
			extra = float32((peer.page*panePageSize+1)/m.across()) * m.rowHeight()
		}
		frame := m.rect(m.find(clip))
		if frame.b > frame.t {
			peer.at.scroll = float64(extra + max(0, frame.t-m.rect(m.find(body)).t))
			if !describeLocation(peer.at.file).collection() && m.rowHeight() > 0 {
				peer.at.top = max(0, int(float32(peer.at.scroll)/m.rowHeight())*m.across()-1)
			}
		}
	}
	if a.v.Collection {
		grid := m.geometry.Drive
		if len(a.v.Locations) > 0 && grid.Height > 0 && grid.Columns > 0 {
			y := max(0, m.rect(m.find("driveScroll")).t-m.rect(m.find("driveArea")).t)
			a.nav.scroll = float64(y)
			a.nav.top = int(y/float32(grid.Height)) * grid.Columns
		}
		return
	}
	if len(a.order) > 0 && m.rowHeight() > 0 {
		y := m.scrollPosition()
		a.nav.scroll = float64(y)
		a.nav.top = max(0, int(y/m.rowHeight())*m.across()-a.v.leadingSlots())
	}
}
func (m *listMouse) tabPayload(id int) string {
	m.captureTabScroll()
	t, ok := m.a.tabSnapshot(id)
	if !ok {
		return ""
	}
	return encodeTab(t)
}
func takeTabPayload(read func([]uint16) uintptr) string {
	buf := make([]uint16, 32768)
	n := read(buf)
	if n > maxTabUnits {
		return ""
	}
	if n > uintptr(len(buf)) {
		buf = make([]uint16, n)
		n = read(buf)
	}
	if n < 2 || n > uintptr(len(buf)) || buf[n-1] != 0 {
		return ""
	}
	units := buf[:n-1]
	for i, c := range units {
		if c == 0 || c >= 0xd800 && c <= 0xdbff && (i+1 == len(units) || units[i+1] < 0xdc00 || units[i+1] > 0xdfff) || c >= 0xdc00 && c <= 0xdfff && (i == 0 || units[i-1] < 0xd800 || units[i-1] > 0xdbff) {
			return ""
		}
	}
	return syscall.UTF16ToString(units)
}

func (m *listMouse) linkTabs() {
	m.ui("foldarc_tab_attach", owner, 1)
	if text := os.Getenv(incomingTabEnv); text != "" {
		os.Unsetenv(incomingTabEnv)
		msg := tabEnvelope{msg: tabOffer}
		if n, err := fmt.Sscanf(text, "%d:%d", &msg.other, &msg.key); n == 2 && err == nil {
			m.tabInbox = msg
		}
	}
}
func (m *listMouse) offerTab(id int, lp uintptr) {
	payload := m.tabPayload(id)
	name, err := syscall.UTF16FromString(payload)
	if payload == "" || err != nil || len(name) > maxTabUnits {
		return
	}
	key := uint32(m.ui("foldarc_tab_offer", owner, lp, uintptr(unsafe.Pointer(&name[0]))))
	runtime.KeepAlive(name)
	if key == 0 {
		return
	}
	m.tabSent = tabSnapshot{id, payload}
	if key == 1 {
		return
	}
	var pid uintptr
	exe, err := os.Executable()
	if err == nil {
		child := exec.Command(exe)
		child.Env = append(os.Environ(), fmt.Sprintf("%s=%d:%d", incomingTabEnv, owner, key))
		if err = child.Start(); err == nil {
			pid = uintptr(child.Process.Pid)
			_ = child.Process.Release()
		}
	}
	m.ui("foldarc_tab_child", owner, pid)
	if err != nil {
		m.a.status("无法新建窗口 · "+err.Error(), true)
	}
}
func (m *listMouse) receiveTab() {
	msg := m.tabInbox
	m.tabInbox = tabEnvelope{}
	a := m.a
	if a.v.Busy || a.v.Dialog != nil || a.v.Settings != 0 || m.tabDrag != nil {
		return
	}
	if msg.msg == tabAccepted {
		if m.ui("foldarc_tab_confirm", owner, msg.other, msg.key) == 0 {
			return
		}
		sent := m.tabSent
		m.tabSent = tabSnapshot{}
		if m.tabsReady() && sent.payload != "" && m.tabPayload(sent.id) == sent.payload {
			if len(a.panes.tabs) == 1 {
				m.enqueue(command{Op: "home"})
				return
			}
			m.enqueue(command{Op: "paneClose", Index: sent.id})
		}
		return
	}
	home := a.v.Screen == "home" && a.b == nil
	if msg.msg != tabOffer || !home && !m.tabsReady() {
		return
	}
	m.captureTabScroll()
	payload := takeTabPayload(func(buf []uint16) uintptr {
		n := m.ui("foldarc_tab_take", owner, msg.other, msg.key, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		runtime.KeepAlive(buf)
		return n
	})
	state, ok := decodeTab(payload)
	if !ok {
		return
	}
	path := state.at.file
	done := func() {
		if a.importTabState(state) {
			m.ui("foldarc_tab_reply", owner, msg.other, msg.key)
		}
	}
	if home {
		a.exploreThen(path, "", "pane", done)
		return
	}
	a.changePane(command{Op: "paneImport", Text: path}, done)
}
