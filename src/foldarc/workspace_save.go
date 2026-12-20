package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
)

// Both the save button and Ctrl+S use this same snapshot of the form.
func (o creationOptions) saveCommand(password string) command {
	c := command{Op: "save", Format: createFormats[o.Format]}
	level := o.StreamLevel
	if o.Format == 0 || o.Format == 4 {
		level = o.Level
		c.Password = password
	}
	c.Mode = []string{"normal", "fast", "max", "store"}[max(0, min(level, 3))]
	if c.Format == "rar" && o.RarMode == 1 {
		c.Mode = "rar-compress"
	}
	if o.Volume == 6 {
		c.Volume = o.VolumeSize + "M"
	} else if o.Volume > 0 && o.Volume < 6 {
		c.Volume = []string{"", "10M", "100M", "500M", "1G", "4095M"}[o.Volume]
	}
	c.Spanned = o.Format == 0 && o.Volume > 0 && o.ZipStyle == 1
	return c
}
func (c command) withOptions(o creationOptions) command {
	save := o.saveCommand(c.Password)
	save.lockAfterSave = c.lockAfterSave
	return save
}
func (a *app) saveArchive(c command) {
	t := a.activeTab()
	if t == nil || a.v.Options == nil || t.locked || !a.v.listing() {
		return
	}
	if len(a.edit.copies) > 0 {
		a.review(func() { a.saveArchive(c) })
		return
	}
	if c.Format == "" {
		c = c.withOptions(t.form.options)
	}
	if !slices.Contains(createFormats, c.Format) {
		a.status("请选择支持的格式", true)
		return
	}
	limit, err := volumeLimit(c.Volume)
	if err != nil {
		a.status(err.Error(), true)
		return
	}
	dest, err := t.form.output(c.Format)
	if err != nil {
		a.status(err.Error(), true)
		return
	}
	original := a.b
	if t.base != nil {
		original = t.base
	}
	replace := fileKey(dest) == fileKey(original.file)
	if replace {
		dest = original.file
	}
	if replace && (original.formatForUpdate() == "" || c.Format != original.kind || limit > 0) {
		a.status("当前格式或分卷方式需要另存为，请选择新的保存路径", true)
		return
	}
	if other := a.tabAt(dest); other != nil && other != t {
		a.status("目标已在另一标签中打开", true)
		return
	}
	if replace && !t.unsaved() && c.Password == "" {
		a.status("没有未保存的更改", false)
		return
	}
	t.form.options.Destination = dest
	save := func() {
		a.writeArchive(t, original, dest, c, limit, replace)
	}
	if replace && !t.confirmed {
		note := "本次解锁期间，之后按 Ctrl+S 将直接保存。"
		if c.lockAfterSave {
			note = "保存成功后将切换为只读。"
		}
		a.ask(decision{Title: "保存到原压缩包？", Detail: dest, Note: note, Primary: "确认覆盖", Secondary: "另存为…"}, func(n int, _ string) {
			if n == 2 {
				a.chooseOutput()
				if fileKey(t.form.options.Destination) != fileKey(dest) {
					a.saveArchive(c)
				}
				return
			}
			save()
		})
		return
	}
	if original.encrypted && c.Password == "" {
		a.ask(decision{Title: "另存为未加密副本？", Detail: dest, Note: "原包已加密，新副本未设置密码。", Primary: "另存未加密副本"}, func(_ int, _ string) { save() })
		return
	}
	save()
}
func (a *app) writeArchive(t *archiveTab, base *book, dest string, c command, limit int64, replace bool) {
	current := a.b
	dir := ""
	if a.nav.dir >= 0 {
		dir = path.Clean(current.items[a.nav.dir].name)
	}
	opt := t.form.options
	a.stop()
	a.run("正在保存压缩包…", func(ctx context.Context, notify progress) (func(), error) {
		if err := base.unchanged(); err != nil {
			return nil, err
		}
		if !replace {
			if _, err := os.Lstat(dest); !os.IsNotExist(err) {
				return nil, errors.New("保存位置已有同名文件，请更换文件名")
			}
		}
		var ready *book
		var err error
		// Ordinary changes copy untouched ZIP payloads without recompression.
		fast := limit == 0 && c.Password == "" && opt.Level == t.initial.Level && opt.StreamLevel == t.initial.StreamLevel && c.Format == base.kind && base.formatForUpdate() != ""
		if fast && t.dirty {
			ready, err = t.plan.commit(ctx, base, dest, notify)
		} else {
			ready, err = repack(ctx, current, base, dest, c, limit, replace, notify)
		}
		if err != nil {
			return nil, err
		}
		return func() { a.savedTab(t, ready, dir, replace, c.lockAfterSave) }, nil
	})
}
func readSaved(ctx context.Context, file, pw string) (*book, error) {
	b, err := openBook(ctx, file, pw)
	if err == nil {
		err = b.buildTree(ctx)
	}
	if err != nil {
		b.Close()
		return nil, fmt.Errorf("重新读取保存结果失败 · %w", err)
	}
	return b, nil
}
func repack(ctx context.Context, current, base *book, dest string, c command, limit int64, replace bool, notify progress) (*book, error) {
	root, err := jobRoot(ctx).dir("")
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(root, "foldarc-convert-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	data := filepath.Join(tmp, "content")
	if err = current.unpack(ctx, data, nil, false, notify); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(data)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0, len(entries))
	for _, e := range entries {
		files = append(files, filepath.Join(data, e.Name()))
	}
	if err = base.unchanged(); err != nil {
		return nil, err
	}
	if limit > 0 {
		if replace {
			return nil, errors.New("分卷请另存为新压缩包")
		}
		writer := packVolumes
		if c.Spanned {
			writer = packSpanned
		}
		if err = writer(ctx, files, dest, c.Mode, c.Password, limit, notify); err != nil {
			return nil, err
		}
		if !c.Spanned {
			dest = volumePath(dest, 1)
		}
		return readSaved(ctx, dest, c.Password)
	}
	// Never truncate an open file. Only publish the verified sibling on success.
	stage, err := os.MkdirTemp(filepath.Dir(dest), ".foldarc-save-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	out := filepath.Join(stage, filepath.Base(dest))
	if err = packWithPassword(ctx, files, out, c.Mode, c.Password, notify); err != nil {
		return nil, err
	}
	b, err := readSaved(ctx, out, c.Password)
	if err != nil {
		return nil, err
	}
	if b.tree.dirs[rootID].files != current.tree.dirs[rootID].files {
		err = errors.New("新压缩包文件数量不一致")
	}
	if err == nil && replace {
		err = os.Chmod(out, base.snapshot.Mode().Perm())
	}
	if err == nil {
		err = base.unchanged()
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = publishVerified(ctx, b, dest, base, replace)
	}
	if err != nil {
		b.Close()
		return nil, err
	}
	b.file = dest
	return b, nil
}
func (a *app) savedTab(t *archiveTab, b *book, dir string, confirmed, lock bool) {
	a.closeBooks()
	t.base.Close()
	t.clearCopies()
	t.form.pastes.clear()
	t.form.files = nil
	if a.history.draft == t.form {
		a.history.draft = nil
	}
	for _, stack := range [][]location{a.history.past, a.history.future} {
		for i := range stack {
			p := &stack[i]
			if p.tabID == t.id {
				p.file = b.file
				if p.draft != nil {
					p.draft = nil
					p.screen = "list"
					p.folders = nil
					p.selected = nil
					p.anchor = ""
					p.sort = ""
				}
			}
		}
	}
	t.file, t.base, t.pending, t.plan, t.dirty, t.confirmed = b.file, nil, nil, changes{}, false, confirmed
	t.last = location{screen: "list", tabID: t.id, file: b.file, dir: dir}
	t.identity = b.snapshot
	t.volumes = b.volumePaths()
	t.hasSecret = false
	t.saves++
	t.signature = signature(b)
	t.form = &sourceDraft{tab: t, pinned: true}
	t.resetForm(b, a.cfg.Level)
	t.locked = lock || b.formatForUpdate() == ""
	if t.locked {
		t.confirmed = false
	}
	b.tab = t
	a.sortBy, a.descending = "", false
	a.replaceVisible(b, dir)
	a.v.Result = b.file
	if lock {
		a.status("已保存并切换为只读", false)
	} else {
		a.status("已保存压缩包", false)
	}
	a.packedOutputs(t.outputFiles())
}
