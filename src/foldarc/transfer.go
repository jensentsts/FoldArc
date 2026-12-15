package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	maxTransferItems = 100000
	maxTransferSize  = 8 << 30
	transferTTL      = 24 * time.Hour
	transferMarker   = ".foldarc-complete"
)

func transferBase() (string, error) {
	return tempRoot("").cache("transfers")
}

// A marker lives outside the extracted tree. Ignore unmarked, incomplete and
// unrelated directories, and keep deletion confined to this user's cache.
func cleanTransfers() error { return expireTransfers(time.Time{}) }
func expireTransfers(before time.Time) error {
	base, err := transferBase()
	if err != nil {
		return err
	}
	return expireCompleted(base, "transfer-", before)
}
func expireCompleted(base, prefix string, before time.Time) error {
	pending, err := os.ReadDir(base)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	var failures error
	for _, child := range pending {
		name := child.Name()
		suffix, match := strings.CutPrefix(name, prefix)
		if !child.IsDir() || child.Type()&os.ModeSymlink != 0 || !match || suffix == "" || strings.Trim(suffix, "0123456789") != "" {
			continue
		}
		marker := filepath.Join(name, transferMarker)
		info, err := root.Lstat(marker)
		if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(name)) || !before.IsZero() && info.ModTime().After(before) {
			continue
		}
		if content, err := root.ReadFile(marker); err == nil && string(content) == name {
			failures = errors.Join(failures, root.RemoveAll(name))
		}
	}
	return failures
}

// Keep only explicit roots. If a selected folder and its descendants are
// both highlighted, Explorer should receive the folder exactly once.
func transferRoots(b *book, explicit map[int]bool) ([]string, error) {
	var names []string
	dirs := make(map[string]bool)
	for _, id := range slices.Sorted(maps.Keys(explicit)) {
		if id < 0 || id >= len(b.items) {
			return nil, errors.New("文件列表已更改，请重新选择")
		}
		item := b.items[id]
		n, err := safeName(item.name)
		if err != nil {
			return nil, err
		}
		if item.dir {
			key := strings.ToUpper(n)
			if n == "." || dirs[key] {
				continue // Some archives repeat the same directory header.
			}
			dirs[key] = true
		}
		names = append(names, n)
	}
	roots := names[:0]
outer:
	for _, name := range names {
		if len(dirs) != 0 {
			for parent := filepath.Dir(name); parent != "."; parent = filepath.Dir(parent) {
				if dirs[strings.ToUpper(parent)] {
					continue outer
				}
			}
		}
		roots = append(roots, name)
	}
	if len(roots) == 0 {
		return nil, errors.New("请先选择文件或目录")
	}
	return roots, nil
}

// Distinct archive paths can share a basename. Disambiguate in the private
// staging directory, without moving an original or replacing any existing item.
func transferPaths(ctx context.Context, base string, roots []string, staged bool) ([]string, error) {
	paths := make([]string, 0, len(roots))
	seen := map[string]int{}
	for _, rel := range roots {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		full := filepath.Join(base, rel)
		name := filepath.Base(rel)
		key := strings.ToUpper(name)
		if staged && seen[key] > 0 {
			ext := filepath.Ext(name)
			for {
				seen[key]++
				next := fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), seen[key], ext)
				if seen[strings.ToUpper(next)] != 0 {
					continue
				}
				dest := filepath.Join(filepath.Dir(full), next)
				err := moveStaged(full, dest)
				if errors.Is(err, os.ErrExist) {
					continue
				}
				if err != nil {
					return nil, fmt.Errorf("无法区分同名文件 %s: %w", name, err)
				}
				full = dest
				key = strings.ToUpper(next)
				break
			}
		}
		seen[key] = 1
		paths = append(paths, full)
	}
	return paths, nil
}

type transferBatch struct {
	dir   string // Empty for an existing local album.
	paths []string
}

func (selection *app) prepareTransfer(ctx context.Context, notify progress) (*transferBatch, error) {
	b := selection.b
	if len(selection.selection) > maxTransferItems {
		return nil, errors.New("一次最多传送 10 万项，请分批选择")
	}
	if selection.sources != nil {
		batch := &transferBatch{}
		for id := range selection.selection {
			if id < 0 || id >= len(selection.sources.paths) {
				return nil, errors.New("无效的来源")
			}
			batch.paths = append(batch.paths, selection.sources.paths[id])
		}
		return batch, nil
	}
	roots, err := transferRoots(b, selection.selection)
	if err != nil {
		return nil, err
	}
	if b.kind == "folder" {
		if b.shelf != nil {
			return b.shelf.transfer(ctx, roots)
		}
		paths, err := transferPaths(ctx, b.file, roots, false)
		if err != nil {
			return nil, err
		}
		return &transferBatch{paths: paths}, nil
	}
	ids := selection.selectedIDs()
	if len(ids) > maxTransferItems {
		return nil, errors.New("含子目录一次最多传送 10 万项，请分批选择")
	}
	var size int64
	for id := range ids {
		if e := b.items[id]; !e.dir {
			size += e.size
			if size > maxTransferSize {
				return nil, errors.New("单次拖出或复制上限 8 GiB，请使用解压")
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	base, err := jobRoot(ctx).cache("transfers")
	if err != nil {
		return nil, err
	}
	_ = expireCompleted(base, "transfer-", time.Now().Add(-transferTTL))
	if err = os.MkdirAll(base, 0700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(base, "transfer-")
	if err != nil {
		return nil, err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(dir)
		}
	}()
	payload := filepath.Join(dir, "files")
	if err = b.unpack(ctx, payload, ids, false, notify); err != nil {
		return nil, err
	}
	if err = b.protectTemp(ctx, payload); err != nil {
		return nil, err
	}
	paths, err := transferPaths(ctx, payload, roots, true)
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(dir, transferMarker), []byte(filepath.Base(dir)), 0600); err != nil {
		return nil, err
	}
	complete = true
	return &transferBatch{dir: dir, paths: paths}, nil
}
