//go:build !portable

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

func (m *listMouse) askDelete(permanent bool) {
	a := m.a
	if a.v.Busy || a.v.Dialog != nil || m.expanded {
		return
	}
	items := a.deleteTargets()
	if len(items) == 0 {
		a.status("请选择有效的文件或文件夹", true)
		return
	}
	mode := a.cfg.DeleteMode
	if permanent {
		mode = deletePermanent
	}
	book, visit := a.b, a.v.Visit
	stillHere := func() bool {
		return a.b == book && a.v.Visit == visit && a.v.Settings == 0 && !a.v.Busy && a.v.Dialog == nil
	}
	if mode == deleteSystem && a.cfg.QuickDelete {
		m.removeLocal(items, deleteSystem)
		return
	}
	detail := a.removalDetail(items)
	confirmPermanent := func() {
		a.ask(decision{Deletion: true, Permanent: true, Title: "永久删除所选项目？", Detail: detail,
			Note: "将跳过回收站，无法撤销。", Primary: "永久删除"}, func(choice int, _ string) {
			if choice == 1 && stillHere() {
				m.removeLocal(items, deletePermanent)
			}
		})
	}
	if mode == deletePermanent {
		confirmPermanent()
		return
	}
	d := decision{Deletion: true, Title: "移入回收站？", Detail: detail, Primary: "移入回收站", Note: "可从 Windows 回收站还原。"}
	if mode == deleteSystem {
		d.Secondary = "永久删除…"
	}
	a.ask(d, func(choice int, _ string) {
		if !stillHere() {
			return
		}
		switch choice {
		case 1:
			m.removeLocal(items, deleteRecycle)
		case 2:
			confirmPermanent()
		}
	})
}
func (m *listMouse) removeLocal(items []deleteItem, mode int) {
	a := m.a
	hwnd, dir := owner, a.b.file
	a.stop()
	a.run("正在删除…", func(ctx context.Context, _ progress) (func(), error) {
		receipts, err := removeWithShell(ctx, hwnd, items, mode)
		return func() {
			if len(receipts) != 0 || err == nil {
				m.undoBin = receipts
			}
			a.exploreThen(dir, "", "refresh", func() {
				switch {
				case errors.Is(err, context.Canceled):
					a.status("已取消", false)
				case err != nil:
					a.status(err.Error(), true)
				case len(receipts) > 0:
					a.status("已移入回收站  ·  Ctrl+Z 撤销删除", false)
				default:
					a.status("已删除", false)
				}
			})
		}, nil
	})
}

func (m *listMouse) undoDelete() {
	a := m.a
	if len(m.undoBin) == 0 || a.b == nil || !a.b.local || a.v.Shelf != 0 || a.v.Dialog != nil || a.v.Busy || m.expanded {
		return
	}
	items, hwnd, dir := m.undoBin, owner, a.b.file
	a.run("正在还原…", func(ctx context.Context, _ progress) (func(), error) {
		err := restoreFromBin(ctx, hwnd, items)
		if err != nil {
			return nil, err
		}
		focus := ""
		names := make(map[string]bool, len(items))
		for _, rec := range items {
			if _, e := os.Lstat(rec.original); e != nil {
				return nil, errBinGone
			}
			if fileKey(filepath.Dir(rec.original)) == fileKey(dir) {
				name := filepath.Base(rec.original)
				names[name] = true
				if focus == "" {
					focus = name
				}
			}
		}
		return func() {
			m.undoBin = nil
			a.exploreThen(dir, focus, "refresh", func() {
				if len(names) > 1 {
					ids := make([]int, 0, len(names))
					for _, id := range a.order {
						if names[a.b.items[id].name] {
							ids = append(ids, id)
						}
					}
					a.selectEntries(command{Op: "batch", IDs: ids})
				}
				a.status("已还原到原位置", false)
			})
		}, nil
	})
}
