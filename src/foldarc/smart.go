package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Keep a sole directory, emit one loose file directly, or wrap a mixed set.
// Always validate the original member name before dropping a path component.
type extractionPlan struct {
	target, strip string
	single        int
}

func (b *book) plan(dest string, ids map[int]bool) (extractionPlan, error) {
	p := extractionPlan{single: -1}
	var first, common string
	count := 0
	for i, e := range b.items {
		if ids != nil && !ids[i] {
			continue
		}
		if ids == nil && b.tree != nil && i >= b.tree.raw {
			continue
		}
		if rootMarker(e) {
			continue
		}
		n, err := safeName(e.name)
		if err != nil {
			return p, err
		}
		if n == "." && e.dir {
			continue
		}
		if n == "." || n == "" {
			return p, errors.New("文件名无效")
		}
		n = filepath.ToSlash(n)
		if count == 0 {
			first = n
			common = n
			if !e.dir {
				p.single = i
				common = filepath.ToSlash(filepath.Dir(n))
				if common == "." {
					common = ""
				}
			}
		} else {
			p.single = -1
			for common != "" && n != common && !strings.HasPrefix(n, common+"/") {
				at := strings.LastIndexByte(common, '/')
				if at < 0 {
					common = ""
				} else {
					common = common[:at]
				}
			}
			if n == common && !e.dir {
				return p, errors.New("归档中存在同名文件和文件夹")
			}
		}
		count++
	}
	if count == 0 {
		return p, errors.New("没有可解压的条目")
	}
	if ids == nil && strings.Contains(first, "/") {
		p.single = -1
	}
	name := stem(b.file)
	if p.single >= 0 {
		name = filepath.Base(first)
	} else if common != "" {
		if ids == nil {
			common, _, _ = strings.Cut(common, "/")
		}
		name = filepath.Base(common)
		p.strip = filepath.FromSlash(common)
	}
	if _, err := safeName(name); err != nil {
		return p, err
	}
	p.target = unused(filepath.Join(dest, name))
	return p, nil
}
func (b *book) smartUnpack(ctx context.Context, dest string, ids map[int]bool, notify progress) (string, error) {
	plan, err := b.plan(dest, ids)
	if err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if plan.single < 0 {
		return plan.target, b.unpackTo(ctx, plan.target, ids, false, notify, plan.strip)
	}
	e := b.items[plan.single]
	if e.size > maxExpand {
		return "", errors.New("超出单次展开上限")
	}
	dst, err := os.OpenFile(plan.target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", fmt.Errorf("无法创建文件，%w", err)
	}
	m := meter{ctx: ctx, total: e.size, notify: notify}
	err = b.each(ctx, map[int]bool{plan.single: true}, func(_ int, e entry, r io.Reader) error { return m.copy(dst, r, e) })
	err = errors.Join(err, dst.Close(), ctx.Err())
	if err != nil {
		_ = os.Remove(plan.target)
		return "", err
	}
	if !e.mod.IsZero() {
		_ = os.Chtimes(plan.target, e.mod, e.mod)
	}
	return plan.target, nil
}
