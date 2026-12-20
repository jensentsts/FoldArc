package main

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// A drop on the workbench tree outside a shelf row adds a root. The active
// book, including a locked draft, are never the target of this gesture.
func (a *app) dropOnTree(paths []string) {
	if !a.v.inWorkspace() || a.v.Settings != 0 || a.v.Dialog != nil || a.v.Busy || len(paths) == 0 {
		return
	}
	if len(a.edit.copies) > 0 {
		a.review(func() { a.dropOnTree(paths) })
		return
	}
	if len(paths) == 1 {
		info, err := os.Stat(paths[0])
		if err != nil {
			a.status(err.Error(), true)
			return
		}
		if info.IsDir() {
			a.explore(paths[0], "", "pin")
			return
		}
		if nestedArchive(paths[0]) {
			a.open(paths[0], "")
			return
		}
	}
	a.remember()
	a.leaveSources()
	a.startDraft(nil)
	a.appendFiles(paths)
	a.loadSources()
}

// Retain internal archive extractions until the end of the session. Cache
// cleanup may only retire completed transfers, never an active draft input.
type treeCopy struct {
	dir  string
	info os.FileInfo
}

func (a *app) releaseTreeCopies() {
	for _, c := range a.treeCopies {
		c.release()
	}
	a.treeCopies = nil
}

func (c treeCopy) release() {
	if st, err := os.Lstat(c.dir); err == nil && os.SameFile(st, c.info) {
		if f, e := os.OpenFile(filepath.Join(c.dir, transferMarker), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600); e == nil {
			_, _ = f.WriteString(filepath.Base(c.dir))
			_ = f.Close()
		}
	}
}

func (a *app) dropSelectionOnTree() {
	if !a.v.inWorkspace() || a.v.Settings != 0 || a.b == nil || len(a.selection) == 0 || a.v.Collection {
		return
	}
	if len(a.edit.copies) > 0 {
		a.review(a.dropSelectionOnTree)
		return
	}
	if a.b.local && !a.hasReferences() {
		var paths []string
		for _, id := range a.order {
			if a.selection[id] {
				paths = append(paths, filepath.Join(a.b.file, a.b.items[id].name))
			}
		}
		a.dropOnTree(paths)
		return
	}
	a.transferToWorkspace("treeDrop")
}

func (a *app) hasReferences() bool {
	if a.b != nil && a.b.shelf != nil {
		for id := range a.selection {
			if id >= 0 && id < len(a.b.items) && a.b.reference(a.b.items[id].name) != nil {
				return true
			}
		}
	}
	return false
}

func (a *app) transferToWorkspace(op string) {
	sel := &app{b: a.b, sources: a.sources, selection: maps.Clone(a.selection)}
	owned := maps.Clone(a.pasted)
	a.run("正在准备工作区…", func(ctx context.Context, notify progress) (func(), error) {
		batch, info, err := sel.prepareDelivery(ctx, notify, owned)
		if err != nil {
			return nil, err
		}
		return func() {
			if batch.dir != "" {
				a.treeCopies = append(a.treeCopies, treeCopy{batch.dir, info})
			}
			if op == "treeDrop" {
				a.dropOnTree(batch.paths)
			} else {
				a.useInputs(op, batch.paths)
			}
		}, nil
	})
}

// A drag can cross views before the drop. Pin staged entries for the
// recipient and keep pasted inputs independent of the lifetime of a draft.
func (a *app) prepareDelivery(ctx context.Context, notify progress, owned pasteFiles) (*transferBatch, os.FileInfo, error) {
	batch, err := a.prepareTransfer(ctx, notify)
	if err != nil {
		return nil, nil, err
	}
	handed := false
	defer func() {
		if !handed && batch.dir != "" {
			_ = os.RemoveAll(batch.dir)
		}
	}()
	if batch.dir != "" {
		if err = os.Remove(filepath.Join(batch.dir, transferMarker)); err != nil {
			return nil, nil, err
		}
	} else if len(owned) > 0 {
		// Closing a source draft may remove its pasted files. Keep an
		// independent snapshot for the new tab.
		for i, file := range batch.paths {
			if _, ok := owned[file]; !ok {
				continue
			}
			if batch.dir == "" {
				base, e := jobRoot(ctx).cache("transfers")
				if e != nil {
					return nil, nil, e
				}
				if e = os.MkdirAll(base, 0700); e != nil {
					return nil, nil, e
				}
				batch.dir, err = os.MkdirTemp(base, "transfer-")
				if err != nil {
					return nil, nil, err
				}
			}
			name := filepath.Join(batch.dir, filepath.Base(file))
			if _, err = (shelfStore{base: batch.dir}).copyInput(ctx, file, name, maxTransferSize); err != nil {
				return nil, nil, err
			}
			batch.paths[i] = name
		}
	}
	if len(batch.paths) == 0 {
		return nil, nil, errors.New("请先选择文件或目录")
	}
	var info os.FileInfo
	if batch.dir != "" {
		info, err = os.Lstat(batch.dir)
		if err != nil {
			return nil, nil, err
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, nil, err
	}
	handed = true
	return batch, info, nil
}

func (a *app) temporaryInput(path string) bool {
	if _, ok := a.cfg.shelfAt(path); ok {
		return true
	}
	return slices.ContainsFunc(a.treeCopies, func(c treeCopy) bool { return under(c.dir, path) })
}
