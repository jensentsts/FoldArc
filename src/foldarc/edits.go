package main

import (
	"archive/zip"
	"context"
	"crypto/sha3"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

type decision struct {
	ID                                                   int
	Title, Detail, Note, Primary, Secondary, Other, Name string
	Input, Secret                                        bool
}
type editSession struct {
	serial  int
	respond func(int, string)
	copies  map[int]addition
	exit    bool
	// Test harnesses can replace the system launcher without starting an editor.
	launch, choose func(string) error
}

func (a *app) ask(d decision, fn func(int, string)) {
	if !a.v.Busy && (a.v.Failed || strings.HasPrefix(a.v.Status, "正在")) {
		a.status("就绪", false)
	}
	a.edit.serial++
	d.ID = a.edit.serial
	a.v.Dialog = &d
	a.edit.respond = fn
	a.revision++
}
func (a *app) answer(c command) {
	d := a.v.Dialog
	if d == nil || c.Request != d.ID || a.v.Busy {
		return
	}
	if c.Index < 0 || c.Index > 3 || c.Index == 1 && d.Primary == "" || c.Index == 2 && d.Secondary == "" || c.Index == 3 && d.Other == "" {
		return
	}
	fn := a.edit.respond
	a.v.Dialog = nil
	a.edit.respond = nil
	a.revision++
	if (c.Index != 0 || d.Secret) && fn != nil {
		fn(c.Index, c.Text)
	}
}
func (a *app) saveOptions(d decision, c changes, done func()) {
	ext := a.b.kind
	if a.b.nested {
		d.Note = "内层修改仅另存副本，外层压缩包保持不变。"
	}
	if a.b.formatForUpdate() == "" {
		ext = "zip"
		d.Primary = ""
		d.Secondary = "另存为 ZIP"
		d.Note = joinNote(d.Note, "原包保持不变，新 ZIP 不加密。")
	} else {
		d.Secondary = "另存副本"
	}
	a.ask(d, func(choice int, _ string) {
		if choice == 3 {
			a.keepCopies(done)
			return
		}
		dest := a.b.file
		if choice == 2 {
			paths := a.pick("save", stem(dest)+" (2)."+ext)
			if len(paths) != 1 {
				return
			}
			dest = paths[0]
			if formatOf(dest) != ext {
				dest += "." + ext
			}
			if strings.EqualFold(filepath.Clean(dest), filepath.Clean(a.b.file)) {
				a.status("另存副本需要使用新文件名", true)
				return
			}
		}
		a.applyChanges(c, dest, done)
	})
}
func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "  " + b
}
func (a *app) applyChanges(c changes, dest string, done func()) {
	original := a.b
	current := "."
	if a.nav.dir >= 0 {
		current = path.Clean(original.items[a.nav.dir].name)
	}
	a.run("正在保存压缩包…", func(ctx context.Context, notify progress) (func(), error) {
		ready, err := c.commit(ctx, original, dest, notify)
		if err != nil {
			return nil, err
		}
		return func() {
			a.closeBooks()
			a.visit++
			a.b = ready
			a.cache = frames{}
			a.current = nil
			a.pos = 0
			a.page = 0
			a.initNav()
			for id := range ready.tree.dirs {
				if id >= 0 && path.Clean(ready.items[id].name) == current {
					a.nav.dir = id
					for p := id; p >= 0; p = ready.tree.parents[p] {
						a.nav.expanded[p] = true
					}
					break
				}
			}
			a.list()
			a.status("已保存压缩包", false)
			if len(a.edit.copies) > 0 {
				// An editor can replace a file again while the archive is being saved.
				// Never delete a more recent copy or a document still held by its editor.
				a.retireCopies(c.add)
			}
			if done != nil {
				done()
			}
		}, nil
	})
}

func (a *app) addToBook(files []string) {
	if len(files) == 0 || a.b == nil || a.v.Screen != "list" || !a.v.HasArchive || a.v.Busy || a.v.Dialog != nil {
		return
	}
	if len(a.edit.copies) > 0 {
		a.review(nil)
		return
	}
	b, dir := a.b, a.nav.dir
	a.run("正在检查添加内容…", func(ctx context.Context, _ progress) (func(), error) {
		c, err := b.addPlan(ctx, dir, files)
		if err != nil {
			return nil, err
		}
		return func() {
			loc := "/"
			if dir >= 0 {
				loc = path.Clean(b.items[dir].name) + "/"
			}
			d := decision{Title: "添加到压缩包", Detail: fmt.Sprintf("%d 项  →  %s", len(c.add), loc), Note: c.add[0].name, Primary: "确认添加"}
			if len(c.conflicts) > 0 {
				d.Title = "替换同名文件？"
				d.Primary = "添加并替换"
				d.Note = fmt.Sprintf("%d 个同名文件将被替换", len(c.conflicts)) + "  ·  " + strings.Join(c.conflicts[:min(3, len(c.conflicts))], "、")
			}
			a.saveOptions(d, c, nil)
		}, nil
	})
}

func (a *app) editAction(c command) {
	if c.Op == "review" {
		a.review(nil)
		return
	}
	if a.v.Screen != "list" || !a.v.HasArchive || a.b == nil {
		return
	}
	if c.Op == "editFile" || c.Op == "chooseEditor" {
		a.openEditor(c.Op == "chooseEditor")
		return
	}
	if len(a.edit.copies) > 0 {
		a.review(nil)
		return
	}
	if c.Op == "insert" || c.Op == "insertDir" {
		kind := "add"
		if c.Op == "insertDir" {
			kind = "adddir"
		}
		a.addToBook(a.pick(kind, ""))
		return
	}
	if len(a.selection) == 0 {
		a.status("请先选择文件或目录", true)
		return
	}
	var id int
	for id = range a.selection {
		break
	}
	e := a.b.items[id]
	if c.Op == "delete" {
		ids := a.b.rawIDs(a.selection)
		title := fmt.Sprintf("删除所选的 %d 项？", len(a.selection))
		detail := e.name
		if len(a.selection) > 1 {
			detail = fmt.Sprintf("含子目录共 %d 项", len(ids))
		} else if e.dir {
			detail = joinNote(detail, fmt.Sprintf("含子目录共 %d 项", len(ids)))
		}
		a.saveOptions(decision{Title: title, Detail: detail, Note: "写回原包后无法撤销。", Primary: "确认删除"}, changes{drop: ids}, nil)
		return
	}
	if len(a.selection) != 1 {
		a.status("请只选择一项", true)
		return
	}
	switch c.Op {
	case "rename":
		a.ask(decision{Title: "重命名", Detail: e.name, Input: true, Name: path.Base(e.name), Primary: "下一步"}, func(_ int, name string) {
			plan, err := a.b.renamePlan(id, name)
			if err != nil {
				a.status(err.Error(), true)
				return
			}
			a.saveOptions(decision{Title: "确认重命名？", Detail: path.Base(e.name) + "  →  " + name, Primary: "确认重命名"}, plan, nil)
		})
	case "replace":
		if e.dir {
			return
		}
		p := a.pick("replace", "")
		if len(p) != 1 {
			return
		}
		fi, err := os.Lstat(p[0])
		if err != nil || !fi.Mode().IsRegular() || os.SameFile(fi, a.b.snapshot) {
			a.status("请选择其他普通文件", true)
			return
		}
		n, err := canonicalName(e.name)
		if err != nil {
			a.status(err.Error(), true)
			return
		}
		a.saveOptions(decision{Title: "替换文件内容？", Detail: filepath.Base(p[0]) + "  →  " + e.name, Note: size(e.size) + "  →  " + size(fi.Size()), Primary: "确认替换"},
			changes{drop: map[int]bool{id: true}, add: []addition{{name: n, file: p[0], info: fi}}}, nil)
	}
}

const editorLimit = 512 << 20

func (b *book) workingCopy(ctx context.Context, id int, notify progress) (addition, error) {
	return b.copyForOpen(ctx, id, notify, false)
}
func (b *book) recoverableVideo(id int) bool {
	return b.rawZIP != nil && !b.encrypted && strings.HasPrefix(mediaTypes[strings.TrimPrefix(strings.ToLower(path.Ext(b.items[id].name)), ".")], "video/")
}

func (b *book) copyForOpen(ctx context.Context, id int, notify progress, allowBadCRC bool) (addition, error) {
	var item addition
	e := b.items[id]
	name, err := canonicalName(e.name)
	if err != nil || !canChooseEditor(name) || e.dir {
		return item, errors.New("此类型请先解压后打开")
	}
	if e.size > editorLimit {
		return item, errors.New("外部编辑文件上限为 512 MiB")
	}
	root, err := jobRoot(ctx).cache("edits")
	if err != nil {
		return item, err
	}

	if err = os.MkdirAll(root, 0700); err != nil {
		return item, err
	}
	dir, err := os.MkdirTemp(root, "edit-")
	if err != nil {
		return item, err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(dir)
		}
	}()
	file := filepath.Join(dir, path.Base(name))
	w, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return item, err
	}
	h := sha3.New256()
	m := meter{ctx: ctx, total: e.size, notify: notify}
	err = b.each(ctx, map[int]bool{id: true}, func(_ int, e entry, r io.Reader) error {
		err := m.copy(io.MultiWriter(h, w), r, e)
		// Only an explicitly confirmed, complete video copy may be handed to the player.
		if err == zip.ErrChecksum && allowBadCRC && b.recoverableVideo(id) && m.done == e.size {
			return ctx.Err()
		}
		return err
	})
	err = errors.Join(err, w.Close())
	if err != nil {
		return item, err
	}
	fi, err := os.Lstat(file)
	if err != nil {
		return item, err
	}
	if fi.Size() != e.size {
		return item, io.ErrUnexpectedEOF
	}
	complete = true
	return addition{name: name, file: file, info: fi, digest: h.Sum(nil)}, nil
}
func (a *app) openEditor(choose bool) {
	if len(a.selection) != 1 {
		a.status("请只选择一项", true)
		return
	}
	var id int
	for id = range a.selection {
		break
	}
	if !choose && webDocument(a.b.items[id].name) {
		a.openWeb(id)
		return
	}
	show := func(item addition, fresh bool) {
		err := openAssociated(item.file, choose, a.edit.launch, a.edit.choose)
		if err != nil {
			// A cancelled chooser must not create a pending edit or discard
			// changes from a previously opened document.
			if fresh {
				fi, statErr := os.Lstat(item.file)
				if statErr == nil && sameVersion(fi, item.info) && !heldByEditor(item.file) && os.Remove(item.file) == nil {
					_ = os.Remove(filepath.Dir(item.file))
					delete(a.edit.copies, id)
				}
			}
			a.status(err.Error(), !errors.Is(err, errOpenCanceled))
			return
		}
		a.v.Result = filepath.Dir(item.file)
		a.status("外部编辑中，保存并关闭文档后点击「检查修改」", false)
	}
	if item, ok := a.edit.copies[id]; ok {
		if f, err := os.Lstat(item.file); err != nil || !f.Mode().IsRegular() {
			a.status("编辑副本不可用，请检查修改", true)
			return
		}
		show(item, false)
		return
	}
	b := a.b
	if !canChooseEditor(b.items[id].name) || b.items[id].dir {
		a.status("此类型请先解压后打开", true)
		return
	}
	var open func(bool)
	open = func(recoverVideo bool) {
		a.run("正在准备临时副本…", func(ctx context.Context, notify progress) (func(), error) {
			item, err := b.copyForOpen(ctx, id, notify, recoverVideo)
			if errors.Is(err, zip.ErrChecksum) && !recoverVideo && !choose && b.recoverableVideo(id) {
				return func() {
					a.ask(decision{Title: "视频校验失败", Detail: b.items[id].name, Note: "视频可能损坏或被改动。仅在信任来源时尝试播放临时副本，原压缩包保持不变。", Primary: "仍用默认播放器打开"}, func(_ int, _ string) { open(true) })
				}, nil
			}
			if err != nil {
				return nil, err
			}
			return func() {
				if recoverVideo {
					if err := openAssociated(item.file, false, a.edit.launch, a.edit.choose); err != nil {
						_ = os.Remove(item.file)
						_ = os.Remove(filepath.Dir(item.file))
						a.status(err.Error(), true)
					} else {
						a.status("已交给默认播放器，视频校验失败，部分内容可能无法播放", false)
					}
					return
				}
				if a.edit.copies == nil {
					a.edit.copies = map[int]addition{}
				}
				a.edit.copies[id] = item
				show(item, true)
			}, nil
		})
	}
	if b.encrypted {
		a.ask(decision{Title: "打开明文副本？", Detail: b.items[id].name, Note: "编辑副本会以明文存入临时目录。", Primary: "打开副本"}, func(_ int, _ string) { open(false) })
	} else {
		open(false)
	}
}

func (in addition) inspect(ctx context.Context) (addition, error) {
	fi, err := os.Lstat(in.file)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > editorLimit {
		return in, errors.New("编辑副本丢失、过大或不可读")
	}
	if heldByEditor(in.file) {
		return in, errors.New("文件仍被占用")
	}
	// Office often uses a separate owner file and allows shared reads.
	entries, err := os.ReadDir(filepath.Dir(in.file))
	if err != nil {
		return in, err
	}
	for _, f := range entries {
		if (strings.HasPrefix(f.Name(), "~$") || strings.HasPrefix(f.Name(), ".~lock.")) && f.Name() != fi.Name() {
			return in, errors.New("文档仍在编辑")
		}
	}
	f, err := os.Open(in.file)
	if err != nil {
		return in, err
	}
	defer f.Close()
	h := sha3.New256()
	n, err := io.Copy(h, io.LimitReader(cancelReader{ctx, f}, editorLimit+1))
	if err != nil {
		return in, err
	}
	current, err := os.Lstat(in.file)
	if err != nil || !sameVersion(fi, current) || n != fi.Size() {
		return in, errors.New("文件仍在修改，请保存后重试")
	}
	in.info = fi
	in.digest = h.Sum(nil)
	return in, nil
}
func (in addition) matches(ctx context.Context) bool {
	check, err := in.inspect(ctx)
	return err == nil && slices.Equal(check.digest, in.digest)
}
func (a *app) keepCopies(done func()) {
	for _, item := range a.edit.copies {
		a.v.Result = filepath.Dir(filepath.Dir(item.file))
		break
	}
	a.edit.copies = nil
	a.status("编辑副本已保留", false)
	if done != nil {
		done()
	}
}
func (a *app) retireCopies(saved []addition) {
	for _, in := range a.edit.copies {
		for _, updated := range saved {
			if in.file == updated.file {
				in = updated
				break
			}
		}
		if in.matches(context.Background()) {
			// Only remove the file we created. Never remove Save As documents.
			_ = os.Remove(in.file)
			_ = os.Remove(filepath.Dir(in.file))
		} else {
			a.v.Result = filepath.Dir(in.file)
			a.status("编辑副本已保留", false)
		}
	}
	a.edit.copies = nil
}
func (a *app) review(done func()) {
	if len(a.edit.copies) == 0 {
		if done != nil {
			done()
		}
		return
	}
	if a.v.Busy || a.v.Dialog != nil {
		return
	}
	items := a.edit.copies
	a.run("正在检查外部修改…", func(ctx context.Context, _ progress) (func(), error) {
		c := changes{drop: map[int]bool{}}
		var blocked, modified, all []string
		var root string
		for id, item := range items {
			root = filepath.Dir(filepath.Dir(item.file))
			all = append(all, item.name)
			now, err := item.inspect(ctx)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err != nil {
				blocked = append(blocked, item.name+" · "+err.Error())
				continue
			}
			if !slices.Equal(now.digest, item.digest) {
				c.drop[id] = true
				c.add = append(c.add, now)
				modified = append(modified, item.name)
			}
		}
		list := func(names []string) string {
			text := strings.Join(names[:min(3, len(names))], "、")
			if len(names) > 3 {
				text += " …"
			}
			return text
		}
		return func() {
			a.v.Result = root
			d := decision{Title: "外部文件已关闭？", Detail: list(all), Note: "尚未发现内容改动。请先保存并关闭外部程序，再清理副本。", Primary: "已关闭，清理副本", Other: "保留副本"}
			switch {
			case len(blocked) > 0:
				d.Title = "文件被占用或无法检查"
				d.Detail = list(blocked)
				d.Note = "请保存并关闭外部程序后重试。保留副本不会写回压缩包。"
				d.Primary = "重新检查"
				if len(modified) > 0 {
					d.Detail += "  ·  " + fmt.Sprintf("另有 %d 项已修改", len(modified))
				}
			case len(modified) > 0:
				d.Title = fmt.Sprintf("检测到 %d 个文件已修改", len(modified))
				d.Detail = list(modified)
				d.Note = "请确认已关闭所有外部文档。保留副本不会写回压缩包。"
				d.Primary = "写回原包"
				a.saveOptions(d, c, done)
				return
			}
			a.ask(d, func(n int, _ string) {
				if n == 3 {
					a.keepCopies(done)
					return
				}
				if len(blocked) > 0 {
					a.review(done)
					return
				}
				for _, item := range items {
					if !item.matches(context.Background()) {
						a.review(done)
						return
					}
				}
				a.retireCopies(nil)
				a.v.Result = ""
				a.status("已清理编辑副本", false)
				if done != nil {
					done()
				}
			})
		}, nil
	})
}
