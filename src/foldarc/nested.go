package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Suspended levels retain readers and navigation, never rendered pages or
// decoded images. An archive inside an archive is always a separate session.
type archiveLevel struct {
	b                         *book
	nav                       navigator
	selection                 map[int]bool
	order                     []int
	page, pos, anchor, member int
	query, sortBy             string
	descending                bool
}

const maxNestedDepth = 16

func nestedArchive(name string) bool {
	if zipPartNumber(name) > 0 {
		return true
	}
	base, part := volumeNumber(name)
	ext := formatOf(base)
	if part != 0 {
		return ext != "" || part == 1
	}
	// Keep document packages (Word, Excel, e-books, etc.) in their editors.
	return ext != "" && (archiveKinds[ext] != "zip" || oneOf(ext, "zip zipx cbz jar war ear apk apks xapk aab ipa nupkg whl"))
}

// The input survives a wrong password, avoiding another pass over a large
// compressed parent. After success the book owns the backing store.
type archiveInput struct {
	action, inside string
	file           string
	member         int // -1 for an ordinary filesystem open
	section        *io.SectionReader
	prompted       bool
	temp           string
	bytes          int64
}

func (s *archiveInput) discard() {
	if s != nil && s.temp != "" {
		_ = os.RemoveAll(s.temp)
		s.temp = ""
	}
}

func (b *book) outputFile() string {
	if b.outerFile != "" {
		return b.outerFile
	}
	return b.file
}

// Stored ZIP members are already seekable. The parent remains open until all
// its children are closed, so even very large stored ZIPs need no extra copy.
func (b *book) storedMember(id int) *io.SectionReader {
	if b.rawZIP == nil || id >= len(b.rawZIP.File) {
		return nil
	}
	f := b.rawZIP.File[id]
	if f.Flags&1 != 0 || f.Method != zip.Store || f.CompressedSize64 != f.UncompressedSize64 {
		return nil
	}
	raw, err := f.OpenRaw()
	if err != nil {
		return nil
	}
	r, _ := raw.(*io.SectionReader)
	return r
}

func (s *archiveInput) prepare(ctx context.Context, parent *book, budget int64, notify progress) (err error) {
	e := parent.items[s.member]
	name := path.Base(e.name)
	if !validLeaf(name) {
		return errors.New("无效的内层压缩包文件名")
	}
	base, part := volumeNumber(e.name)
	names := map[int]string{s.member: name}
	if zipPartNumber(name) > 0 || strings.EqualFold(path.Ext(name), ".zip") {
		prefix := strings.TrimSuffix(e.name, path.Ext(e.name))
		for i, item := range parent.items[:parent.tree.raw] {
			if item.dir || path.Dir(item.name) != path.Dir(e.name) {
				continue
			}
			ext := path.Ext(item.name)
			if (zipPartNumber(item.name) > 0 || strings.EqualFold(ext, ".zip")) && strings.EqualFold(strings.TrimSuffix(item.name, ext), prefix) {
				names[i] = path.Base(item.name)
			}
		}
	}
	if part == 0 && len(names) == 1 && zipPartNumber(name) == 0 && archiveKinds[formatOf(name)] != "rar" {
		if section := parent.storedMember(s.member); section != nil {
			s.section = section
			s.file = name
			return nil
		}
	}
	// Only materialize the chosen member (and its own sibling volumes).
	// Never let a member path select a destination on the host.
	if part != 0 {
		for i, item := range parent.items[:parent.tree.raw] {
			if i&1023 == 0 && ctx.Err() != nil {
				return ctx.Err()
			}
			prefix, number := volumeNumber(item.name)
			if !item.dir && number != 0 && strings.EqualFold(prefix, base) && path.Dir(item.name) == path.Dir(e.name) {
				names[i] = volumePath(path.Base(base), number)
			}
		}
	}
	for i := range names {
		s.bytes += parent.items[i].size
		if s.bytes > budget {
			return errors.New("内层压缩包临时空间超过 64 GiB")
		}
	}
	s.temp, err = jobRoot(ctx).newDir("nested", "FoldArc-nested-")
	if err != nil {
		return err
	}
	s.file = filepath.Join(s.temp, name)
	m := meter{ctx: ctx, total: s.bytes, notify: notify}
	remaining := len(names)
	err = parent.each(ctx, mapIDs(names), func(i int, item entry, r io.Reader) error {
		file := filepath.Join(s.temp, names[i])
		f, x := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0400)
		if x != nil {
			return x
		}
		if x = errors.Join(m.copy(f, r, item), f.Close()); x != nil {
			return x
		}
		remaining--
		if remaining == 0 && parent.stream != nil {
			return errFrameDone
		}
		return nil
	})
	if err == errFrameDone {
		err = nil
	}
	if err == nil && remaining != 0 {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		s.discard()
	}
	return err
}

func mapIDs(names map[int]string) map[int]bool {
	ids := make(map[int]bool, len(names))
	for id := range names {
		ids[id] = true
	}
	return ids
}

func (a *app) openMember(id int) { a.openMemberAt(id, "") }
func (a *app) openMemberAt(id int, inside string) {
	b := a.b
	if b == nil || a.v.Screen != "list" || id < 0 || id >= len(b.items) || b.items[id].dir || !nestedArchive(b.items[id].name) {
		return
	}
	if len(a.parents) >= maxNestedDepth {
		a.status("嵌套过深，请先解压当前层", true)
		return
	}
	if len(a.edit.copies) > 0 {
		name := b.items[id].name
		a.review(func() {
			if a.b == b {
				a.openMemberAt(id, inside)
				return
			}
			for i, e := range a.b.items {
				if e.name == name {
					a.openMemberAt(i, inside)
					return
				}
			}
		})
		return
	}
	if !a.selection[id] || len(a.selection) != 1 {
		a.selectEntries(command{Op: "select", Index: id})
	}
	a.openInput(&archiveInput{member: id, inside: inside}, "")
}

func (a *app) askPassword(s *archiveInput, retry bool) {
	n := 1
	if s.member >= 0 {
		n = len(a.parents) + 2
	}
	title := "输入压缩包密码"
	if retry {
		title = "密码不正确，请重试"
	}
	d := decision{Title: title, Detail: fmt.Sprintf(a.translate("第 %d 层"), n) + "  ·  " + shorten(filepath.Base(s.file), 86), Note: "密码仅用于当前层，不会保存到设置。", Input: true, Secret: true, Primary: "打开"}
	if s.member >= 0 && a.b.password != "" {
		d.Secondary = "使用上层密码"
	}
	s.prompted = true
	a.pending = s
	a.ask(d, func(choice int, pw string) {
		a.pending = nil
		if choice == 0 {
			a.history.moving = nil
			a.history.launching = false
			a.recoverOpening()
			s.discard()
			a.status("已取消", false)
			return
		}
		if choice == 2 {
			pw = a.b.password
		}
		if pw == "" {
			a.askPassword(s, false)
			return
		}
		a.openInput(s, pw)
	})
}

// A failed load never navigates. With no previous document to retain, keep
// a usable list shell for retry, cancellation or an empty workbench.
func (a *app) recoverOpening() {
	if !a.v.Opening {
		return
	}
	a.history.launching = false
	if a.v.Local && a.b == nil {
		// No directory was opened. A virtual computer root is safe to show
		// and refresh, with no write target pointing at an unavailable path.
		a.b = &book{kind: "folder", local: true, file: systemRoot().address, drives: a.disk.volumes}
		a.visit++
		a.list()
		return
	}
	a.emptyWorkspace()
}

func (a *app) showOpening(file string) {
	// Set the target before the native window or HTTP session is created.
	// While switching between open archives, keep the previous list on screen.
	if a.history.moving == nil && a.v.Settings == 0 && a.b == nil && (a.v.Screen == "home" || a.v.Opening) {
		a.v = openingFrame(file)
	}
}

func openingFrame(file string) view {
	name := filepath.Base(file)
	return view{Screen: "list", Opening: true, Title: name, Address: file,
		Rows: []row{}, Crumbs: []nodeView{{ID: rootID, Name: name, Active: true}},
		Kind:       strings.ToUpper(strings.TrimPrefix(filepath.Ext(name), ".")),
		HasArchive: !picture(name)}
}

func (a *app) openInput(s *archiveInput, pw string) {
	parent := a.b
	if s.member < 0 {
		if t := a.tabAt(s.file); t != nil && t.pending != nil {
			a.resumePending(t, s.inside)
			return
		}
	}
	title := "正在读取目录…"
	budget := int64(maxExpand)
	if s.member >= 0 {
		title = "正在打开内层压缩包…"
		for _, l := range a.parents {
			budget -= l.b.tempBytes
		}
		budget -= parent.tempBytes
	}
	if s.member < 0 {
		a.showOpening(s.file)
	}
	a.run(title, func(ctx context.Context, notify progress) (func(), error) {
		if s.file == "" && s.member >= 0 {
			if err := s.prepare(ctx, parent, budget, notify); err != nil {
				return nil, err
			}
		}
		b, err := openSource(ctx, s.file, pw, s.section)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			b.Close()
			if needsPassword(err) || (s.prompted && encryptedHeaderError(err)) {
				return func() { a.askPassword(s, pw != "") }, nil
			}
			s.discard()
			return nil, err
		}
		if s.member >= 0 {
			b.nested = true
			b.outerFile = parent.outputFile()
			b.tempDir, b.tempBytes = s.temp, s.bytes
			s.temp = ""
			if b.mountOnly {
				b.Close()
				return nil, errors.New("请先解压镜像再挂载")
			}
		}
		if err = b.buildTree(ctx); err != nil || ctx.Err() != nil {
			b.Close()
			return nil, errors.Join(err, ctx.Err())
		}
		return func() {
			a.remember()
			if s.member < 0 {
				if parent == nil || !parent.local || filepath.Dir(b.file) != parent.file {
					a.disk.resetFolders()
					a.disk = diskNavigation{}
				}
				a.closeBooks()
			} else {
				a.parents = append(a.parents, archiveLevel{
					b: parent, nav: a.nav, selection: a.selection, order: a.order, anchor: a.anchor,
					page: a.page, pos: a.pos, member: s.member, query: a.query, sortBy: a.sortBy, descending: a.descending,
				})
			}
			a.initNav()
			a.b = b
			a.visit++
			a.cache = frames{}
			a.current = nil
			a.pos, a.page = 0, 0
			a.sortBy, a.descending = "", false
			a.list()
			if a.batchNote != "" {
				a.status(a.batchNote, true)
				a.batchNote = ""
			}
			if a.history.moving != nil {
				a.resumeVisit()
				return
			}
			if s.inside != "" {
				a.jumpInside(s.inside)
				return
			}
			if s.action != "" && s.action != "open" {
				a.act(command{Op: s.action, Index: -1})
			}
			if b.kind == "folder" && !b.local {
				start := 0
				for i, id := range b.photos {
					if b.items[id].name == filepath.Base(s.file) {
						start = i
						break
					}
				}
				a.show(start)
			}
		}, nil
	})
}

func (a *app) closeBooks() {
	a.leaveSources()
	a.site.close()
	a.site = nil
	a.pending.discard()
	a.pending = nil
	a.releaseReader(a.b)
	for i := len(a.parents) - 1; i >= 0; i-- {
		a.releaseReader(a.parents[i].b)
	}
	a.parents = nil
	a.b = nil
}

// A breadcrumb can unwind several levels at once. Close children before
// releasing their parents, and preserve the parent's viewport and selection.
func (a *app) returnTo(level int) {
	if level < 0 || level >= len(a.parents) {
		return
	}
	if len(a.edit.copies) > 0 {
		a.review(func() { a.returnTo(level) })
		return
	}
	a.stop()
	restore := func() {
		a.remember()
		l := a.parents[level]
		a.site.close()
		a.site = nil
		a.b.Close()
		for i := len(a.parents) - 1; i > level; i-- {
			a.parents[i].b.Close()
		}
		clear(a.parents[level:])
		a.parents = a.parents[:level]
		a.visit++
		a.b, a.nav, a.selection, a.order = l.b, l.nav, l.selection, l.order
		a.pos, a.page, a.anchor = l.pos, l.page, l.anchor
		a.query, a.sortBy, a.descending = l.query, l.sortBy, l.descending
		a.nav.reenter = l.member + 1
		a.cache = frames{}
		a.current = nil
		a.list()
		if a.history.moving != nil {
			a.resumeVisit()
		}
	}
	if a.worker.TryLock() {
		defer a.worker.Unlock()
		restore()
	} else {
		a.run("正在返回外层压缩包…", func(ctx context.Context, _ progress) (func(), error) { return restore, ctx.Err() })
	}
}
