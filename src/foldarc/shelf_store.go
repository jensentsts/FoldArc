package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"foldarc/src/plugins"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Each visible item has an independent immutable receipt. Unrelated files in
// the same directory are not indexed or collected. Extra clipboard formats
// are stored as inert bytes outside the browsable file list.
type shelfRecord struct {
	Ref             *stationReference `json:",omitempty"`
	Name, Kind, Key string
	Created         time.Time
	Bytes           int64
	Formats         []string `json:",omitempty"`
	Named           bool     `json:",omitempty"`
}
type capture = plugins.Item
type rawFormat = plugins.Representation
type clipboardDevice = plugins.Clipboard

type systemClipboard struct{}

func (systemClipboard) Sequence() uintptr { return platformSequence() }
func (systemClipboard) Capture(auto, objects bool) ([]string, []capture, error) {
	return platformCapture(auto, objects)
}
func (systemClipboard) Restore(item capture) error { return platformRestore(item) }

const maxShelfEntries = 512
const maxShelfObjects = 32

var errShelfFull = errors.New("超出容量或条目上限，未放入。可在插件设置中调整容量或清理")

func captureKey(in capture) string {
	h := sha256.New()
	write := func(b []byte) { fmt.Fprint(h, len(b), ":"); h.Write(b) }
	write(in.Data)
	for _, f := range in.Extra {
		write(f.Data)
		fmt.Fprint(h, f.Name)
	}
	return hex.EncodeToString(h.Sum(nil))
}
func receipt(name string) string {
	sum := sha256.Sum256([]byte(name))
	return hex.EncodeToString(sum[:])
}
func (s shelfStore) index() ([]*shelfRecord, error) {
	if info, e := os.Lstat(s.base); os.IsNotExist(e) {
		return nil, nil
	} else if e != nil || !info.IsDir() {
		return nil, errors.New("存储目录不可用")
	}
	records := filepath.Join(s.base, "records")
	for _, dir := range []string{s.files, records} {
		if st, e := os.Lstat(dir); e != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("插件存储目录不可用")
		}
	}
	all, e := os.ReadDir(records)
	if e != nil {
		return nil, e
	}
	var out []*shelfRecord
	for _, d := range all {
		if !d.IsDir() || len(d.Name()) != 64 {
			continue
		}
		meta := filepath.Join(records, d.Name(), "entry.json")
		st, e := os.Lstat(meta)
		if e != nil || !st.Mode().IsRegular() || st.Size() > 32768 {
			continue
		}
		b, e := os.ReadFile(meta)
		var r shelfRecord
		if e != nil || json.Unmarshal(b, &r) != nil || !validLeaf(r.Name) || receipt(r.Name) != d.Name() || r.Bytes < 0 || r.Bytes > 2048<<20 || r.Created.IsZero() || len(r.Formats) > maxShelfObjects {
			continue
		}
		// v1 could classify an image with an extra native format as an
		// object. Correct the projection, keeping the original bytes intact.
		if r.Ref != nil && (s.id == clipID || !filepath.IsAbs(r.Ref.Path) || r.Ref.Identity == "" || r.Bytes != 0 || r.Key != "" || under(s.base, r.Ref.Path) || under(r.Ref.Path, s.base)) {
			continue
		}
		if r.Kind == "对象" && r.Key != "" && picture(r.Name) {
			r.Kind = "图片"
		}
		out = append(out, &r)
	}
	slices.SortStableFunc(out, func(a, b *shelfRecord) int { return a.Created.Compare(b.Created) })
	return out, nil
}
func (s shelfStore) limit() int64 { return int64(s.policy.MiB) << 20 }
func under(dir, name string) bool {
	rel, err := filepath.Rel(dir, name)
	return err == nil && filepath.IsLocal(rel)
}
func (s shelfStore) busy(r *shelfRecord, keep []string) bool {
	for _, p := range keep {
		if under(filepath.Join(s.files, r.Name), p) {
			return true
		}
	}
	return false
}
func (s shelfStore) remove(r *shelfRecord) error {
	if !validLeaf(r.Name) {
		return errors.New("条目路径无效")
	}
	root, err := os.OpenRoot(s.base)
	if err != nil {
		return err
	}
	defer root.Close()
	// RemoveAll on a scoped Root never follows child symlinks out of the root.
	if r.Ref == nil {
		if err = root.RemoveAll(filepath.Join("files", r.Name)); err != nil {
			return err
		}
	}
	return root.RemoveAll(filepath.Join("records", receipt(r.Name)))
}

// Decide the entire eviction set before removing anything. An oversized
// incoming batch or an open archive must never force a partial eviction.
func (s shelfStore) victims(list []*shelfRecord, keep []string, n int, used int64, now time.Time) ([]*shelfRecord, error) {
	n += len(list)
	for _, r := range list {
		used += r.Bytes
	}
	var out []*shelfRecord
	for _, r := range list {
		if n <= maxShelfEntries && used <= s.limit() && !s.expired(r, now) {
			break
		}
		if s.busy(r, keep) {
			continue
		}
		used -= r.Bytes
		n--
		out = append(out, r)
	}
	if used > s.limit() || n > maxShelfEntries {
		return nil, errShelfFull
	}
	return out, nil
}
func (s shelfStore) prune(keep []string, selected map[string]bool, all bool) error {
	if _, e := os.Lstat(s.base); os.IsNotExist(e) {
		return nil
	}
	unlock, e := s.lock()
	if e != nil {
		return e
	}
	defer unlock()
	list, e := s.index()
	if e != nil {
		return e
	}
	if selected == nil && !all {
		list, e = s.victims(list, keep, 0, 0, time.Now())
		if e != nil {
			return e
		}
	}
	var skipped bool
	for _, r := range list {
		if selected != nil && !selected[r.Name] {
			continue
		}
		if s.busy(r, keep) {
			skipped = true
			continue
		}
		if e = s.remove(r); e != nil {
			return e
		}
	}
	if skipped {
		return errors.New("已跳过仍在使用的项目")
	}
	return nil
}
func (s shelfStore) lock() (func(), error) {
	if e := s.ensure(); e != nil {
		return nil, e
	}
	f, err := os.OpenFile(filepath.Join(s.base, ".write-lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = lockShelf(f); err != nil {
		f.Close()
		return nil, errors.New("插件正在写入，请稍后重试")
	}
	return func() { f.Close() }, nil
}

func (s shelfStore) freeName(name string, batch map[string]bool) (string, error) {
	if !validLeaf(name) {
		return "", errors.New("无效的文件名")
	}
	ext := filepath.Ext(name)
	for i := 1; i <= 16384; i++ {
		next := name
		if i != 1 {
			next = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext)
		}
		key := strings.ToLower(next)
		if batch[key] {
			continue
		}
		if _, e := os.Lstat(filepath.Join(s.files, next)); e == nil {
			continue
		} else if !os.IsNotExist(e) {
			return "", e
		}
		if _, e := os.Lstat(filepath.Join(s.base, "records", receipt(next))); e == nil {
			continue
		} else if !os.IsNotExist(e) {
			return "", e
		}
		batch[key] = true
		return next, nil
	}
	return "", errors.New("重名文件过多")
}
func (s shelfStore) insert(ctx context.Context, items []capture, keep []string) (string, error) {
	return s.insertBatch(ctx, items, keep, false)
}
func (s shelfStore) insertBatch(ctx context.Context, items []capture, keep []string, volatile bool) (string, error) {
	if len(items) == 0 {
		return "", errors.New("没有可保存的内容")
	}
	if len(items) > maxShelfEntries {
		return "", errShelfFull
	}
	unlock, e := s.lock()
	if e != nil {
		return "", e
	}
	defer unlock()
	current, e := s.index()
	if e != nil {
		return "", e
	}
	staging, e := os.MkdirTemp(s.base, ".incoming-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(staging)
	var entries []*shelfRecord
	var total int64
	names := map[string]bool{}
	for _, r := range current {
		names[strings.ToLower(r.Name)] = true
	}
	for _, in := range items {
		if e = ctx.Err(); e != nil {
			return "", e
		}
		name, e := s.freeName(in.Name, names)
		if e != nil {
			return "", e
		}
		r := &shelfRecord{Name: name, Kind: in.Kind, Created: time.Now()}
		rec := filepath.Join(staging, receipt(name))
		if e = os.Mkdir(rec, 0700); e != nil {
			return "", e
		}
		dest := filepath.Join(rec, "item")
		r.Ref, e = s.reference(in.File, volatile)
		if e != nil {
			return "", e
		}
		if r.Ref != nil {
			// No file data is copied or charged to the station quota.
		} else if in.File != "" {
			if s.id == clipID {
				return "", errors.New("不允许自动读取源文件")
			}
			r.Bytes, e = s.copyInput(ctx, in.File, dest, s.limit()-total)
			if e != nil {
				return "", e
			}
		} else {
			write := func(path string, data []byte) error {
				r.Bytes += int64(len(data))
				if r.Bytes+total > s.limit() || len(data) > maxClipboardBytes {
					return errShelfFull
				}
				return os.WriteFile(path, data, 0600)
			}
			if e = write(dest, in.Data); e != nil {
				return "", e
			}
			if len(in.Extra) > maxShelfObjects {
				return "", errShelfFull
			}
			for i, f := range in.Extra {
				if e = write(filepath.Join(rec, fmt.Sprintf("format-%02d", i)), f.Data); e != nil {
					return "", e
				}
				r.Formats = append(r.Formats, f.Name)
			}
			r.Key = captureKey(in)
			if s.id == clipID && len(current) > 0 {
				prev := current[len(current)-1]
				if prev.Key == r.Key && prev.Kind == r.Kind && !s.expired(prev, r.Created) {
					if _, err := os.Stat(filepath.Join(s.files, prev.Name)); err == nil {
						return prev.Name, nil
					}
				}
			}
		}
		total += r.Bytes
		b, e := json.Marshal(r)
		if e != nil {
			return "", e
		}
		if len(b) > 32768 {
			return "", errShelfFull
		}
		if e = os.WriteFile(filepath.Join(rec, "entry.json"), b, 0600); e != nil {
			return "", e
		}
		entries = append(entries, r)
	}
	discard, e := s.victims(current, keep, len(entries), total, time.Now())
	if e != nil {
		return "", e
	}
	if e = ctx.Err(); e != nil {
		return "", e
	}
	var done []*shelfRecord
	for _, r := range entries {
		key := receipt(r.Name)
		path := filepath.Join(s.base, "records", key)
		if e = publishShelfItem(ctx, filepath.Join(staging, key), path); e == nil && r.Ref == nil {
			e = publishShelfItem(ctx, filepath.Join(path, "item"), filepath.Join(s.files, r.Name))
			if e != nil {
				os.RemoveAll(path)
			}
		}
		if e != nil {
			for _, added := range done {
				_ = s.remove(added)
			}
			return "", e
		}
		done = append(done, r)
	}
	for _, r := range discard {
		if e = s.remove(r); e != nil {
			return "", fmt.Errorf("已放入，旧项目清理失败 · %w", e)
		}
	}
	return entries[0].Name, nil
}
func (s shelfStore) copyInput(ctx context.Context, src, dst string, limit int64) (int64, error) {
	src, e := filepath.Abs(src)
	if e != nil {
		return 0, e
	}
	src, e = filepath.EvalSymlinks(src)
	if e != nil {
		return 0, e
	}
	if under(src, s.base) {
		return 0, errors.New("不能将中转站所在的上级目录放入中转站")
	}
	var bytes int64
	count := 0
	buf := make([]byte, 128<<10)
	e = filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		count++
		if count > 100000 {
			return errShelfFull
		}
		rel, err := filepath.Rel(src, path)
		if err != nil || !filepath.IsLocal(rel) {
			return errors.New("无效的来源目录")
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("中转站不跟随符号链接")
		}
		if info.IsDir() {
			return os.Mkdir(target, 0700)
		}
		if !info.Mode().IsRegular() {
			return errors.New("仅接受普通文件和目录")
		}
		bytes += info.Size()
		if bytes > limit {
			return errShelfFull
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		check, err := f.Stat()
		if err != nil || !os.SameFile(check, info) {
			return errors.New("源文件已变化")
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		n, err := io.CopyBuffer(out, io.LimitReader(cancelReader{ctx, f}, info.Size()+1), buf)
		if err = errors.Join(err, out.Close()); err != nil {
			return err
		}
		if n != info.Size() {
			return errors.New("源文件已变化")
		}
		return os.Chtimes(target, info.ModTime(), info.ModTime())
	})
	return bytes, e
}
