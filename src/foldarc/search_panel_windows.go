//go:build !portable

package main

import (
	"cmp"
	"context"
	"golang.org/x/sys/windows"
	"path/filepath"
	"slices"
	"strings"
)

const lookupPageSize = 40

type lookupRow struct {
	Hits, PathHits                 labelSpans
	ID                             int
	Name, Parent, Kind, Size, Date string
}
type lookupView struct {
	Active, Collection, Here, Pane, Running, Stopped, Limited, Invalid, Copied bool
	Count, Seen, Skipped, Page, Pages, Pick, Sort                              int
	Path, Dir                                                                  string
	Rows                                                                       []lookupRow `json:"-"`
}

type fileFinder struct {
	lookupView
	root, query       string
	next, base        int
	hits              []fileMatch
	order             []int
	cancel            context.CancelFunc
	batches           <-chan searchBatch
	accepted          chan<- struct{}
	gate              chan struct{}
	dirty, scroll     bool
	progress, editing bool
}

func (f *fileFinder) halt() {
	if f.cancel != nil {
		f.cancel()
		f.cancel = nil
	}
	f.Running = false
	f.batches, f.accepted = nil, nil
}
func (f *fileFinder) clear() {
	f.halt()
	*f = fileFinder{next: f.next, gate: f.gate, dirty: true}
}

// Drop the previous receiver at the first edit. Debounce the *next*
// read, never cancellation. Keep the search pane mounted and retain its
// scope, even if the user types and then immediately undoes the edit.
func (f *fileFinder) editingQuery(value string) {
	if !f.Active || !f.Pane || f.editing || value == f.query {
		return
	}
	collection, here, root, query := f.Collection, f.Here, f.root, f.query
	f.clear()
	f.Active, f.Pane, f.editing = true, true, true
	f.Collection, f.Here, f.root, f.query = collection, here, root, query
}

func fixedSearchRoots(ctx context.Context, drives []locationTile) []string {
	var roots []string
	for _, drive := range drives {
		if ctx.Err() != nil {
			return nil
		}
		name, err := windows.UTF16PtrFromString(drive.Name)
		if err == nil && !drive.Virtual && windows.GetDriveType(name) == windows.DRIVE_FIXED {
			roots = append(roots, drive.Name)
		}
	}
	return roots
}

// Keep search paths out of the book. Row IDs on the normal grid continue to
// belong exclusively to that folder, even during a cross-drive search.
func (f *fileFinder) start(a *app, submit, here bool) {
	fromPane := f.Pane && !f.Collection && !f.Here && here && f.query == a.query
	f.clear()
	b := a.b
	if b == nil || a.query == "" || !b.local || b.shelf != nil || a.v.Shelf != 0 || !a.v.listing() {
		return
	}
	plan := compileSearch(a.query)
	collection := describeLocation(b.file).collection()
	f.root, f.query = b.file, a.query
	f.Active, f.Here, f.Collection = true, here, collection
	f.base = f.next
	f.Invalid = plan.invalid || len(plan.terms)+len(plan.content) == 0
	f.Pane = collection && submit || !collection && (f.Invalid || plan.path || len(plan.content) > 0 || !here && len(b.tree.dirs[rootID].dirs) > 0)
	if !f.Pane {
		if fromPane {
			// Only materialize the in-folder order when it becomes visible.
			a.reorder()
			a.revision++
		}
		f.Count = f.visibleCount(a)
		return
	}
	if f.Invalid {
		return
	}
	roots := []string{b.file}
	var drives []locationTile
	if collection {
		drives = slices.Clone(b.drives)
	}
	if f.gate == nil {
		f.gate = make(chan struct{}, 1)
	}
	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan searchBatch, 1)
	accepted := make(chan struct{}, 1)
	f.accepted = accepted
	f.batches, f.cancel, f.Running, f.scroll = out, cancel, true, true
	wake, gate := a.wake, f.gate
	go func() {
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		case <-ctx.Done():
			return
		}
		if collection {
			roots = fixedSearchRoots(ctx, drives)
		}
		workers := searchWorkers(roots, !here || collection, plan)
		scanWithWorkers(ctx, roots, !here || collection, plan, func(result searchBatch) bool {
			return deliverSearchBatch(ctx, out, accepted, wake, result)
		}, searchQueueLimit, workers)
	}()
}

// A buffered send only measures queue space. Include the time until the
// window actually takes the batch in the adaptive reader's latency sample.
// Only the producer may wait. Each query owns its own acknowledgement.
func deliverSearchBatch(ctx context.Context, out chan<- searchBatch, accepted <-chan struct{}, wake func(), b searchBatch) bool {
	select {
	case out <- b:
	case <-ctx.Done():
		return false
	}
	if wake != nil {
		wake()
	}
	if b.done {
		return true
	}
	select {
	case <-accepted:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

func (f *fileFinder) visibleCount(a *app) int {
	if f.Collection {
		return len(a.v.Locations)
	}
	return len(a.order)
}
func (f *fileFinder) poll(a *app) {
	if !f.Active {
		return
	}
	if a.b == nil || !a.b.local || a.b.file != f.root || !a.v.listing() || a.query != f.query {
		f.clear()
		return
	}
	if !f.Pane && f.Count != f.visibleCount(a) {
		f.Count = f.visibleCount(a)
		f.dirty = true
	}
	for range 4 {
		select {
		case b := <-f.batches:
			if !b.done {
				select {
				case f.accepted <- struct{}{}:
				default:
				}
			}
			for _, item := range b.hits {
				f.order = append(f.order, len(f.hits))
				f.hits = append(f.hits, item)
			}
			f.next = f.base + len(f.hits)
			f.Count = len(f.hits)
			f.Seen, f.Skipped, f.Limited = b.seen, b.skipped+b.large, b.limited
			f.progress = true
			f.dirty = f.dirty || len(b.hits) != 0 || b.done
			if b.done {
				f.halt()
				if f.Sort != 0 {
					f.sortRows()
				}
				return
			}
		default:
			return
		}
	}
}
func (f *fileFinder) item(key int) *fileMatch {
	i := key - f.base - 1
	if !f.Pane || i < 0 || i >= len(f.hits) {
		return nil
	}
	return &f.hits[i]
}
func (f *fileFinder) sortRows() {
	slices.SortFunc(f.order, func(i, j int) int {
		a, b := f.hits[i], f.hits[j]
		n := 0
		switch f.Sort {
		case 1:
			n = naturalCompare(filepath.Base(a.path), filepath.Base(b.path))
		case 2:
			n = naturalCompare(filepath.Dir(a.path), filepath.Dir(b.path))
		case 3:
			n = cmp.Compare(a.size, b.size)
		case 4:
			n = a.modified.Compare(b.modified)
		}
		if n == 0 {
			n = naturalCompare(a.path, b.path)
		}
		if f.Dir == "↓" {
			return -n
		}
		return n
	})
	f.Page = 1
	if f.Pick > 0 {
		f.Page = max(0, slices.Index(f.order, f.Pick-f.base-1))/lookupPageSize + 1
	}
	f.scroll = true
}

// Keep the distinguishing end of deep paths visible. The toolbar and copy
// action always use the original absolute path, including the drive name.
func lookupParent(path string, plan *searchPlan) string {
	parent := filepath.Dir(path)
	parts := []rune(parent)
	if len(parts) <= 34 {
		return parent
	}
	// The path term may have matched an ancestor which normal tail
	// elision would remove. Keep that match visible, including non-BMP names.
	if spans := plan.matchRanges(parent, true); len(spans) > 0 {
		units, start, end := 0, 0, 0
		for i, c := range parts {
			if units <= spans[0] {
				start = i
			}
			if units >= spans[0]+spans[1] {
				break
			}
			units++
			if c > 0xffff {
				units++
			}
			end = i + 1
		}
		lo := max(0, start-6)
		hi := min(len(parts), max(lo+30, end+4))
		prefix, suffix := "", ""
		if lo > 0 {
			prefix = "…"
		}
		if hi < len(parts) {
			suffix = "…"
		}
		return prefix + string(parts[lo:hi]) + suffix
	}
	tail := string(parts[len(parts)-28:])
	if i := strings.IndexByte(tail, filepath.Separator); i >= 0 && i+1 < len(tail) {
		tail = tail[i+1:]
	}
	return filepath.VolumeName(parent) + "\\…\\" + tail
}

func (m *listMouse) publishFinder() {
	f := &m.finder
	f.poll(m.a)
	// Progress-only updates should not invalidate the result grid.
	if f.progress || f.dirty {
		m.setField("lookupStats", struct{ Seen, Skipped int }{f.Seen, f.Skipped})
		f.progress = false
	}
	if !f.dirty {
		return
	}
	f.dirty = false
	rowsChanged := len(f.Rows) == 0
	if f.Pane {
		f.Pages = (f.Count + lookupPageSize - 1) / lookupPageSize
		f.Page = max(1, min(f.Page, f.Pages))
		start := (f.Page - 1) * lookupPageSize
		ids := f.order[start:min(start+lookupPageSize, len(f.order))]
		changed := len(ids) != len(f.Rows)
		if !changed {
			for i, id := range ids {
				if f.Rows[i].ID != f.base+id+1 {
					changed = true
					break
				}
			}
		}
		rowsChanged = changed || len(ids) == 0
		if changed {
			plan := compileSearch(f.query)
			f.Rows = nil
			for _, idx := range ids {
				h := f.hits[idx]
				name := filepath.Base(h.path)
				r := lookupRow{ID: f.base + idx + 1, Name: name, Parent: lookupParent(h.path, plan), Kind: "file", Size: size(h.size), Date: "—"}
				if !h.modified.IsZero() {
					r.Date = h.modified.Format("2006-01-02 15:04")
				}
				switch {
				case h.dir:
					r.Kind = "dir"
					r.Size = "—"
				case nestedArchive(name):
					r.Kind = "archive"
				case fileIcon(row{Name: name}) == "image":
					r.Kind = "image"
				case plainSearchFile(name):
					r.Kind = "text"
				}
				r.Hits = plan.marks(name, false)
				if plan.path {
					r.PathHits = plan.marks(r.Parent, true)
					if r.Hits == "" && r.PathHits == "" {
						r.Hits = plan.marks(name, true)
					}
				}
				f.Rows = append(f.Rows, r)
			}
		}
	} else {
		f.Rows = nil
	}
	if rowsChanged || !f.Pane {
		m.setField("lookupRows", f.Rows)
	}
	m.setField("finder", f.lookupView)
	if f.scroll {
		f.scroll = false
		offset := 0
		if f.Pick > 0 {
			offset = max(0, slices.Index(f.order, f.Pick-f.base-1)%lookupPageSize-4) * 42
		}
		m.ui("debug_scroll_set", m.find("lookupScroll"), dip(float32(offset)))
	}
}

func (m *listMouse) lookupAction(c command) bool {
	a, f := m.a, &m.finder
	if !strings.HasPrefix(c.Op, "lookup") {
		return false
	}
	if !f.Active || f.editing || a.v.Busy || a.v.Dialog != nil || a.b == nil || a.b.file != f.root || a.query != f.query {
		return true
	}
	f.dirty = true
	f.Copied = false
	switch c.Op {
	case "lookupScope":
		f.start(a, false, c.Index == 1)
	case "lookupRetry":
		f.start(a, true, f.Here)
	case "lookupStop":
		if f.Running {
			f.halt()
			f.Stopped = true
			if f.Sort != 0 {
				f.sortRows()
			}
		}
	case "lookupSort":
		if c.Index < 1 || c.Index > 4 {
			return true
		}
		if c.Index == f.Sort && f.Dir == "↑" {
			f.Dir = "↓"
		} else {
			f.Dir = "↑"
		}
		f.Sort = c.Index
		f.sortRows()
	case "lookupMove":
		if len(f.order) == 0 {
			return true
		}
		pos := slices.Index(f.order, f.Pick-f.base-1)
		switch c.Index {
		case 38:
			pos--
		case 40:
			pos++
		case 33:
			pos -= lookupPageSize
		case 34:
			pos += lookupPageSize
		case 36:
			pos = 0
		case 35:
			pos = len(f.order) - 1
		}
		pos = max(0, min(len(f.order)-1, pos))
		f.Page = pos/lookupPageSize + 1
		f.Pick = f.base + f.order[pos] + 1
		f.Path = f.item(f.Pick).path
		f.scroll = true
	case "lookupPage":
		if c.Index == 1 {
			f.Page++
		} else {
			f.Page--
		}
		f.Pick, f.Path, f.scroll = 0, "", true
	case "lookupPick", "lookupOpen", "lookupLocate", "lookupCopy":
		h := f.item(c.Index)
		if h == nil {
			return true
		}
		f.Pick, f.Path = c.Index, h.path
		switch c.Op {
		case "lookupCopy":
			if err := copyPathText(h.path); err != nil {
				a.status(err.Error(), true)
			} else {
				f.Copied = true
			}
		case "lookupOpen", "lookupLocate":
			if c.Op == "lookupOpen" && h.dir {
				a.explore(h.path, "", "dir")
			} else {
				a.explore(filepath.Dir(h.path), filepath.Base(h.path), "dir")
			}
		case "lookupPick":
			m.ui("window_focus_widget", m.win, 0)
		}
	}
	return true
}
