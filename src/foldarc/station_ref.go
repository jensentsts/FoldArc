package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	stationAuto = iota
	stationCopy
	stationLink
)

type stationReference struct {
	Path, Identity string
	Directory      bool
}

var errBrokenReference = errors.New("引用已失效，请重新放入原文件或文件夹")
var errNeedsCopy = errors.New("此内容没有持久路径，请切换为智能或副本模式")

func refInfo(p string) (os.FileInfo, string, error) {
	info, err := os.Lstat(p)
	if err != nil {
		return nil, "", err
	}
	if !info.Mode().IsRegular() && !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, "", errBrokenReference
	}
	key, err := stationIdentity(p, info)
	return info, key, err
}

func (r stationReference) resolve() (string, os.FileInfo, error) {
	if !filepath.IsAbs(r.Path) || r.Identity == "" {
		return "", nil, errBrokenReference
	}
	if info, id, err := refInfo(r.Path); err == nil && r.Identity == id && info.IsDir() == r.Directory {
		return r.Path, info, nil
	}
	// A moved source is never substituted by whatever now has its old name.
	// Recover a same-directory rename without searching the user's drive.
	parent := filepath.Dir(r.Path)
	f, err := os.Open(parent)
	if err == nil {
		defer f.Close()
		names, _ := f.Readdirnames(1024)
		for _, name := range names {
			p := filepath.Join(parent, name)
			if info, id, e := refInfo(p); e == nil && id == r.Identity && info.IsDir() == r.Directory {
				return p, info, nil
			}
		}
	}
	return "", nil, errBrokenReference
}

// Only a local path deliberately added by the user may be referenced.
// Clipboard objects and temporary extractions must outlive their providers.
func (s shelfStore) reference(src string, volatile bool) (*stationReference, error) {
	if s.id == clipID || s.policy.Storage == stationCopy {
		return nil, nil
	}
	if volatile || src == "" {
		if s.policy.Storage == stationLink {
			return nil, errNeedsCopy
		}
		return nil, nil
	}
	p, e := filepath.Abs(src)
	if e != nil {
		return nil, e
	}
	if under(p, s.base) || under(s.base, p) {
		return nil, errors.New("不能引用中转站自身或其上级目录")
	}
	if s.policy.Storage == stationAuto && (under(os.TempDir(), p) || under(filepath.Dir(s.base), p)) {
		return nil, nil
	}
	info, key, err := refInfo(p)
	if err != nil {
		if s.policy.Storage == stationAuto {
			return nil, nil
		}
		return nil, err
	}
	return &stationReference{Path: p, Identity: key, Directory: info.IsDir()}, nil
}

func (b *book) reference(name string) *stationReference {
	if b.shelf != nil {
		if rec := b.shelf.records[name]; rec != nil {
			return rec.Ref
		}
	}
	return nil
}
func (b *book) localPath(name string) (string, error) {
	if ref := b.reference(name); ref != nil {
		p, _, err := ref.resolve()
		return p, err
	}
	return filepath.Join(b.file, name), nil
}
func (a *app) checkedLocal(name string) string {
	p, err := a.b.localPath(name)
	if err != nil {
		a.status(err.Error(), true)
		return ""
	}
	return p
}
func (r *stationReference) open() (io.ReadCloser, error) {
	p, info, err := r.resolve()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	if st, e := f.Stat(); e != nil || !os.SameFile(info, st) {
		f.Close()
		return nil, errBrokenReference
	}
	return f, nil
}

// Reference-only entries have no placeholder (especially no empty directory)
// in the payload folder. Their row comes directly from the private receipt.
func (l *shelfListing) project(ctx context.Context, list []*shelfRecord, entries []entry) ([]entry, error) {
	// Share a bounded lookup across stale entries in the same directory.
	// No recursive walks on refresh, including when removable media is gone.
	candidates := map[string]map[string]string{}
	budget := 1024
	for _, r := range list {
		if r.Ref == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		e := entry{name: r.Name, dir: r.Ref.Directory, packed: -1}
		info, id, err := refInfo(r.Ref.Path)
		if err != nil || id != r.Ref.Identity {
			parent := filepath.Dir(r.Ref.Path)
			known, scanned := candidates[parent]
			if !scanned && budget > 0 {
				known = map[string]string{}
				candidates[parent] = known
				if f, e := os.Open(parent); e == nil {
					names, _ := f.Readdirnames(budget)
					f.Close()
					budget -= len(names)
					for _, n := range names {
						if err := ctx.Err(); err != nil {
							return nil, err
						}
						path := filepath.Join(parent, n)
						if _, key, e := refInfo(path); e == nil {
							known[key] = path
						}
					}
				}
			}
			if path := known[r.Ref.Identity]; path != "" {
				info, id, err = refInfo(path)
				if err == nil && id == r.Ref.Identity {
					r.Ref.Path = path
				}
			}
		}
		if err == nil && id == r.Ref.Identity && info.IsDir() == e.dir {
			if !e.dir {
				e.size = info.Size()
			}
		} else {
			// A later action re-checks even if the source was offline here.
			l.unresolved[r.Name] = true
		}
		if !e.dir {
			e.open = r.Ref.open
		}
		entries = append(entries, e)
	}
	return entries, nil
}
func (s shelfStore) hasName(current []*shelfRecord, name string) bool {
	for _, r := range current {
		if strings.EqualFold(r.Name, name) {
			return true
		}
	}
	return false
}

// Ordinary references are passed through. Only a station alias needs a
// temporary export, because shell file lists carry no separate display name.
func (l *shelfListing) transfer(ctx context.Context, roots []string) (*transferBatch, error) {
	batch := &transferBatch{}
	var total int64
	complete := false
	defer func() {
		if !complete && batch.dir != "" {
			_ = os.RemoveAll(batch.dir)
		}
	}()
	for _, name := range roots {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r := l.records[name]
		if r == nil {
			return nil, errBrokenReference
		}
		p := filepath.Join(l.store.files, name)
		if r.Ref != nil {
			src, _, err := r.Ref.resolve()
			if err != nil {
				return nil, err
			}
			p = src
			if filepath.Base(src) != name {
				if batch.dir == "" {
					base, e := jobRoot(ctx).cache("transfers")
					if e != nil {
						return nil, e
					}
					if e = os.MkdirAll(base, 0700); e != nil {
						return nil, e
					}
					batch.dir, err = os.MkdirTemp(base, "transfer-")
					if err != nil {
						return nil, err
					}
					if err = os.Mkdir(filepath.Join(batch.dir, "files"), 0700); err != nil {
						return nil, err
					}
				}
				p = filepath.Join(batch.dir, "files", name)
				n, e := (shelfStore{base: batch.dir}).copyInput(ctx, src, p, maxTransferSize-total)
				if e != nil {
					return nil, e
				}
				total += n
			}
		}
		if _, err := os.Lstat(p); err != nil {
			return nil, err
		}
		batch.paths = append(batch.paths, p)
	}
	if batch.dir != "" {
		if err := os.WriteFile(filepath.Join(batch.dir, transferMarker), []byte(filepath.Base(batch.dir)), 0600); err != nil {
			return nil, err
		}
	}
	complete = true
	return batch, nil
}
