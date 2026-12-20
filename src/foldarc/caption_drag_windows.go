//go:build !portable

package main

import (
	"runtime"
	"time"
	"unsafe"
)

const (
	captionDwell = 320 * time.Millisecond
	captionSlop  = 10 // logical pixels, independent of display scaling
)

// The two commands exchange places under a stationary pointer. Keep the
// original hot area until the drag leaves a wider release area, even if
// navigation swaps the visible button or takes several frames to finish.
type captionDrag struct {
	op    string
	entry bounds
	due   time.Time // zero once the command has fired
}

func (d *captionDrag) holds(x, y float32) bool {
	r := d.entry
	return d.op != "" && within(bounds{r.l - captionSlop, r.t - captionSlop, r.r + captionSlop, r.b + captionSlop}, x, y)
}

func (d *captionDrag) point(x, y float32, op string, button bounds, now time.Time) {
	if d.holds(x, y) {
		return
	}
	*d = captionDrag{}
	if op != "" && within(button, x, y) {
		*d = captionDrag{op: op, entry: button, due: now.Add(captionDwell)}
	}
}

func (d *captionDrag) fire(now time.Time) string {
	if d.due.IsZero() || now.Before(d.due) {
		return ""
	}
	d.due = time.Time{}
	return d.op
}

func (m *listMouse) captionTarget() (string, bounds) {
	v := &m.a.v
	if m.minimized || m.expanded || v.Settings != 0 || v.Busy || v.Opening || v.Dialog != nil || (!v.listing() && v.Screen != "home") {
		return "", bounds{}
	}
	id, op := "newTop", "archives"
	if v.inWorkspace() {
		id, op = "managerTop", "manager"
	}
	button := m.find(id)
	if button == 0 || m.ui("widget_get_visible", button) == 0 {
		return "", bounds{}
	}
	return op, m.rect(button)
}

func (m *listMouse) trackCaption(x, y float32) bool {
	d := &m.captionDrag
	if d.holds(x, y) {
		return true
	}
	if d.op != "" {
		*d = captionDrag{}
		m.hideDrop()
	}
	if !within(m.rect(m.find("caption")), x, y) {
		return false
	}
	// The caption has no other drop destinations. Suppress the generic
	// background drop while passing a neighbour or during a title change.
	if m.hoverDir.path != "" {
		m.watchFolder("")
		m.hideDrop()
	}
	op, r := m.captionTarget()
	d.point(x, y, op, r, time.Now())
	if d.op == "" {
		return true
	}
	m.ui("widget_set_visible", m.overlay, 1)
	m.ui("widget_set_rect", m.overlay, uintptr(unsafe.Pointer(&r)))
	runtime.KeepAlive(&r)
	m.ui("window_invalidate", m.win)
	return true
}

func (m *listMouse) checkCaptionDrag() {
	d := &m.captionDrag
	if d.due.IsZero() {
		return
	}
	// Use the UI tick, since OLE may send no DragOver while stationary.
	if op := d.fire(time.Now()); op != "" {
		if current, box := m.captionTarget(); current == op && box == d.entry {
			m.enqueue(command{Op: op, Index: -1})
		} else {
			*d = captionDrag{}
			m.hideDrop()
		}
	}
}

// Hover changes only the view. If the user releases over the button itself,
// accept files only after the intended view is ready. Never fall through to
// the previous folder or silently write to the active archive.
func (m *listMouse) captionDrop(x, y float32) (string, bool) {
	d, v := m.captionDrag, &m.a.v
	if !within(d.entry, x, y) || !m.enabled() {
		return "", false
	}
	path, ok := d.destination(v, m.a.b)
	if !ok {
		return "", false
	}
	// The home screen has one fewer button. After switching, the original
	// position can belong to Open instead of the workbench switch.
	if _, current := m.captionTarget(); !within(current, x, y) {
		return "", false
	}
	return path, true
}

func (d captionDrag) destination(v *view, b *book) (string, bool) {
	if !v.listing() || v.Opening || !d.due.IsZero() {
		return "", false
	}
	if d.op == "archives" && v.inWorkspace() {
		return "", true
	}
	if d.op == "manager" && !v.inWorkspace() && v.Local && !v.Collection && b != nil {
		if dir := b.file; dir != "" && describeLocation(dir).filesystem() {
			return dir, true
		}
	}
	return "", false
}
