package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type shelfListing struct {
	store          shelfStore
	records        map[string]*shelfRecord
	unresolved     map[string]bool
	search, labels map[string]string
	usage          string
	days, kind     int
	visible        branch
}

var shelfTypes = []string{"全部", "文本", "图片", "文件", "对象"}

func fileKind(name string) string {
	if picture(name) {
		return "图片"
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt", ".md", ".csv", ".log", ".json", ".yaml", ".xml", ".html", ".htm", ".rtf":
		return "文本"
	}
	return "文件"
}
func (s shelfStore) load(ctx context.Context, b *book) error {
	list, e := s.index()
	if e != nil {
		return e
	}
	l := &shelfListing{store: s, unresolved: map[string]bool{}, records: map[string]*shelfRecord{}, search: map[string]string{}, labels: map[string]string{}}
	var used int64
	for _, r := range list {
		l.records[r.Name] = r
		used += r.Bytes
	}
	l.usage = fmt.Sprintf("%s / %d MiB  ·  保留 %d 天", size(used), s.policy.MiB, s.policy.Days)
	entries := b.items[:0]
	for _, e := range b.items {
		if r := l.records[e.name]; r != nil && r.Ref == nil {
			entries = append(entries, e)
		}
	}
	entries, e = l.project(ctx, list, entries)
	if e != nil {
		return e
	}
	b.items = nil
	b.photos = nil
	b.total = 0
	for _, item := range entries {
		if e = ctx.Err(); e != nil {
			return e
		}
		r := l.records[item.name]
		if r == nil {
			continue
		}
		item.mod = r.Created
		// Bounded in-memory excerpt, never a second persistent copy of clipboard text.
		extra := r.Created.Local().Format("2006-01-02 15:04:05") + " " + r.Kind + " " + strings.Join(r.Formats, " ")
		label := ""
		if s.id == clipID && len(r.Formats) > 0 && r.Kind == "对象" {
			label = r.Formats[0]
		}
		if r.Ref == nil && !item.dir && (r.Kind == "文本" || filepath.Ext(item.name) == ".txt") {
			if f, err := os.Open(filepath.Join(s.files, item.name)); err == nil {
				chunk, _ := io.ReadAll(io.LimitReader(f, 8192))
				f.Close()
				excerpt := strings.ToValidUTF8(string(chunk), "")
				extra += " " + excerpt
				if s.id == clipID {
					summary := strings.Join(strings.Fields(strings.ReplaceAll(excerpt, "\x00", " ")), " ")
					if r.Kind == "文件" {
						first, _, more := strings.Cut(excerpt, "\r\n")
						summary = filepath.Base(first)
						if more {
							summary += " …"
						}
					}
					if runes := []rune(summary); len(runes) > 80 {
						summary = string(runes[:80]) + "…"
					}
					if summary != "" {
						if label != "" {
							label += " · "
						}
						label += summary
					}
				}
			}
		}
		if r.Kind == "文本" && label != "" && !r.Named {
			l.labels[item.name] = label
		} else if label != "" && !r.Named {
			l.labels[item.name] = r.Created.Local().Format("01-02 15:04") + "   " + label
		}
		l.search[item.name] = extra
		if e = b.add(item); e != nil {
			return e
		}
	}
	b.shelf = l
	b.flat = false // records overlay disk leaves with virtual references and sizes
	b.sortPhotos()
	return nil
}
func (l *shelfListing) filter(b *book, ids []int, q string) []int {
	var out []int
	l.visible = branch{packed: -1}
	query := compileSearch(q)
	now := time.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, 1-l.days)
	for _, id := range ids {
		e := b.items[id]
		r := l.records[e.name]
		if r == nil || l.kind > 0 && r.Kind != shelfTypes[l.kind] || l.days > 0 && r.Created.Before(start) {
			continue
		}
		if query.matchesEntry(e.name, "", l.search[e.name], e.dir, e.size, r.Created) {
			out = append(out, id)
			if e.dir {
				l.visible.folders++
			} else {
				l.visible.files++
			}
			l.visible.bytes += max(0, e.size)
		}
	}
	return out
}

func (a *app) shelfAction(c command) bool {
	switch c.Op {
	case "pluginPreview":
		a.previewPluginAction(c.Index, c.Text)
	case "pluginDetail":
		if c.Index == 0 && a.v.Settings == 6 {
			a.pluginDetail = 0
			a.pluginPanel()
			return true
		}
		if a.v.Settings == 6 && (c.Index == clipID || c.Index == stationID) && a.v.Plugins != nil && a.cfg.plugin(c.Index).State != removed {
			if a.pluginDetail == c.Index {
				a.pluginDetail = 0
			} else {
				a.pluginDetail = c.Index
			}
			a.pluginPanel()
		}
	case "addPlugin":
		if a.v.Settings == 6 {
			if c.Text != "" {
				a.installPlugin([]byte(c.Text))
			} else if files := a.pick("plugin", ""); len(files) > 0 {
				a.installPluginFile(files)
			}
		}
	case "shelfSettings":
		if a.v.Settings == 0 {
			a.remember()
		}
		a.v.Settings = 6
		a.historyFlags()
		a.pluginPanel()
	case "storage":
		if a.v.Settings == 6 && c.Index >= stationAuto && c.Index <= stationLink {
			a.pluginSettings(stationID, "storage", c.Index)
		}
	case "plugin", "pluginDays", "pluginQuota":
		if a.v.Settings != 6 {
			return true
		}
		op := c.Text
		val := 0
		if c.Op != "plugin" {
			val, _ = strconv.Atoi(c.Text)
			if val <= 0 {
				return true
			}
			op = "days"
			if c.Op == "pluginQuota" {
				op = "quota"
			}
		}
		a.pluginSettings(c.Index, op, val)
	case "shelfOpen":
		a.openShelf(c.Index)
	case "shelfHome":
		id := a.menuTab
		if c.Index > shelfBase {
			id = c.Index
		}
		a.openShelf(id - shelfBase)
	case "shelfScan":
		a.pluginPanel()
	case "shelfFolder":
		if a.v.Settings != 6 || a.pluginDetail != c.Index || a.cfg.plugin(c.Index).State == removed {
			return true
		}
		s, e := a.cfg.store(c.Index)
		if e == nil {
			// Opening an existing data directory is a user action. It must
			// not create storage for an inactive plugin.
			if info, err := os.Lstat(s.files); err != nil {
				e = err
			} else if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				e = errBadPlugin
			} else {
				e = launch(s.files)
			}
		}
		if e != nil {
			a.status(e.Error(), true)
		}
	case "shelfClear":
		if a.v.Settings == 6 && a.cfg.plugin(c.Index).State != removed {
			a.confirmPrune(c.Index, nil)
		}
	case "shelfDelete":
		if a.v.ShelfTop && a.mountedShelf(a.v.Shelf) && len(a.selection) > 0 {
			selected := map[string]bool{}
			for id := range a.selection {
				selected[a.b.items[id].name] = true
			}
			a.confirmPrune(a.v.Shelf, selected)
		}
	case "shelfKind", "shelfDays":
		if !a.v.ShelfTop || a.b == nil || a.b.shelf == nil {
			return true
		}
		l := a.b.shelf
		if c.Op == "shelfKind" && c.Index >= 0 && c.Index < len(shelfTypes) {
			l.kind = c.Index
		}
		if c.Op == "shelfDays" && (c.Index == 0 || c.Index == 1 || c.Index == 7) {
			l.days = c.Index
		}
		a.resetSelection()
		a.anchor = -1
		a.reorder()
	case "shelfAdd":
		if a.cfg.permitsShelf(a.v.Shelf, "files.import") {
			a.requestAdd()
		}
	case "rootStation", "rootHistory":
		id := c.Index
		if id <= 0 {
			id = a.menuTab
		}
		target := stationID
		if c.Op == "rootHistory" {
			target = clipID
		}
		a.archiveToShelf(id, target)
	case "dropRoot":
		a.archiveToShelf(c.Index, a.visibleShelfTarget(c.End))
	case "sendStation":
		if a.b == nil || !a.canReceive(stationID) || a.v.Shelf >= stationID {
			return true
		}
		if len(a.selection) == 0 {
			if a.canSendArchive() {
				a.archiveToShelf(a.activeTab().id, stationID)
			}
			return true
		}
		if !a.v.Local {
			if a.v.HasArchive || a.v.Draft {
				a.depositSelection()
			}
			return true
		}
		var paths []string
		for _, i := range a.order {
			if a.selection[i] {
				paths = append(paths, filepath.Join(a.b.file, a.b.items[i].name))
			}
		}
		a.receiveShelf(stationID, paths)
	case "shelfPaste":
		target := a.v.Shelf
		if a.mountedShelf(target) && a.cfg.permitsShelf(target, "paste.user") {
			device := a.device
			a.run("正在读取剪切板…", func(ctx context.Context, _ progress) (func(), error) {
				paths, items, e := device.Capture(false, true)
				if e != nil {
					return nil, e
				}
				return func() {
					if a.mountedShelf(target) && a.cfg.permitsShelf(target, "paste.user") {
						a.deposit(paths, items)
					}
				}, nil
			})
		}
	case "shelfRestore":
		if a.v.ShelfTop && len(a.selection) == 1 && a.mountedShelf(clipID) && a.cfg.permitsShelf(clipID, "clipboard.restore") {
			a.restoreClip()
		}
	case "newFolder", "newFile", "newEmptyZip", "pinFolder", "cutFiles":
		if a.v.Shelf == 0 {
			return false
		}
		a.status("请在中转站使用添加或粘贴", false)
	default:
		return false
	}
	return true
}
func (a *app) mountedShelf(id int) bool {
	return a.v.Shelf == id && a.cfg.enabled(id) && a.b != nil && a.b.shelf != nil && a.b.shelf.store.id == id
}
func (a *app) manualFiles(paths []string) {
	a.receiveShelf(a.v.Shelf, paths)
}
func (a *app) depositSelection() {
	a.sendSelectionTo(stationID)
}
func (a *app) sendSelectionTo(target int) {
	if !a.canReceive(target) || target == clipID || a.b == nil || a.v.Collection || a.v.Shelf == target || len(a.selection) == 0 {
		return
	}
	snapshot := &app{b: a.b, sources: a.sources, selection: maps.Clone(a.selection)}
	a.importShelf(target, nil, nil, snapshot)
}
func (a *app) deposit(paths []string, items []capture) {
	target := stationID
	if a.v.Shelf >= stationID {
		target = a.v.Shelf
	}
	a.importShelf(target, paths, items, nil)
}
func (a *app) importShelf(target int, paths []string, items []capture, selection *app) {
	if !a.cfg.permitsShelf(target, "files.import") {
		return
	}
	s, e := a.cfg.store(target)
	if e != nil {
		a.status(e.Error(), true)
		return
	}
	keep := a.protectedPaths(true)
	var clips *shelfListing
	if a.v.Shelf == clipID {
		if !a.mountedShelf(clipID) {
			return
		}
		clips = a.b.shelf
	}
	volatile := selection != nil && !selection.b.local
	temporary := a.shelfInputCheck(true)
	a.run("正在放入文件中转站…", func(ctx context.Context, notify progress) (func(), error) {
		if selection != nil {
			if !selection.b.local && selection.sources == nil {
				var bytes int64
				for id := range selection.selectedIDs() {
					if f := selection.b.items[id]; !f.dir {
						if f.size < 0 || f.size > s.limit()-bytes {
							return nil, errShelfFull
						}
						bytes += f.size
					}
				}
			}
			batch, err := selection.prepareTransfer(ctx, notify)
			if err != nil {
				return nil, err
			}
			if batch.dir != "" {
				defer os.RemoveAll(batch.dir)
			}
			paths = batch.paths
			volatile = volatile || batch.dir != "" || clips != nil
		}
		var buffered int64
		for _, src := range paths {
			if clips != nil && fileKey(filepath.Dir(src)) == fileKey(clips.store.files) {
				if rec := clips.records[filepath.Base(src)]; rec != nil && rec.Kind != "文件" {
					buffered += rec.Bytes
					if buffered > maxClipboardBytes {
						return nil, errors.New("请分批放入剪切板记录，单次上限 96 MiB")
					}
					in, err := clips.store.readCapture(rec)
					if err != nil {
						return nil, err
					}
					items = append(items, in)
					continue
				}
			}
			volatile = volatile || temporary(src)
			st, err := os.Lstat(src)
			if err != nil {
				return nil, err
			}
			if st.Mode()&os.ModeSymlink != 0 {
				return nil, errors.New("不能放入符号链接")
			}
			kind := fileKind(src)
			if st.IsDir() {
				kind = "文件"
			}
			items = append(items, capture{Name: filepath.Base(src), Kind: kind, File: src})
		}
		name, err := s.insertBatch(ctx, items, keep, volatile)
		if err != nil {
			return nil, err
		}
		return func() { a.shelfInserted(s, name, len(items)) }, nil
	})
}
func (a *app) confirmPrune(id int, selected map[string]bool) {
	s, e := a.cfg.store(id)
	if e != nil {
		a.status(e.Error(), true)
		return
	}
	title := "清空" + a.cfg.provider(id).Name + "？"
	if selected != nil {
		title = fmt.Sprintf("移除选中的 %d 项？", len(selected))
	}
	keep := a.protectedPaths(false)
	a.ask(decision{settingsTab: a.v.Settings, Title: title, Detail: "仅删除叠卷保存的副本和记录。此操作无法撤销。", Note: "正在使用的项目将保留。", Primary: "确认删除"}, func(_ int, _ string) {
		a.run("正在清理…", func(ctx context.Context, _ progress) (func(), error) {
			err := s.prune(keep, selected, selected == nil)
			return func() {
				if a.v.Shelf == id && a.v.ShelfTop {
					a.explore(s.files, "", "refresh")
				}
				if selected == nil {
					a.v.Settings = 6
					a.pluginPanel()
				}
				if err != nil {
					a.status(err.Error(), true)
				} else if !a.v.Busy {
					a.cleanupComplete()
				}
			}, nil
		})
	})
}
func (a *app) restoreClip() {
	l := a.b.shelf
	var r *shelfRecord
	for id := range a.selection {
		r = l.records[a.b.items[id].name]
	}
	if r == nil || r.Key == "" {
		return
	}
	a.run("正在读取剪切板记录…", func(ctx context.Context, _ progress) (func(), error) {
		in, err := l.store.readCapture(r)
		if err != nil {
			return nil, err
		}
		return func() {
			defer func() {
				if recover() != nil {
					a.pausePlugin(clipID)
				}
			}()
			if !a.mountedShelf(l.store.id) || !a.cfg.permitsShelf(l.store.id, "clipboard.restore") {
				return
			}
			if e := a.device.Restore(in); e != nil {
				a.status(e.Error(), true)
			} else {
				a.status("已还原到系统剪切板", false)
			}
			if a.cfg.enabled(clipID) {
				a.plugins.sequence = a.device.Sequence()
			}
		}, nil
	})
}
func (s shelfStore) readCapture(r *shelfRecord) (capture, error) {
	in := capture{Kind: r.Kind, Name: r.Name}
	if !validLeaf(r.Name) {
		return in, errors.New("记录名无效")
	}
	root, e := os.OpenRoot(s.base)
	if e != nil {
		return in, e
	}
	defer root.Close()
	remaining := int64(maxClipboardBytes)
	read := func(p string) ([]byte, error) {
		f, e := root.Open(p)
		if e != nil {
			return nil, e
		}
		defer f.Close()
		st, e := f.Stat()
		if e != nil || !st.Mode().IsRegular() || st.Size() > remaining {
			return nil, errShelfFull
		}
		data, e := io.ReadAll(io.LimitReader(f, remaining+1))
		remaining -= int64(len(data))
		if remaining < 0 {
			return nil, errShelfFull
		}
		return data, e
	}
	in.Data, e = read(filepath.Join("files", r.Name))
	if e != nil {
		return in, e
	}
	for i, name := range r.Formats {
		data, e := read(filepath.Join("records", receipt(r.Name), fmt.Sprintf("format-%02d", i)))
		if e != nil {
			return in, e
		}
		in.Extra = append(in.Extra, rawFormat{Name: name, Data: data})
	}
	if captureKey(in) != r.Key {
		return in, errors.New("快照已被修改，无法还原原始格式")
	}
	return in, nil
}
