//go:build !portable

package main

import (
	"context"
	"path/filepath"
	"runtime"
	"time"
	"unsafe"
)

type folderHover struct {
	path      string
	due       time.Time
	cancel    context.CancelFunc
	preview   *view
	scroll    float32
	restoring bool
}

// The Shell owns the drag data. Hover previews never need to change the
// selection or navigate the source book.
func (m *listMouse) pointFolder(x, y float32) string {
	if !m.enabled() || m.a.v.inWorkspace() {
		return ""
	}
	if n := m.treeAt(x, y); n != nil && n.TabID == 0 {
		return m.a.managerTarget(n.ID)
	}
	return ""
}

func (m *listMouse) watchFolder(dir string) {
	h := &m.hoverDir
	if dir == h.path {
		return
	}
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
	if h.preview != nil {
		h.preview = nil
		h.restoring = true
		m.a.revision++
	}
	h.path = dir
	h.due = time.Time{}
	if dir == "" || m.a.b == nil || fileKey(dir) == fileKey(m.a.b.file) {
		return
	}
	h.due = time.Now().Add(350 * time.Millisecond)
}

func (m *listMouse) checkFolderHover() {
	h := &m.hoverDir
	if h.path == "" {
		return
	}
	if !m.enabled() || m.a.v.inWorkspace() {
		m.watchFolder("")
		return
	}
	if h.due.IsZero() || time.Now().Before(h.due) {
		return
	}
	select {
	case folderLookups <- struct{}{}:
	default:
		return
	}
	h.due = time.Time{}
	dir, cfg, cols, lang := h.path, m.a.cfg, m.across(), m.a.lang
	updates, wake := m.a.update, m.a.wake
	ctx, stop := context.WithCancel(context.Background())
	h.cancel = stop
	go func() {
		defer func() { <-folderLookups }()
		v, err := folderSnapshot(ctx, dir, cfg, cols, lang)
		if err != nil || ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
		case updates <- func() {
			if ctx.Err() != nil || !m.enabled() || h.path != dir {
				return
			}
			h.scroll = m.scrollPosition()
			h.preview = v
		}:
			if wake != nil {
				wake()
			}
		}
	}()
}

func (m *listMouse) folderView(v view) view {
	if p := m.hoverDir.preview; p != nil {
		out := *p
		out.Tree, out.MoreDirs = v.Tree, v.MoreDirs
		out.Preview.Info = m.a.translate("目标文件夹")
		out.Preview.Title = m.hoverDir.path
		out.Status = m.a.translate("目标文件夹") + "  ·  " + m.hoverDir.path
		out.CanBack, out.CanForward = v.CanBack, v.CanForward
		return out
	}
	return v
}

func (m *listMouse) showTarget(x, y float32, dir string) {
	m.watchFolder(dir)
	if dir == "" {
		m.hideDrop()
		return
	}
	m.paintTreeDrop(m.treeRowBounds(y))
}

func (m *listMouse) treeRowBounds(y float32) bounds {
	clip := m.rect(m.find("treeScroll"))
	first := m.treeStart()
	step := first.b - first.t + 2
	if step <= 2 {
		return bounds{}
	}
	top := first.t + float32(int((y-first.t)/step))*step
	return bounds{clip.l + 4, max(clip.t, top), clip.r - 10, min(clip.b, top+step-2)}
}

func (m *listMouse) paintTreeDrop(paint bounds) {
	if paint.b <= paint.t || paint.r <= paint.l {
		m.hideDrop()
		return
	}
	m.ui("widget_set_visible", m.overlay, 1)
	m.ui("widget_set_rect", m.overlay, uintptr(unsafe.Pointer(&paint)))
	runtime.KeepAlive(&paint)
	m.ui("window_invalidate", m.win)
}

func (a *app) dropFolder(paths []string, dest string, ctrl, shift bool) {
	if !a.v.Local || a.v.inWorkspace() || a.v.Busy || a.v.Dialog != nil || len(paths) == 0 || a.b == nil {
		return
	}
	if dest == "" || dest == pcPath || dest == recyclePath || !filepath.IsAbs(dest) {
		a.status("请拖到具体的文件夹或驱动器", false)
		return
	}
	if sameDropLocation(paths, dest) {
		return
	}
	for _, src := range paths {
		// Do not move a directory into itself or one of its descendants.
		if rel, err := filepath.Rel(src, dest); err == nil && filepath.IsLocal(rel) {
			a.status("不能将文件夹放入自身或其子目录", true)
			return
		}
	}
	if fileKey(a.b.file) == fileKey(dest) {
		a.dropLocal(paths, ctrl, shift)
		return
	}
	// Resolve the destination before opening the choice dialog. Failed or
	// cancelled navigation must never transfer to the previous directory.
	a.exploreThen(dest, "", "managerDrop", func() {
		if a.b != nil && !a.v.inWorkspace() && fileKey(a.b.file) == fileKey(dest) {
			a.dropLocal(paths, ctrl, shift)
		}
	})
}

// Resolve a folder from the visible item, not from its possibly shortened
// label. Non-folders and empty space keep the current directory as target.
func (m *listMouse) listFolderTarget(x, y float32) (string, bounds) {
	a := m.a
	if !m.enabled() || !a.v.Local || a.v.inWorkspace() || a.b == nil || a.b.shelf != nil || m.expanded {
		return "", bounds{}
	}
	if a.v.Computer {
		if within(m.rect(m.find("driveScroll")), x, y) {
			if i := m.driveAt(x, y); i >= 0 && i < len(a.v.Drives) {
				return a.v.Drives[i].Name, bounds{}
			}
		}
		return "", bounds{}
	}
	clip := m.rect(m.scroll)
	if !within(clip, x, y) || x >= clip.r-12 {
		return "", bounds{}
	}
	first := m.firstRect()
	i := m.rowAt(x, y, first)
	if i < 0 || i >= len(a.v.Rows) {
		return "", bounds{}
	}
	id := a.v.Rows[i].ID
	if id < 0 || id >= len(a.b.items) || !a.b.items[id].dir {
		return "", bounds{}
	}
	slot, n := i+a.v.mountedLead(), m.across()
	h := first.b - first.t
	top := first.t + float32(slot/n)*h
	left, right := first.l, clip.r-12
	if m.geometry.Mode >= 2 {
		w := float32(m.geometry.Tile)
		left += float32(slot%n) * w
		right = min(right, left+w)
	}
	r := bounds{left + 2, max(clip.t, top+2), right - 2, min(clip.b, top+h-2)}
	return filepath.Join(a.b.file, a.b.items[id].name), r
}
