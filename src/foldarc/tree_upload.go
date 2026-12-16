//go:build !windows || portable

package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// Browsers send file contents, never trusted paths on the host. Recreate
// only the selected hierarchy in a private transfer directory.
func validUploadPath(name string) bool {
	if len(name) > 4096 || strings.Count(name, "/") > 64 {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if !validLeaf(part) {
			return false
		}
	}
	return true
}

func (a *app) uploadTree(parts []pastePart) {
	a.stageUpload(parts, a.dropOnTree)
}
func (a *app) stageUpload(parts []pastePart, done func([]string)) {
	a.run("正在接收文件…", func(ctx context.Context, _ progress) (func(), error) {
		base, err := jobRoot(ctx).cache("transfers")
		if err != nil {
			return nil, err
		}
		if err = os.MkdirAll(base, 0700); err != nil {
			return nil, err
		}
		dir, err := os.MkdirTemp(base, "transfer-")
		if err != nil {
			return nil, err
		}
		keep := false
		defer func() {
			if !keep {
				_ = os.RemoveAll(dir)
			}
		}()
		info, err := os.Lstat(dir)
		if err != nil {
			return nil, err
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		var paths []string
		for _, p := range parts {
			if err = ctx.Err(); err != nil {
				return nil, err
			}
			if !validUploadPath(p.name) {
				return nil, errors.New("文件名无效")
			}
			name := filepath.FromSlash(p.name)
			if !strings.Contains(p.name, "/") {
				if strings.EqualFold(name, transferMarker) {
					return nil, errors.New("文件名无效")
				}
				paths = append(paths, filepath.Join(dir, name))
			}
			if p.folder {
				err = root.Mkdir(name, 0700)
			} else {
				var f *os.File
				f, err = root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err == nil {
					_, err = f.Write(p.data)
					if e := f.Close(); err == nil {
						err = e
					}
				}
			}
			if err != nil {
				return nil, err
			}
		}
		if len(paths) == 0 {
			return nil, errors.New("请先选择文件或目录")
		}
		keep = true
		return func() {
			a.treeCopies = append(a.treeCopies, treeCopy{dir, info})
			done(paths)
		}, nil
	})
}

// The browser can only supply copies of external files. Only a selection
// resolved against this server's current directory can be moved.
func (a *app) portableDrop(paths []string, dest string, local bool) {
	if len(paths) == 0 || a.b == nil || !a.v.Local || a.v.inWorkspace() {
		return
	}
	if local && sameDropLocation(paths, dest) {
		return
	}
	detail := filepath.Base(paths[0])
	if len(paths) > 1 {
		detail = fmt.Sprintf("%s  ·  %d 项", detail, len(paths))
	}
	d := decision{Transfer: true, Title: "如何处理拖入的文件？", Detail: detail, Note: dest, Primary: "复制"}
	if local {
		d.Secondary = "移动"
	}
	a.exploreThen(dest, "", "managerDrop", func() {
		if a.b == nil || a.v.inWorkspace() || fileKey(a.b.file) != fileKey(dest) {
			return
		}
		a.ask(d, func(choice int, _ string) {
			if choice != 1 && !(choice == 2 && local) {
				return
			}
			title := "正在复制…"
			if choice == 2 {
				title = "正在移动…"
			}
			a.run(title, func(ctx context.Context, _ progress) (func(), error) {
				if err := portableTransfer(ctx, paths, dest, choice == 2); err != nil {
					return nil, err
				}
				return func() { a.explore(dest, filepath.Base(paths[0]), "refresh") }, nil
			})
		})
	})
}

// Check the whole selection before the first write. Publish complete items
// with no-replace renames. A cross-volume move must fail without unlinking.
func portableTransfer(ctx context.Context, paths []string, dest string, move bool) error {
	dest, err := filepath.EvalSymlinks(dest)
	if err != nil {
		return err
	}
	for _, src := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := os.Lstat(src)
		if err != nil {
			return err
		}
		if !validLeaf(filepath.Base(src)) || !info.IsDir() && !info.Mode().IsRegular() {
			return errors.New("仅接受普通文件和目录")
		}
		real, err := filepath.EvalSymlinks(src)
		if err != nil {
			return err
		}
		if under(real, dest) {
			return errors.New("不能将文件夹放入自身或其子目录")
		}
		if _, err = os.Lstat(filepath.Join(dest, filepath.Base(src))); err == nil {
			return fmt.Errorf("%s: %w", filepath.Base(src), os.ErrExist)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	var temp string
	if !move {
		temp, err = os.MkdirTemp(dest, ".foldarc-drop-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(temp)
	}
	for _, src := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		dst := filepath.Join(dest, filepath.Base(src))
		if !move {
			payload := filepath.Join(temp, "item")
			if _, err = (shelfStore{base: dest}).copyInput(ctx, src, payload, math.MaxInt64); err != nil {
				return err
			}
			src = payload
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := renameExclusive(src, dst); err != nil {
			return err
		}
	}
	return nil
}
