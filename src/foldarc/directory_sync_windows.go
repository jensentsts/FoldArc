//go:build !portable

package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"time"

	"golang.org/x/sys/windows"
)

// An owner follows one real directory. A new folder owns different channels,
// so a late completion cannot refresh a later visit, even to the same path.
type directorySync struct {
	dir        string
	ctx        context.Context
	stop       context.CancelFunc
	dirty      chan struct{}
	first, due time.Time
	result     chan directorySnapshot
}

type directorySnapshot struct {
	matches     branch
	from, next  *book
	query, sort string
	desc        bool
	order       []int
}

func (d *directorySync) close() {
	if d.stop != nil {
		d.stop()
	}
	*d = directorySync{}
}

func (d *directorySync) follow(b *book) {
	dir := ""
	if b != nil && b.local && b.shelf == nil && describeLocation(b.file).filesystem() && !b.sources {
		dir = b.file
	}
	if dir == d.dir {
		return
	}
	d.close()
	if dir == "" {
		return
	}
	d.dir = dir
	d.ctx, d.stop = context.WithCancel(context.Background())
	d.dirty = make(chan struct{}, 1)
	go observeDirectory(d.ctx, dir, b.scannedAt, d.dirty)
}

// The notification handle belongs to this worker. Never wait for the disk
// or a remote redirector on the window thread, even when navigating away.
func observeDirectory(ctx context.Context, dir string, started time.Time, dirty chan<- struct{}) {
	notify := func() {
		select {
		case dirty <- struct{}{}:
		default:
		}
	}
	for ctx.Err() == nil {
		if listenDirectory(ctx, dir, started, notify) || ctx.Err() != nil {
			return
		}
		// A disconnected network volume may not implement change notifications.
		// Retry with a bounded fallback rate, and stop immediately on navigation.
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
			notify()
		}
		started = time.Time{}
	}
}

func listenDirectory(ctx context.Context, dir string, started time.Time, notify func()) bool {
	const mask = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME | windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_LAST_WRITE
	h, err := windows.FindFirstChangeNotification(dir, false, mask)
	if err != nil {
		return false
	}
	defer windows.FindCloseChangeNotification(h)
	quit, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(quit)
	signaled := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { windows.SetEvent(quit); close(signaled) })
	defer func() {
		if !stop() {
			<-signaled
		}
	}()
	// Cover a create/delete between enumeration and registration, without
	// double-enumerating every folder on entry.
	if ctx.Err() == nil && !started.IsZero() {
		if info, err := os.Stat(dir); err == nil && !info.ModTime().Before(started) {
			notify()
		}
	}
	for ctx.Err() == nil {
		index, err := windows.WaitForMultipleObjects([]windows.Handle{quit, h}, false, windows.INFINITE)
		if err != nil {
			return false
		}
		if index == windows.WAIT_OBJECT_0 {
			return true
		}
		if index != windows.WAIT_OBJECT_0+1 {
			return false
		}
		err = windows.FindNextChangeNotification(h)
		notify()
		if err != nil {
			return false
		}
	}
	return true
}

func sameDiskEntry(x, y entry) bool {
	return x.name == y.name && x.dir == y.dir && x.size == y.size && x.mod.Equal(y.mod)
}

func (r directorySnapshot) scan(ctx context.Context, out chan<- directorySnapshot) {
	defer func() {
		select {
		case out <- r:
		case <-ctx.Done():
		}
	}()
	if !treeScans.acquire(ctx) {
		return
	}
	defer treeScans.release()
	b, err := readDirectory(ctx, r.from.file)
	if err != nil || ctx.Err() != nil || slices.EqualFunc(b.items, r.from.items, sameDiskEntry) {
		return
	}
	if err = b.buildTree(ctx); err != nil || ctx.Err() != nil {
		return
	}
	b.managerDrop = r.from.managerDrop
	// Prepare even a non-default sort and search away from the UI thread.
	model := app{b: b, nav: navigator{dir: rootID}, query: r.query, sortBy: r.sort, descending: r.desc}
	model.orderEntries()
	r.next, r.order, r.matches = b, model.order, model.nav.matches
}

func (d *directorySync) changed(now time.Time) {
	if d.first.IsZero() {
		d.first = now
	}
	d.due = now.Add(85 * time.Millisecond)
	if maxDelay := d.first.Add(450 * time.Millisecond); d.due.After(maxDelay) {
		d.due = maxDelay
	}
}

func (d *directorySync) poll(a *app, now time.Time, ready bool) (directorySnapshot, bool) {
	var result directorySnapshot
	if d.dir == "" {
		return result, false
	}
	select {
	case <-d.dirty:
		d.changed(now)
	default:
	}
	if !ready || a.b == nil || d.dir != a.b.file || a.v.Busy || a.v.Dialog != nil || a.v.Settings != 0 || a.history.moving != nil {
		return result, false
	}
	if d.result != nil {
		select {
		case result = <-d.result:
			d.result = nil
			if result.next != nil && result.from == a.b {
				if result.query == a.query && result.sort == a.sortBy && result.desc == a.descending {
					return result, true
				}
				d.changed(now)
			}
		default:
		}
	}
	if d.result == nil && !d.due.IsZero() && !now.Before(d.due) {
		d.first, d.due = time.Time{}, time.Time{}
		d.result = make(chan directorySnapshot, 1)
		r := directorySnapshot{from: a.b, query: a.query, sort: a.sortBy, desc: a.descending}
		go r.scan(d.ctx, d.result)
	}
	return result, false
}

// IDs are positions in a particular enumeration. Remap by exact leaf name
// and kind before accepting another command. Never let a newly inserted item
// inherit the selection or preview of a deleted one.
func (r directorySnapshot) install(a *app, top int) int {
	old, b := r.from, r.next
	selected := make(map[int]bool, len(a.selection))
	anchor, reenter := -1, 0
	keepPreview := false
	nextTop := min(top, max(0, len(r.order)-1))
	if len(a.selection) > 0 || top > 0 || a.nav.reenter != 0 {
		byName := make(map[string]int, len(a.selection)+2)
		for id := range a.selection {
			byName[old.items[id].name] = id
		}
		if a.nav.reenter > 0 && a.nav.reenter <= len(old.items) {
			id := a.nav.reenter - 1
			byName[old.items[id].name] = id
		}
		if top > 0 && top < len(a.order) {
			id := a.order[top]
			byName[old.items[id].name] = id
		}
		for pos, id := range r.order {
			e := b.items[id]
			prev, ok := byName[e.name]
			if !ok || old.items[prev].dir != e.dir {
				continue
			}
			if top > 0 && top < len(a.order) && a.order[top] == prev {
				nextTop = pos
			}
			if prev+1 == a.nav.reenter {
				reenter = id + 1
			}
			if !a.selection[prev] {
				continue
			}
			selected[id] = true
			if prev == a.anchor {
				anchor = id
			}
			keepPreview = len(a.selection) == 1 && !e.dir && sameDiskEntry(old.items[prev], e)
		}
	}
	a.stopTiles()
	a.b, a.order, a.selection, a.anchor = b, r.order, selected, anchor
	a.nav.cachedOrder = nil
	a.nav.matches = r.matches
	a.nav.top, a.nav.reenter = nextTop, reenter
	a.nav.offset = a.windowStart(nextTop - a.rowCapacity()/4)
	a.page = a.nav.offset / pageSize
	a.visit++
	v := &a.v
	v.Visit = a.visit
	v.HasPics, v.PhotoCount = len(b.photos) != 0, len(b.photos)
	names := b.tree.dirs[rootID].dirs
	v.Description = fmt.Sprintf("%d 个文件夹", len(names))
	// Refresh just this branch. Respect collapsed ancestors and workspace roots.
	branch := a.disk.folder(b.file)
	branch.cancelRead()
	branch.children = make([]string, len(names))
	for i, id := range names {
		branch.children[i] = b.items[id].name
	}
	branch.loaded = true
	a.treeRows()
	a.rows()
	v.ScrollRow = nextTop
	if !keepPreview {
		a.refreshPreview()
	}
	a.revision++
	return nextTop
}
