package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func capturePaths(paths []string) capture {
	return capture{Name: "文件位置 " + time.Now().Format("2006-01-02 150405") + ".txt", Kind: "文件", Data: []byte(strings.Join(paths, "\r\n"))}
}

func (p preferences) acceptsFiles(id int) bool {
	if id == clipID {
		return p.permitsShelf(id, "history.paths")
	}
	return p.permitsShelf(id, "files.import")
}

// A shelf row owns a drop before the tree's general open/create action.
// Never infer a destination from an untrusted path or a disabled provider.
func (a *app) visibleShelfTarget(root int) int {
	if root <= shelfBase || !a.v.listing() || a.cfg.HideTree || !a.cfg.acceptsFiles(root-shelfBase) {
		return 0
	}
	for _, n := range a.v.Tree {
		if n.TabID == root {
			return root - shelfBase
		}
	}
	return 0
}

func (a *app) canSendArchive() bool {
	t := a.activeTab()
	return a.v.listing() && !a.v.Opening && a.v.HasArchive && !a.v.Draft && !a.v.Local &&
		len(a.selection) == 0 && len(a.parents) == 0 && t != nil && filepath.IsAbs(t.file)
}

func (b *book) volumePaths() []string {
	if b.parts != nil {
		return b.parts.names
	}
	return nil
}

// A tab represents the saved file even when another tab is active. A draft's
// suggested destination may point to an unrelated file, so never use it here.
func (a *app) archiveToShelf(tabID, target int) {
	t := a.tab(tabID)
	if t == nil || !a.canReceive(target) {
		return
	}
	file := t.file
	if !filepath.IsAbs(file) {
		a.status("请先保存压缩包", true)
		return
	}
	send := func() {
		if a.tab(tabID) != t || t.file != file {
			return
		}
		paths := []string{file}
		if len(t.volumes) > 0 {
			paths = t.volumes
		}
		a.receiveShelf(target, paths)
	}
	if t.unsaved() {
		a.ask(decision{Title: "使用上次保存的版本？", Detail: filepath.Base(file), Note: "未保存的更改不会包含在内。", Primary: "使用已保存版本"}, func(choice int, _ string) {
			if choice == 1 {
				send()
			}
		})
		return
	}
	send()
}

func (a *app) canReceive(id int) bool {
	return a.v.listing() && a.v.Settings == 0 && a.v.Dialog == nil && !a.v.Busy && !a.v.Opening && a.cfg.acceptsFiles(id)
}

func (a *app) receiveShelf(target int, paths []string) {
	if len(paths) == 0 || !a.canReceive(target) {
		return
	}
	if len(paths) > maxTransferItems {
		a.status("文件数量过多", true)
		return
	}
	if target != clipID {
		if target == stationID && a.offerHistoryFiles(paths) {
			return
		}
		a.importShelf(target, paths, nil, nil)
		return
	}
	// Match a file copy in history, without replacing the system clipboard,
	// reading the archive or recording a short-lived extraction path.
	s, e := a.cfg.store(target)
	if e != nil {
		a.failOperation(e)
		return
	}
	keep := a.protectedPaths(true)
	temporary := a.shelfInputCheck(false)
	a.run("正在记录文件位置…", func(ctx context.Context, _ progress) (func(), error) {
		left := maxClipboardBytes
		for _, p := range paths {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if temporary(p) {
				return nil, errors.New("临时文件请先保存到本地，再加入剪切板历史")
			}
			if !filepath.IsAbs(p) || strings.ContainsAny(p, "\r\n\x00") {
				return nil, errors.New("无效的文件路径")
			}
			left -= len(p) + 2
			if left < 0 {
				return nil, errShelfFull
			}
			if _, err := os.Lstat(p); err != nil {
				return nil, err
			}
		}
		name, err := s.insert(ctx, []capture{capturePaths(paths)}, keep)
		if err != nil {
			return nil, err
		}
		return func() { a.shelfInserted(s, name, 1) }, nil
	})
}

func (a *app) shelfInserted(s shelfStore, name string, count int) {
	if a.v.Shelf == s.id {
		op := "shelf"
		if a.mountedShelf(s.id) && a.v.ShelfTop {
			a.b.shelf.days = 0
			a.b.shelf.kind = 0
			a.query = ""
			op = "refresh"
		}
		a.explore(s.files, name, op)
	} else if s.id == clipID {
		a.status("已加入剪切板历史 · 仅记录位置", false)
	} else {
		a.status(fmt.Sprintf(a.translate("已放入 %d 项"), count), false)
	}
}

// Resolve private directories once per gesture. The worker receives only
// immutable strings, never live UI maps. Stored shelf files can be recorded
// as paths, but a temporary extraction may be removed on drag completion.
func (a *app) shelfInputCheck(includeStores bool) func(string) bool {
	var dirs []string
	for _, copy := range a.treeCopies {
		dirs = append(dirs, copy.dir)
	}
	for name := range a.pasted {
		dirs = append(dirs, filepath.Dir(name))
	}
	if includeStores {
		for id := 1; id < a.cfg.providerCount(); id++ {
			if a.cfg.enabled(id) {
				if s, e := a.cfg.store(id); e == nil {
					dirs = append(dirs, s.files)
				}
			}
		}
	}
	return func(path string) bool {
		for _, d := range dirs {
			if under(d, path) {
				return true
			}
		}
		return false
	}
}

// A clipboard file record is a private path list. Both an explicit drop and
// the toolbar must ask before reading the referenced originals. Plain text
// that looks like a path is never treated as a file record.
func (a *app) offerHistoryFiles(paths []string) bool {
	if !a.mountedShelf(clipID) || !a.cfg.permitsShelf(clipID, "history.paths") {
		return false
	}
	l := a.b.shelf
	key := fileKey(l.store.files)
	var refs map[int]*shelfRecord
	for i, p := range paths {
		if fileKey(filepath.Dir(p)) != key {
			continue
		}
		if r := l.records[filepath.Base(p)]; r != nil && r.Kind == "文件" {
			if refs == nil {
				refs = map[int]*shelfRecord{}
			}
			refs[i] = r
		}
	}
	if len(refs) == 0 {
		return false
	}
	a.run("正在读取文件位置…", func(ctx context.Context, _ progress) (func(), error) {
		var originals []string
		var size int64
		for i, p := range paths {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			r := refs[i]
			if r == nil {
				originals = append(originals, p)
				continue
			}
			size += r.Bytes
			if size > maxClipboardBytes {
				return nil, errShelfFull
			}
			in, e := l.store.readCapture(r)
			if e != nil {
				return nil, e
			}
			for entry := range strings.SplitSeq(string(in.Data), "\r\n") {
				if !filepath.IsAbs(entry) || strings.ContainsAny(entry, "\r\n\x00") {
					return nil, errors.New("无效的文件路径")
				}
				if len(originals) >= maxTransferItems {
					return nil, errShelfFull
				}
				originals = append(originals, entry)
			}
		}
		return func() {
			if !a.mountedShelf(clipID) || !a.canReceive(stationID) {
				return
			}
			a.ask(decision{Title: "放入原文件？", Detail: fmt.Sprintf("%d · %s", len(originals), originals[0]), Note: "按中转站设置保存原文件，也可以只保留路径清单。", Primary: "放入原文件", Secondary: "仅保存路径清单"}, func(choice int, _ string) {
				if !a.mountedShelf(clipID) || !a.cfg.permitsShelf(clipID, "history.paths") {
					return
				}
				if choice == 1 {
					a.deposit(originals, nil)
				} else if choice == 2 {
					a.deposit(paths, nil)
				}
			})
		}, nil
	})
	return true
}
