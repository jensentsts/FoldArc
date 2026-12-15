//go:build !windows || portable

package main

import (
	"context"
	"errors"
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
	a.run("正在准备工作区…", func(ctx context.Context, _ progress) (func(), error) {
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
			a.dropOnTree(paths)
		}, nil
	})
}
