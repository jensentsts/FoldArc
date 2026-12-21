package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const version = "1.7.1"
const pageSize = 48

type row struct {
	Hits                                                              labelSpans `json:",omitempty"`
	Origin                                                            string     `json:",omitempty"`
	Thumb                                                             string     `json:",omitempty"`
	Archive                                                           bool
	CanOpen, Picture, Package                                         bool
	ID                                                                int
	Name, Display, Type, Size, Packed, Date, Ratio, Mark, Class, Icon string
}

// LocationCapabilities describes the operations a location provider implements.
// It is separate from selection, edit locks and other transient command state.
type view struct {
	Published                                  bool
	ShelfBar                                   string
	Actions                                    locationCapabilities
	RootPreference                             string
	TabIcons                                   map[int]string
	FailureTitle, FailureMessage               string     `json:",omitempty"`
	About                                      *aboutView `json:",omitempty"`
	Vacant                                     bool
	Plugins                                    *shelfPanel      `json:",omitempty"`
	PreviewToggles                             []previewSetting `json:",omitempty"`
	Shelf, ShelfKind, ShelfDays                int
	ShelfTop, Restorable, TextClip             bool
	SendArchive, CanRecordPaths, CanStoreFiles bool
	ShelfUsage                                 string
	HasUnsaved                                 bool
	FolderID, TabID, Saves                     int
	ReadOnly, FixedLock, Dirty, Draft          bool
	Settings, HistoryPos                       int
	HasDraft                                   bool
	DraftID                                    uint64           `json:",omitempty"`
	Options                                    *creationOptions `json:",omitempty"`
	Collection                                 bool
	LocationPicked, LocationCount              int
	driveAnchor                                int
	LocationIcon                               string         `json:",omitempty"`
	Locations                                  []locationTile `json:",omitempty"`
	ThumbRev                                   uint64
	ThumbBusy                                  bool
	Opening                                    bool
	Across                                     int
	Dialog                                     *decision
	Local, ArchiveRoot                         bool
	Depth                                      int
	Visit                                      uint64
	Current                                    *row
	Editing                                    int
	IsISO, Mounted, MountOnly                  bool
	CanEdit, Exit                              bool
	Tree, Crumbs, Places                       []nodeView
	Dir, Offset, ScrollRow                     int
	ScrollDIP                                  float64
	CanUp, CanBack, CanForward, MoreDirs       bool
	ParentFocus, EmptyArchive                  bool
	Address                                    string
	Query, Estimate                            string
	Preview                                    preview

	AllSelected                                                                                                    bool
	MatchCount                                                                                                     int
	SortKey                                                                                                        string
	SortDescending                                                                                                 bool
	Screen, Title, Kind, Description, Status, Summary, PageText, Caption, Number, Dimensions, Result, ProgressName string
	Busy, Failed, Prev, Next, HasPics, HasArchive, HasBook, CanAdd                                                 bool
	Progress, Pages, PhotoCount, Selected                                                                          int
	Rows                                                                                                           []row
}
type command struct {
	TabID                            int    // Originating tab for pane-local events. Zero means the current command target.
	searchInPane                     bool   // The desktop scanner owns the results for a recursive folder query.
	dragVisit                        uint64 // File drag commands refer to a row of this listing only.
	destination                      string // Native picker result, never deserialized from commands.
	lockAfterSave                    bool   // Only carried by the user's explicit save-and-lock request.
	Spanned                          bool
	Volume                           string
	Request                          int
	IDs                              []int
	Op, Text, Mode, Format, Password string
	Index, End                       int
}
type app struct {
	quickOutputs    []string
	quickVisit      uint64
	panes           managerPanes
	noticeID        int
	changeID        int
	pluginDetail    int
	pluginPanelOpen bool
	drawPages       bool
	locationNames   map[string]string // Host display names keyed by canonical location, never by label.
	device          clipboardDevice
	plugins         pluginRuntime
	workspace
	history                  navigationHistory
	rowSpare                 []row
	sources                  *sourceBrowser
	pasted                   pasteFiles
	site                     *archiveSite
	tiles                    tileState
	tileCols                 int
	mounts                   map[string]disc
	parents                  []archiveLevel
	pending                  *archiveInput
	disk                     diskNavigation
	visit                    uint64
	edit                     editSession
	lang                     int
	nav                      navigator
	peek                     previewState
	cfg                      preferences
	v                        view
	b                        *book
	files                    []string
	selection                map[int]bool
	order                    []int
	page, pos, anchor        int
	savedPassword            string
	query, sortBy            string
	descending               bool
	revision, frameID, epoch uint64
	current                  *frame
	cache                    frames
	mediaCheck, galleryIdle  time.Time
	update                   chan func()
	wake                     func()
	failureDetail            string
	worker                   readerGate
	cancel, stopImage        context.CancelFunc
	closing, settingsError   bool
}

func newApp() *app {
	a := &app{device: systemClipboard{}, cfg: defaults(), update: make(chan func(), 128), revision: 1}
	a.home()
	return a
}
func (a *app) home() {
	a.adding = nil
	a.leaveSources()
	a.v = view{Screen: "home", Title: "叠卷", Status: "就绪", Rows: []row{}, HasBook: a.b != nil}
	a.historyFlags()
}
func size(n int64) string {
	if n < 0 {
		return "—"
	}
	var buf [32]byte
	if n < 1024 {
		return string(append(strconv.AppendInt(buf[:0], n, 10), ' ', 'B'))
	}
	// KiB and MiB dominate file lists. Both are powers of two, so the
	// one-decimal label can be rounded exactly, including ties to even.
	if n < 1<<30 {
		shift, unit := uint(10), " KiB"
		if n >= 1<<20 {
			shift, unit = 20, " MiB"
		}
		scaled := n * 10
		q := scaled >> shift
		half := int64(1) << (shift - 1)
		if rem := scaled - q<<shift; rem > half || rem == half && q&1 != 0 {
			q++
		}
		s := strconv.AppendInt(buf[:0], q/10, 10)
		s = append(s, '.', byte(q%10)+'0')
		return string(append(s, unit...))
	}
	f := float64(n) / (1 << 30)
	for _, u := range []string{"GiB", "TiB", "PiB", "EiB"} {
		if f < 1024 {
			s := strconv.AppendFloat(buf[:0], f, 'f', 2, 64)
			return string(append(append(s, ' '), u...))
		}
		f /= 1024
	}
	return "—"
}

func (a *app) status(s string, failed bool) {
	a.failureDetail = ""
	a.settingsError = false
	a.v.Status = s
	a.v.Failed = failed
	a.revision++
}
func (a *app) failOperation(err error) {
	var target *os.PathError
	if errors.As(err, &target) {
		var reason string
		switch {
		case errors.Is(err, os.ErrPermission):
			reason = "没有访问权限"
		case errors.Is(err, os.ErrNotExist):
			reason = "找不到文件或文件夹"
		case errors.Is(err, os.ErrExist):
			reason = "同名文件或文件夹已存在"
		}
		if reason != "" {
			a.status(reason+"  "+target.Path, true)
			a.failureDetail = err.Error()
			return
		}
	}
	a.status(err.Error(), true)
}

func (a *app) drain() {
	a.maintainMedia()
	// Leave updates produced during this tick for the next one. A continuous
	// stream of background results must yield to input and painting.
	// Even a completely full completion queue cannot monopolize a frame.
	const maxCallbacks = 16
	for range min(len(a.update), maxCallbacks) {
		select {
		case fn := <-a.update:
			fn()
			a.revision++
		default:
			return
		}
	}
}
func (a *app) stop() {
	a.stopTiles()
	a.cancelPreview()
	a.epoch++
	if a.stopImage != nil {
		a.stopImage()
		a.stopImage = nil
	}
}
func (a *app) shutdown() {
	a.disk.resetFolders()
	a.resetPlugins()
	a.stop()
	if a.cancel != nil {
		a.cancel()
	}
	for a.v.Busy {
		(<-a.update)()
	}
	a.worker.Lock()
	defer a.worker.Unlock()
	a.closeBooks()
	a.pasted.clear()
	for _, t := range a.tabs {
		t.form.pastes.clear()
		t.clearCopies()
		t.base.Close()
	}
	a.tabs = nil
	a.cleanReadCopies()
	a.releaseTreeCopies()
}

type job func(context.Context, progress) (func(), error)

// Isolate third-party readers and encoders at the job boundary. Let the
// job unwind its cleanup first, then use the normal failure path on the UI
// thread. Never run a success callback or retry a write after a panic.
func runArchiveJob(ctx context.Context, fn job, notify progress) (after func(), err error) {
	defer func() {
		if recover() != nil {
			after = nil
			err = errors.New("压缩任务异常中止，请检查文件后重试")
		}
	}()
	return fn(ctx, notify)
}

// Only the UI thread mutates view state. Archive tasks and the decoder share one lock.
func (a *app) run(title string, fn job) {
	if a.v.Busy {
		return
	}
	// Keep a completed preview and its scroll position behind an edit prompt.
	if !a.v.listing() || a.v.Preview.Kind == "loading" {
		a.stop()
	}
	a.savedPassword = ""
	a.stopTiles()
	a.v.Busy = true
	a.v.Result = ""
	a.v.Progress = 0
	a.v.ProgressName = ""
	a.status(title, false)
	ctx, cancel := context.WithCancel(a.cfg.TempRoot.context(context.Background()))
	a.cancel = cancel
	wake := a.wake
	go func() {
		var after func()
		var err error
		if a.worker.acquire(ctx) {
			after, err = runArchiveJob(ctx, fn, a.jobProgress())
			a.worker.Unlock()
		} else {
			err = ctx.Err()
		}
		a.update <- func() {
			cancel()
			a.cancel = nil
			a.v.Busy = false
			a.v.ProgressName = ""
			a.v.Progress = 0
			if err != nil {
				a.abortVisit(err)
			}
			if err != nil {
				a.recoverOpening()
			}
			if errors.Is(err, context.Canceled) {
				a.status("已取消", false)
			} else if err != nil {
				a.failOperation(err)
			} else if after != nil {
				after()
			}
			if a.v.listing() && a.v.Preview.Kind == "" {
				a.refreshPreview()
			}
		}
		if wake != nil {
			wake()
		}
	}()
}
func (a *app) open(file, pw string) {
	if a.v.Dialog != nil || a.v.Busy {
		return
	}
	if len(a.edit.copies) > 0 {
		a.review(func() { a.open(file, pw) })
		return
	}
	a.openInput(&archiveInput{file: file, member: -1}, pw)
}
func (a *app) list() {
	a.leaveSources()
	if a.b == nil {
		a.emptyWorkspace()
		return
	}
	a.stop()
	b := a.b
	if b.tree == nil {
		if err := b.buildTree(context.Background()); err != nil {
			a.status(err.Error(), true)
			return
		}
		a.initNav()
	}
	kind := strings.ToUpper(b.kind)
	if kind == "FOLDER" {
		kind = "本地相册"
	}
	a.v = view{Screen: "list", Title: filepath.Base(b.file), Kind: kind, HasBook: true, Vacant: b.kind == "workspace", HasArchive: b.kind != "folder" && b.kind != "workspace", HasPics: len(b.photos) > 0, PhotoCount: len(b.photos), Status: "就绪"}
	a.v.Description = fmt.Sprintf("全包 %d 项", b.tree.raw)
	if b.parts != nil {
		a.v.Kind += fmt.Sprintf(" · %d 卷", len(b.parts.names))
	}
	a.v.IsISO = b.kind == "iso" && !b.nested
	if a.v.IsISO && b.mounted.device == "" {
		b.mounted = a.mounts[b.file]
	}
	if !b.local {
		a.adding = nil
	}
	if a.v.HasArchive && !b.nested {
		a.registerBook(b)
	}
	a.v.Local = b.local
	a.v.Depth = len(a.parents)
	a.v.Visit = a.visit
	a.v.Mounted = b.mounted.device != ""
	a.v.MountOnly = b.mountOnly
	if b.mountOnly {
		a.v.HasArchive = false
		a.v.Status = "此镜像请挂载后浏览"
	}
	if a.v.Vacant {
		a.v.Title = a.translate(workspaceTitle)
		a.v.Kind, a.v.Description, a.v.HasBook = a.v.Title, "", false
	} else if b.local {
		a.v.Kind = "本地文件"
		a.v.Title = folderLabel(b.file)
		a.v.Description = fmt.Sprintf("%d 个文件夹", len(b.tree.dirs[rootID].dirs))
	} else if b.kind == "folder" {
		a.v.Description = fmt.Sprintf("%d 张图片", len(b.photos))
	}
	if a.order == nil {
		a.reorder()
	} else {
		a.treeRows()
		a.rows()
		a.refreshPreview()
		if a.nav.top > 0 {
			a.v.ScrollRow = a.nav.top
		}
	}
}
func (a *app) reorder() {
	a.v.ParentFocus = false
	a.orderEntries()
	a.treeRows()
	a.rows()
	a.refreshPreview()
}

// Panels select an explicit key or direction. Column clicks toggle a key.
func (a *app) sortState() (string, bool) {
	if a.sortBy != "" {
		return a.sortBy, a.descending
	}
	if a.b != nil && a.b.shelf != nil {
		return "date", true
	}
	return "name", false
}

func (a *app) setSort(key string, explicit bool) {
	field, desc := a.sortState()
	switch key {
	case "asc", "desc":
		desc = key == "desc"
	case "source", "origin", "packed", "ratio", "name", "size", "type", "date":
		if (key == "source" || key == "origin") && !a.v.Draft ||
			(key == "packed" || key == "ratio") && (a.v.Local || a.v.Draft) {
			return
		}
		if !explicit {
			desc = a.sortBy == key && !desc
		}
		field = key
	default:
		return
	}
	if field == a.sortBy && desc == a.descending {
		return
	}
	if field == a.sortBy && field != "origin" && a.order != nil && a.b.shelf == nil {
		a.descending = desc
		a.page, a.nav.offset, a.nav.top = 0, 0, 0
		a.v.ParentFocus = false
		if !a.restoreOrder() {
			a.reverseOrder()
			a.rememberOrder()
		}
		a.treeRows()
		a.rows()
		a.refreshPreview()
		return
	}
	a.sortBy, a.descending = field, desc
	a.reorder()
}

func (a *app) orderEntries() {
	a.page = 0
	a.nav.offset = 0
	a.nav.top = 0
	if !a.restoreOrder() {
		a.order = a.visibleItems()
		// A local scan already stores children in natural name order.
		// Filtering is stable; avoid sorting the same rows on each edit.
		if a.b.flat && a.nav.dir == rootID && a.b.shelf == nil && (a.sortBy == "" || a.sortBy == "name") && !a.descending {
			return
		}
		items := a.b.items
		var types func(int) string
		if a.sortBy == "type" {
			types = orderTypes(items, a.order)
		}
		if a.sortBy == "source" {
			if a.descending {
				slices.Reverse(a.order)
			}
		} else {
			sortIDs(a.order, func(i, j int) int {
				l, r := &items[i], &items[j]

				if a.b.shelf != nil && a.sortBy == "" {
					if d := r.mod.Compare(l.mod); d != 0 {
						return d
					}
				}
				if l.dir != r.dir {
					if l.dir {
						return -1
					}
					return 1
				}
				if a.descending {
					l, r = r, l
				}
				switch a.sortBy {
				case "type":
					if d := strings.Compare(types(i), types(j)); d != 0 {
						if a.descending {
							return -d
						}
						return d
					}
				case "origin":
					if a.sources != nil {
						if d := naturalCompare(filepath.Dir(a.sources.paths[l.id]), filepath.Dir(a.sources.paths[r.id])); d != 0 {
							return d
						}
					}
				case "ratio":
					if d := cmp.Compare(savings(*l), savings(*r)); d != 0 {
						return d
					}
				case "packed":
					if l.packed != r.packed {
						return cmp.Compare(l.packed, r.packed)
					}
				case "size":
					if l.size != r.size {
						return cmp.Compare(l.size, r.size)
					}
				case "date":
					if d := l.mod.Compare(r.mod); d != 0 {
						return d
					}
				}
				if d := naturalCompare(l.leaf(), r.leaf()); d != 0 {
					return d
				}
				return cmp.Compare(i, j)
			})
		}
		a.rememberOrder()
	}
}

// The up link occupies one visual slot. Offsets, selections and archive
// operations always refer to real entries in order, never to this slot.
func (v *view) leadingSlots() int {
	if v.listing() && v.CanUp {
		return 1
	}
	return 0
}

func (v *view) mountedLead() int {
	if v.Offset == 0 {
		return v.leadingSlots()
	}
	return 0
}

func (v *view) firstSlot() int {
	return v.Offset + v.leadingSlots() - v.mountedLead()
}

// Align the virtual window with the start of a complete visual row.
func (a *app) windowStart(index int) int {
	cols, lead := max(1, a.tileCols), a.v.leadingSlots()
	last := max(0, len(a.order)+lead-a.rowCapacity()+cols-1)
	return max(0, min(max(0, index)+lead, last)/cols*cols-lead)
}

func (a *app) rowCapacity() int {
	if a.v.listing() && a.tileCols > 1 {
		return a.tileCols * max(18, (pageSize+a.tileCols-1)/a.tileCols)
	}
	return pageSize
}
func (a *app) rows() { a.renderRows(false) }

// Scrolling cannot change selection, order or totals. Reuse the overlap of
// consecutive windows and format only the newly exposed entries.
func (a *app) renderRows(scroll bool) {
	v := &a.v
	n := len(a.order)

	pages := max(1, (n+pageSize-1)/pageSize)
	a.page = min(max(a.page, 0), pages-1)
	v.Prev = a.page > 0
	v.Next = a.page+1 < pages
	prev, oldStart := v.Rows, v.Offset
	if !scroll || v.PageText == "" || v.Pages != pages || oldStart/pageSize != a.page {
		v.PageText = strconv.Itoa(a.page+1) + " / " + strconv.Itoa(pages)
	}
	v.Pages = pages
	// Two buffers suffice for scrolling and directory switches. Never
	// overwrite the previous window while it can supply overlapping rows.
	capacity := min(n, a.rowCapacity())
	if cap(a.rowSpare) >= capacity && a.rowSpare != nil {
		if len(a.rowSpare) > capacity {
			clear(a.rowSpare[capacity:])
		}
		v.Rows = a.rowSpare[:0]
	} else {
		v.Rows = make([]row, 0, capacity)
	}
	a.rowSpare = prev
	start := a.page * pageSize
	if v.listing() {
		start = min(max(0, a.nav.offset), max(0, n-1))
		if a.tileCols > 1 {
			start = a.windowStart(start)
		}
		v.Offset = start
		v.ScrollRow = start
	}
	end := min(n, start+capacity)
	for j := start; j < end; j++ {
		id := a.order[j]
		if k := j - oldStart; scroll && k >= 0 && k < len(prev) && prev[k].ID == id {
			// Copy each continuous span at once, avoiding a write barrier
			// and a large struct copy on every overlapping row.
			i := j
			for i < end && i-oldStart < len(prev) && prev[i-oldStart].ID == a.order[i] {
				if len(a.selection) == 1 && prev[i-oldStart].Mark != "" {
					v.ScrollRow = max(start, i-5)
				}
				i++
			}
			v.Rows = append(v.Rows, prev[k:i-oldStart]...)
			j = i - 1
			continue
		}
		e := a.b.items[id]
		r := describeRow(id, e, a.query != "", a.b.local, a.b.local && a.b.shelf == nil)
		if ref := a.b.reference(e.name); ref != nil {
			r.Display = "↗  " + r.Name
			if e.dir {
				r.Size = "—"
			}
			if a.b.shelf.unresolved[e.name] {
				r.Display = "!  " + r.Name
				r.Size = "—"
			}
		}
		if l := a.b.shelf; l != nil && l.store.id == clipID {
			if rec := l.records[e.name]; rec != nil && rec.Kind == "文件" {
				r.Type = "文件位置"
			}
			if text := l.labels[e.name]; text != "" {
				r.Display = text
			}
		}
		if a.query != "" && path.Dir(e.name) != "." {
			r.Display = e.leaf() + "    ·    " + path.Dir(e.name)
		}
		if v.Draft {
			r.Name = a.sources.paths[id]
			r.Origin = filepath.Dir(r.Name)
			if _, ok := a.pasted[r.Name]; ok {
				r.Origin = a.translate("剪贴板")
			}
			if e.dir {
				r.Size = "—"
			}
		}
		a.markRow(&r, j)
		v.Rows = append(v.Rows, r)
	}
	if !scroll {
		a.selectionSummary()
	}
}

// Active and parked browsers share the same metadata, icons and display names.
// Drafts and shelf references add their own data after the common description.
func describeRow(id int, e entry, search, local, folder bool) row {
	r := row{ID: id, Name: e.name, Type: typeName(e), Ratio: savingsLabel(e), Size: size(e.size), Packed: size(e.packed), Date: "—"}
	if !search {
		r.Name = e.leaf()
	}
	if !e.mod.IsZero() {
		r.Date = e.mod.Format("2006-01-02 15:04")
	}
	r.Picture = e.picture
	if e.picture {
		r.Icon = "image"
		r.CanOpen = true
	} else {
		r.Icon = fileIcon(r)
		r.Archive = !e.dir && nestedArchive(e.name)
		r.Package = local && !e.dir && !r.Archive && archivePath(e.name)
		if r.Archive {
			r.Icon = "archive"
		}
		r.CanOpen = !e.dir && (canChooseEditor(e.name) || local && localProgram(e.name))
	}
	if folder && e.dir {
		r.Size = "—"
	}
	r.Display = r.Name
	return r
}

func (a *app) markRow(r *row, position int) {
	if a.selection[r.ID] {
		r.Mark, r.Class = "✓", "entry chosen"
		if len(a.selection) == 1 {
			a.v.ScrollRow = max(a.v.Offset, position-5)
		}
	} else {
		r.Mark, r.Class = "", "entry"
	}
}

// Selection alone never changes file metadata. Reuse the visible rows and
// retain the complete rebuild when navigation also moved the viewport.
func (a *app) updateSelection() {
	v := &a.v
	if v.Offset != a.nav.offset || v.MatchCount != len(a.order) || !v.listing() {
		a.rows()
		return
	}
	v.ScrollRow = v.Offset
	for i := range v.Rows {
		a.markRow(&v.Rows[i], v.Offset+i)
	}
	a.selectionSummary()
}

func (a *app) selectionSummary() {
	v := &a.v
	n := len(a.order)
	v.Selected = len(a.selection)
	v.MatchCount = n
	v.AllSelected = n > 0 && v.Selected >= n
	if v.AllSelected && n != len(a.b.items) {
		for _, id := range a.order {
			if !a.selection[id] {
				v.AllSelected = false
				break
			}
		}
	}
	v.SortKey, v.SortDescending = a.sortState()
	switch {
	case v.Draft:
		v.CanAdd = len(a.files) > 0
		v.Summary = "共 " + strconv.Itoa(len(a.files)) + " 个来源"
	case a.query != "" && !a.nav.resultsInPane:
		if v.Collection {
			n = len(v.Locations)
		}
		v.Summary = "匹配 " + strconv.Itoa(n) + " 项"
	case v.Collection:
		v.Summary = v.locationSummary()
	default:
		v.Summary = "当前 " + strconv.Itoa(n) + " 项"
	}
	if v.Collection {
		v.Description = a.translate(describeLocation(a.b.file).collectionTitle)
		if v.LocationCount > 0 {
			v.Summary += "   ·   已选 " + strconv.Itoa(v.LocationCount)
		}
	}
	if v.Selected > 0 {
		v.Summary += "   ·   已选 " + strconv.Itoa(v.Selected)
	}

	// Only format the label that will actually be displayed.
	switch {
	case v.Vacant || v.Draft:
		v.Estimate = ""
	case a.query != "" && v.Selected == 0 && !v.Collection:
		v.Estimate = size(a.nav.matches.bytes)
	case v.HasArchive && v.Selected > 0:
		v.Estimate = "已选  " + size(a.selectedSize()) + "    ·    预计解压后  " + size(a.b.total)
	case v.HasArchive:
		v.Estimate = "预计解压后  " + size(a.b.total)
	case !v.Local:
		v.Estimate = size(a.b.total)
	case v.Selected > 0:
		v.Estimate = ""
		if bytes := a.localSelectionSize(); bytes >= 0 {
			v.Estimate = "已选  " + size(bytes)
		}
	case v.Collection:
		v.Estimate = ""
	case a.b.shelf != nil && len(a.order) != len(a.b.items):
		v.Estimate = size(a.b.shelf.visible.bytes)
	default:
		v.Estimate = "当前目录  " + size(a.b.total)
	}
}

func (a *app) galleryArrows() {
	if a.v.Screen != "gallery" {
		return
	}
	n := a.v.PhotoCount
	a.v.Prev = n > 1 && (a.cfg.Loop || a.pos > 0)
	a.v.Next = n > 1 && (a.cfg.Loop || a.pos+1 < n)
}

// Only publish the latest request. Preload the neighbors in travel order.
func (a *app) show(pos int) {
	b := a.b
	if b == nil || len(b.photos) == 0 {
		return
	}
	n := len(b.photos)
	if !a.cfg.Loop && (pos < 0 || pos >= n) {
		return
	}
	a.stop()
	loop, prefetch := a.cfg.Loop, a.cfg.Prefetch
	pos = (pos%n + n) % n
	dir := 1
	if pos < a.pos {
		dir = -1
	}
	a.pos = pos
	a.v.Screen = "gallery"
	a.galleryIdle = time.Time{}
	a.historyFlags()
	a.galleryArrows()
	a.v.Rows = []row{}
	a.v.Number = fmt.Sprintf("%d / %d", pos+1, n)
	a.v.Caption = b.items[b.photos[pos]].name
	a.v.Dimensions = ""
	a.v.Result = ""
	a.status("正在读取图片…", false)
	ctx, cancel := context.WithCancel(context.Background())
	a.stopImage = cancel
	epoch := a.epoch
	go func() {
		if !a.worker.acquire(ctx) {
			return
		}
		defer a.worker.Unlock()
		pressure := mediaMemory.probe()
		a.cache.trim(pressure.frameBytes())
		for j, k := range []int{pos, pos + dir, pos - dir, pos + 2*dir} {
			if j > 0 && (!prefetch || j >= n || mediaMemory.current() != normalMemory) {
				return
			}
			if k < 0 || k >= n {
				if !loop {
					continue
				}
				k = (k + n) % n
			}
			if ctx.Err() != nil {
				return
			}
			f := a.cache.get(k)
			var err error
			if f == nil {
				f, err = b.readFrame(ctx, k)
				if ctx.Err() != nil {
					return
				}
				if err == nil {
					a.cache.put(f, mediaMemory.current().frameBytes())
				}
			}
			if j == 0 {
				select {
				case a.update <- func() {
					if a.epoch != epoch {
						return
					}
					a.current = f
					a.frameID++
					if err != nil {
						a.status(err.Error(), true)
						return
					}
					a.v.Dimensions = fmt.Sprintf("%d × %d", f.w, f.h)
					a.status("就绪", false)
				}:
				case <-ctx.Done():
					return
				}
				if f != nil && len(f.pixels) > frameBudget/3 {
					return
				}
			}
			if j >= 1 && b.stream != nil {
				return
			}
		}
	}()
}
func (a *app) stage(files []string) {
	if a.sources != nil && a.denyWrite() {
		return
	}
	a.stop()
	if a.sources == nil {
		a.remember()
		a.startDraft(nil)
	}
	a.appendFiles(files)
	a.loadSources()
}

func (a *app) appendFiles(files []string) {
	seen := make(map[string]bool, len(a.files)+len(files))
	for _, p := range a.files {
		seen[p] = true
	}
	for _, p := range files {
		if p != "" && !seen[p] {
			seen[p] = true
			a.files = append(a.files, p)
		}
	}
}
func (a *app) drop(paths []string) { a.dropWithKeys(paths, false, false) }

func (a *app) dropWithKeys(paths []string, ctrl, shift bool) {
	if a.v.Busy || a.v.Dialog != nil || len(paths) == 0 {
		return
	}
	if a.v.Settings != 0 {
		// The page behind Settings is not a drop target. Leave Settings only
		// when the requested document can actually replace it.
		if allArchives(paths) || len(paths) == 1 && (archivePath(paths[0]) || picture(paths[0])) {
			a.openMany(paths, "")
		} else {
			a.remember()
			a.leaveSources()
			a.startDraft(nil)
			a.appendFiles(paths)
			a.loadSources()
		}
		return
	}
	if a.v.Vacant {
		a.dropOnTree(paths)
		return
	}
	// A folder is a transfer target even if every source is ZIP-compatible.
	if a.v.listing() && a.v.Local && a.b != nil && a.b.local {
		if a.v.Shelf != 0 {
			a.manualFiles(paths)
			return
		}
		a.dropLocal(paths, ctrl, shift)
		return
	}
	if a.v.listing() && a.v.Draft {
		a.addInputs(paths)
		return
	}
	if allArchives(paths) {
		a.openMany(paths, "")
		return
	}
	if a.v.ReadOnly && (len(paths) != 1 || !nestedArchive(paths[0]) && !picture(paths[0])) {
		a.denyWrite()
		return
	}
	if a.v.ReadOnly {
		a.open(paths[0], "")
		return
	}
	if a.v.Screen == "list" && a.v.HasArchive {
		if len(paths) == 1 && (nestedArchive(paths[0]) || picture(paths[0])) {
			a.ask(decision{Title: "如何处理拖入的文件？", Detail: filepath.Base(paths[0]), Primary: "添加到压缩包", Secondary: "单独打开"}, func(choice int, _ string) {
				if choice == 2 {
					a.open(paths[0], "")
				} else {
					a.addToBook(paths)
				}
			})
		} else {
			a.addToBook(paths)
		}
		return
	}
	if !a.v.Draft && len(paths) == 1 && (archivePath(paths[0]) || picture(paths[0])) {
		a.open(paths[0], "")
	} else {
		a.stage(paths)
	}
}

func (a *app) addInputs(paths []string) {
	if a.v.Shelf != 0 && a.v.listing() {
		a.manualFiles(paths)
		return
	}
	if len(paths) == 0 || a.v.Busy || a.v.Dialog != nil || a.denyWrite() {
		return
	}
	if a.v.HasArchive {
		a.addToBook(paths)
	} else if a.v.Draft {
		a.stage(paths)
	}
}

func (a *app) chooseAddKind() {
	a.ask(decision{Title: "添加文件或文件夹", Primary: "添加文件", Secondary: "添加文件夹"}, func(choice int, _ string) {
		switch choice {
		case 1:
			a.addInputs(a.pick("add", ""))
		case 2:
			a.addInputs(a.pick("adddir", ""))
		}
	})
}

// Some platform pickers only support one kind of selection per dialog.
func (a *app) chooseOpenKind(pw string) {
	a.ask(decision{Title: "打开文件或文件夹", Primary: "打开压缩包或图片", Secondary: "打开文件夹"}, func(choice int, _ string) {
		if choice == 2 {
			a.act(command{Op: "folder"})
		} else if choice == 1 {
			a.openMany(a.pick("open", ""), pw)
		}
	})
}

func (a *app) pick(kind, hint string) []string {
	p, err := choose(kind, hint)
	if err != nil {
		a.status(err.Error(), true)
		return nil
	}
	return p
}
func (a *app) act(c command) {
	a.quickOutputs = nil
	if c.TabID != 0 {
		a.routeTabCommand(c)
		return
	}
	if !a.browserCommands().allows(c.Op) && !(c.Op == "packSelection" && a.selectedPeer() != nil) {
		return
	}
	a.revision++
	if c.Op == "answer" {
		a.answer(c)
		return
	}
	if a.v.Dialog != nil || a.edit.exit {
		return
	}
	if c.Op == "dismissError" || c.Op == "errorDetails" {
		if a.v.Failed && !a.v.Busy {
			if c.Op == "dismissError" {
				a.status("就绪", false)
			} else {
				detail := a.failureDetail
				if detail == "" {
					detail = a.present().Status
				}
				a.ask(decision{Title: "文件操作失败", Informational: true, Detail: shorten(detail, 460), Primary: "确定", settingsTab: a.v.Settings}, nil)
			}
		}
		return
	}
	if c.Op == "pref" {
		a.configure(c.Text, c.Index)
		return
	}
	if a.v.Busy {
		if c.Op == "cancel" && a.cancel != nil {
			a.cancel()
			a.status("正在取消…", false)
		}
		return
	}
	if len(a.edit.copies) > 0 && (c.Op == "home" || c.Op == "archives" || c.Op == "manager" || c.Op == "new" || c.Op == "quit") {
		a.review(func() { a.act(c) })
		return
	}
	switch c.Op {
	case "paneNew", "paneMove", "paneResize", "paneClose", "paneKeep", "paneDetach", "paneSelect", "paneSplit", "paneDock", "paneActivate", "paneUp", "panePick", "paneOpen", "panePrev", "paneNext", "paneCycle":
		a.paneAction(c)
		return
	}
	if a.shelfAction(c) || a.workspaceAction(c) || requiresWrite(c.Op) && a.denyWrite() {
		return
	}
	b := a.b
	switch c.Op {
	case "address":
		a.jump(c.Text)
	case "pickSources":
		if a.v.listing() && a.v.Options != nil {
			a.requestAdd()
		}
	case "browseSources":
		a.browseSources()
	case "newFolder", "newFile", "newEmptyZip":
		a.newItem(c)
	case "explore", "packSelection", "joinDraft", "systemFolder", "refreshDir":
		a.fileManager(c.Op)
	case "shellOn", "shellOff":
		a.setupShell(c.Op == "shellOff", shellClassic)
	case "zipOn", "zipOff":
		a.setupShell(c.Op == "zipOff", shellPreview)
	case "modernOn", "modernOff":
		a.setupShell(c.Op == "modernOff", shellModern)
	case "defaults":
		a.defaults()
	case "mount", "eject":
		a.manageDisc(c.Op == "eject")
	case "rename":
		a.renameSelected()
	case "insert", "insertDir", "replace", "delete", "editFile", "chooseEditor", "review":
		a.editAction(c)
	case "settings", "settingsReturn":
		if c.Op == "settingsReturn" && a.v.Settings == 0 {
			return
		}
		if c.Op == "settings" && a.v.Settings == 6 && a.pluginDetail != 0 {
			a.pluginDetail = 0
			a.pluginPanel()
			return
		}
		a.noticeID, a.changeID, a.pluginDetail = 0, 0, 0
		if a.v.Settings != 0 {
			if len(a.history.past) == 0 {
				a.v.Settings = 0
				a.historyFlags()
				return
			}
			a.travel(false)
		} else {
			a.remember()
			a.v.Settings = 1
			a.historyFlags()
		}
	case "notice":
		if a.v.Settings == aboutTab+1 && c.Index >= 0 && c.Index <= len(credits) {
			a.noticeID, a.changeID = c.Index, 0
		}
	case "changes":
		if a.v.Settings == aboutTab+1 && c.Index >= 0 && c.Index <= len(releaseHistory) {
			a.changeID, a.noticeID = c.Index, 0
		}
	case "aboutLink":
		if url := aboutURL(c.Index, a.noticeID); a.v.Settings == aboutTab+1 && url != "" {
			if err := launch(url); err != nil {
				a.status("无法打开链接 · "+url, true)
			}
		}
	case "refreshPreviewOptions":
		if a.v.Settings == 5 || a.v.Settings == 6 {
			a.refreshPreviewOptions()
		}
	case "tab":
		if a.v.Settings != 0 && c.Index >= 0 && c.Index <= aboutTab+1 {
			a.noticeID, a.changeID = 0, 0
			a.pluginDetail = 0
			a.v.Settings = c.Index + 1
			if c.Index == 4 || c.Index == 5 {
				a.refreshPreviewOptions()
			}
			if c.Index == 5 || c.Index == 3 {
				a.pluginPanel()
			}
		}
	case "backDir", "forwardDir":
		a.travel(c.Op == "forwardDir")
	case "home":
		if a.v.Screen == "home" && a.v.Settings != 0 {
			a.act(command{Op: "settingsReturn"})
			return
		}
		if a.v.Screen == "home" {
			return
		}
		a.remember()
		a.stop()
		a.home()
	case "list":
		if (a.v.Draft || a.v.Screen != "list") && a.v.HasBook {
			a.remember()
		}
		a.list()
	case "open":
		a.requestOpen(c.Password)
	case "folder":
		if p := a.pick("folder", ""); len(p) > 0 {
			a.explore(p[0], "", "dir")
		}
	case "archives":
		a.showArchives()
	case "manager":
		a.showManager()
	case "new":
		if a.sources != nil {
			a.remember()
			a.leaveSources()
			a.startDraft(nil)
			a.loadSources()
		} else {
			here := a.v.listing() && b != nil && b.local && describeLocation(b.file).filesystem()
			a.stage(nil)
			if here && a.sources != nil {
				// A draft created in a folder keeps that destination even if
				// its first source is added from another folder.
				a.sources.draft.pinned = true
			}
		}
	case "add", "adddir":
		if p := a.pick(c.Op, ""); len(p) > 0 {
			a.stage(p)
		}
	case "removeSources":
		a.removeSources()
	case "remove":
		i := c.Index
		if a.v.Draft && i >= 0 && i < len(a.files) {
			a.pasted.remove(a.files[i])
			delete(a.sources.draft.names, a.files[i])
			a.files = append(a.files[:i], a.files[i+1:]...)
			a.loadSources()
		}
	case "chooseOutput":
		if a.v.Options != nil {
			a.chooseOutput()
			a.treeRows()
		}
	case "save":
		if a.v.HasArchive {
			a.saveArchive(c)
			return
		}
		if a.sources == nil || a.v.Options == nil {
			return
		}
		if c.Format == "" {
			c = c.withOptions(*a.v.Options)
		}
		ext := c.Format
		if !slices.Contains(createFormats, ext) {
			a.status("请选择支持的格式", true)
			return
		}
		limit, err := volumeLimit(c.Volume)
		if err != nil {
			a.status(err.Error(), true)
			return
		}
		if len(a.files) == 0 && (ext != "zip" || c.Password != "" || limit > 0 || c.Spanned) {
			a.status("空压缩包请使用无密码、不分卷的 ZIP", true)
			return
		}
		if singleFormat(ext) {
			if len(a.files) != 1 {
				a.status("单文件格式只能添加一个文件，请改用 TAR 或 ZIP", true)
				return
			}
			if fi, err := os.Stat(a.files[0]); err != nil || !fi.Mode().IsRegular() {
				a.status("请选一个普通文件，目录可使用 TAR 或 ZIP", true)
				return
			}
		}
		out, err := a.sources.draft.output(ext)
		if err != nil {
			a.status(err.Error(), true)
			return
		}
		a.v.Options.Destination = out
		a.sources.draft.result = ""
		files := a.files
		names := a.sources.draft.names
		if singleFormat(ext) && len(names) != 0 {
			a.status("单文件流无法保存自定义名称，请改用 ZIP 或 TAR", true)
			return
		}
		t := a.activeTab()
		a.run("正在保存压缩包…", func(ctx context.Context, fn progress) (func(), error) {
			if _, statErr := os.Lstat(out); statErr == nil {
				return nil, errors.New("保存位置已有同名文件，请更换文件名")
			}
			writer := packNamedVolumes
			if c.Spanned {
				writer = packNamedSpanned
			}
			var err error
			if len(files) == 0 {
				if err = ctx.Err(); err == nil {
					err = writeEmptyZip(out)
				}
			} else {
				err = writer(ctx, files, out, c.Mode, c.Password, limit, fn, names)
			}
			if err != nil {
				return nil, err
			}
			if limit > 0 && !c.Spanned {
				out = volumePath(out, 1)
			}
			ready, err := readSaved(ctx, out, c.Password)
			if err != nil {
				return nil, err
			}
			return func() {
				a.savedTab(t, ready, "", false, c.lockAfterSave)
			}, nil
		})
	case "reveal":
		if a.v.Result == "" {
			return
		}
		info, err := os.Stat(a.v.Result)
		a.showOutputs([]string{a.v.Result}, err == nil && info.IsDir())
	case "inspect":
		if a.v.Result != "" && a.v.Draft {
			a.open(a.v.Result, a.savedPassword)
		}
	case "page":
		if a.v.Screen == "list" {
			a.page = min(max(a.page+c.Index, 0), max(0, a.v.Pages-1))
			if a.v.listing() {
				a.nav.offset = a.page * pageSize
			}
			a.rows()
		}
	case "pickTemp":
		if paths := a.pick("temp", ""); len(paths) == 1 {
			a.changeTempRoot(paths[0])
		}
	case "resetTemp":
		a.changeTempRoot("")
	case "showTemp":
		dir, err := a.cfg.TempRoot.dir("")
		if err == nil {
			if dir == "" {
				dir = os.TempDir()
			}
			err = launch(dir)
		}
		if err != nil {
			a.status(err.Error(), true)
		}
	case "clean":
		a.cleanCache(c.Text)
	case "showEdits":
		dir, err := a.cfg.TempRoot.cache("edits")
		if err == nil {
			err = os.MkdirAll(dir, 0700)
		}
		if err == nil {
			err = launch(dir)
		}
		if err != nil {
			a.status(err.Error(), true)
		}
	default:
		if b == nil {
			return
		}
		switch c.Op {
		case "scroll":
			if a.v.listing() {
				if c.Request > 0 && c.Request <= 12 {
					a.tileCols = c.Request
				}
				a.nav.offset = a.windowStart(c.Index)
				a.page = a.nav.offset / pageSize
				a.renderRows(true)
			}
		case "dir", "up", "enter", "expand", "moreDirs", "collapse":
			a.navigate(c)
		case "openAsArchive":
			if b.local && len(a.selection) == 1 {
				for id := range a.selection {
					e := b.items[id]
					if !e.dir && archivePath(e.name) {
						if p := a.checkedLocal(e.name); p != "" {
							a.open(p, "")
						}
					}
				}
			}
		case "openLocalFile":
			if b.local {
				id := c.Index
				if id < 0 && len(a.selection) == 1 {
					for id = range a.selection {
					}
				}
				a.enterLocal(id)
			}
		case "chooseLocal":
			if b.local && len(a.selection) == 1 {
				for id := range a.selection {
					e := b.items[id]
					if !e.dir && (canChooseEditor(e.name) || a.b.local && localProgram(e.name)) {
						p := a.checkedLocal(e.name)
						if p == "" {
							return
						}
						if err := openAssociated(p, true, a.edit.launch, a.edit.choose); err != nil {
							a.status(err.Error(), !errors.Is(err, errOpenCanceled))
						}
					}
				}
			}
		case "pickLocation":
			if a.v.Collection && b.local && c.Index >= -1 && c.Index < len(a.v.Locations) {
				a.selectLocations(c)
			}
		case "browseOutline":
			a.navigateOutline(c)
		case "jumpPreview":
			a.jumpPreview(c.Text)
		case "previewPage":
			a.pagePreview(c.Index)
		case "peek":
			if a.v.listing() && len(a.selection) > 0 && a.cfg.HidePreview {
				a.configure("preview", 0)
			}
		case "search":
			if !a.v.listing() {
				return
			}
			if a.query != strings.TrimSpace(c.Text) {
				a.resetSelection()
				a.anchor = -1
			}
			a.query = strings.TrimSpace(c.Text)
			a.nav.resultsInPane = c.searchInPane && a.query != ""
			if c.searchInPane && a.query != "" && b.local && b.shelf == nil && describeLocation(b.file).filesystem() && len(b.tree.dirs[rootID].dirs) != 0 {
				// The background scan includes the current folder. Sorting and
				// matching the same entries here would block the input callback.
				a.page, a.nav.offset, a.nav.top = 0, 0, 0
				a.order = nil
				a.nav.matches = branch{packed: -1}
				a.v.ParentFocus = false
				a.rows()
				a.refreshPreview()
			} else {
				a.reorder()
			}
		case "sort":
			a.setSort(c.Text, c.Index == 1)
		case "focusParent", "select", "all", "none", "invert", "batch", "marquee":
			a.selectEntries(c)
		case "photo", "external", "chooseViewer":
			pos := a.pos
			if a.v.Screen != "gallery" {
				for j, id := range b.photos {
					if c.Index >= 0 && id == c.Index || c.Index < 0 && a.selection[id] {
						pos = j
						break
					}
				}
			}
			if c.Op == "photo" {
				if c.Index >= 0 && (a.v.Screen != "list" || c.Index >= len(b.items) || !b.items[c.Index].picture) {
					return
				}
				if a.v.Screen == "list" && len(b.photos) > 0 {
					a.remember()
				}
				a.show(pos)
				return
			}
			a.run("准备外部相册…", func(ctx context.Context, fn progress) (func(), error) {
				_ = jobRoot(ctx).cleanAlbums(b.outputFile(), false)
				p, err := b.album(ctx, pos, fn)
				if err != nil {
					return nil, err
				}
				return func() {
					a.v.Result = filepath.Dir(p)
					open := openImage
					if c.Op == "chooseViewer" {
						open = chooseApplication
					}
					if err := open(p); err != nil {
						a.status(err.Error(), !errors.Is(err, errOpenCanceled))
					} else {
						a.status("已交给外部看图软件，按文件名排序可连续翻页", false)
					}
				}, nil
			})
		case "step":
			if a.v.Screen == "gallery" && (c.Index == -1 && a.v.Prev || c.Index == 1 && a.v.Next) {
				a.show(a.pos + c.Index)
			}
		case "test", "extract", "quick", "smart":
			if b.kind == "folder" || b.mountOnly {
				return
			}
			out := ""
			title := "正在校验…"
			var ids map[int]bool
			if c.Op != "test" {
				title = "正在解压…"
				dest := filepath.Dir(b.outputFile())
				if c.Op == "extract" && filepath.IsAbs(c.destination) {
					dest = c.destination
				} else if c.Op == "extract" {
					p := a.pick("dest", "")
					if len(p) == 0 {
						return
					}
					dest = p[0]
				}
				out = unused(filepath.Join(dest, stem(b.file)))
				if a.v.Screen == "gallery" {
					ids = a.actionSelection()
				} else {
					ids = a.selectedIDs()
				}
				if c.Op == "smart" {
					for id := range a.selection {
						if id >= b.tree.raw {
							ids[id] = true
						}
					}
				}
			}
			a.run(title, func(ctx context.Context, fn progress) (func(), error) {
				var err error
				if c.Op == "smart" {
					out, err = b.smartUnpack(ctx, filepath.Dir(b.outputFile()), ids, fn)
				} else {
					err = b.unpack(ctx, out, ids, false, fn)
				}
				if err != nil {
					return nil, err
				}
				return func() {
					a.v.Result = out
					if out == "" {
						a.status("全部条目读取通过", false)
					} else {
						a.status("已解压到  "+out, false)
						if a.cfg.Reveal {
							info, x := os.Stat(out)
							a.showOutputs([]string{out}, x == nil && info.IsDir())
						}
					}
				}, nil
			})
		}
	}
}
