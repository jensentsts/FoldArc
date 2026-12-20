package main

import (
	"archive/tar"
	"archive/zip"
	"context"
	"crypto/sha3"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

type addition struct {
	name, file string
	info       os.FileInfo
	// Only editor copies have an expected digest. Check again during the write.
	digest []byte
}
type changes struct {
	drop      map[int]bool
	rename    map[int]string
	add       []addition
	conflicts []string
}

func (b *book) formatForUpdate() string {
	if b == nil || b.nested || b.kind == "folder" || b.encrypted || b.parts != nil {
		return ""
	}
	if (b.kind == "zip" || b.kind == "cbz") && archiveKinds[formatOf(b.file)] == "zip" {
		return "zip"
	}
	k := archiveKinds[b.kind]
	if (k == "tar" || strings.HasPrefix(k, "tar.")) && slices.Contains(createFormats, k) {
		return k
	}
	return ""
}
func canonicalName(n string) (string, error) {
	name, err := safeName(n)
	if err != nil || name == "." || strings.ContainsAny(n, "\n\r") {
		return "", fmt.Errorf("无效的包内路径 %q", n)
	}
	return filepath.ToSlash(name), nil
}
func validLeaf(name string) bool {
	if name == "" || name != strings.TrimSpace(name) || strings.ContainsAny(name, "/\\:*?\"<>|\r\n\t") {
		return false
	}
	clean, e := canonicalName(name)
	return e == nil && clean == name
}
func sameVersion(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
func (b *book) unchanged() error {
	if b.section != nil {
		return nil
	}
	now, e := os.Lstat(b.file)
	if e != nil || !now.Mode().IsRegular() || !sameVersion(now, b.snapshot) {
		return errors.New("原压缩包已被替换或修改，请重新打开")
	}
	return nil
}
func (b *book) rawIDs(selected map[int]bool) map[int]bool {
	ids := (&app{b: b, selection: selected}).selectedIDs()
	if ids == nil {
		return map[int]bool{}
	}
	// The tree coalesces duplicate directory records. Apply edits to all of them.
	dirs := map[string]bool{}
	for i := range selected {
		if b.items[i].dir {
			dirs[path.Clean(b.items[i].name)] = true
		}
	}
	for i := range ids {
		if b.items[i].dir {
			dirs[path.Clean(b.items[i].name)] = true
		}
	}
	if len(dirs) > 0 {
		for i, e := range b.items[:b.tree.raw] {
			if e.dir && dirs[path.Clean(e.name)] {
				ids[i] = true
			}
		}
	}
	return ids
}
func (b *book) renamePlan(id int, leaf string) (changes, error) {
	c := changes{rename: map[int]string{}}
	if id < 0 || id >= len(b.items) || !validLeaf(leaf) {
		return c, errors.New("请输入有效的新名称")
	}
	old, err := canonicalName(b.items[id].name)
	if err != nil {
		return c, err
	}
	dest := path.Join(path.Dir(old), leaf)
	if old == dest {
		return c, errors.New("名称没有变化")
	}
	ids := b.rawIDs(map[int]bool{id: true})
	for i, e := range b.items {
		if ids[i] || i == id {
			continue
		}
		if strings.EqualFold(path.Clean(e.name), dest) {
			return c, errors.New("目标名称已存在，请换一个名称")
		}
	}
	for i := range ids {
		n, err := canonicalName(b.items[i].name)
		if err != nil || n != old && !strings.HasPrefix(n, old+"/") {
			return c, errors.New("包内路径不一致")
		}
		c.rename[i] = dest + strings.TrimPrefix(n, old)
	}
	return c, nil
}
func (b *book) addPlan(ctx context.Context, dir int, files []string) (changes, error) {
	c := changes{drop: map[int]bool{}}
	prefix := ""
	if dir >= 0 {
		if dir >= len(b.items) || !b.items[dir].dir {
			return c, errors.New("目录不可用")
		}
		var err error
		prefix, err = canonicalName(b.items[dir].name)
		if err != nil {
			return c, err
		}
	}
	index := map[string]int{}
	for i, e := range b.items {
		key := strings.ToLower(path.Clean(e.name))
		if old, ok := index[key]; ok && (!e.dir || !b.items[old].dir || path.Clean(e.name) != path.Clean(b.items[old].name)) {
			index[key] = -1
		} else if !ok {
			index[key] = i
		}
	}
	seen := map[string]bool{}
	for _, src := range files {
		file, err := filepath.Abs(src)
		if err != nil || filepath.Dir(file) == file {
			return c, errors.New("请选择具体文件或文件夹")
		}
		err = filepath.Walk(file, func(f string, fi os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if err = ctx.Err(); err != nil {
				return err
			}
			if fi.IsDir() && isAlbumCache(f) {
				return filepath.SkipDir
			}
			if !fi.Mode().IsRegular() && !fi.IsDir() {
				return fmt.Errorf("不能添加链接或特殊文件 %s", f)
			}
			if os.SameFile(fi, b.snapshot) {
				return errors.New("不能将压缩包添加到自身")
			}
			rel, err := filepath.Rel(filepath.Dir(file), f)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if strings.Contains(rel, "\\") {
				return errors.New("文件名包含反斜杠")
			}
			name, err := canonicalName(path.Join(prefix, rel))
			if err != nil {
				return err
			}
			key := strings.ToLower(name)
			if seen[key] {
				return fmt.Errorf("同名来源 %s", name)
			}
			seen[key] = true
			if id, ok := index[key]; ok {
				if id < 0 || b.items[id].dir != fi.IsDir() || path.Clean(b.items[id].name) != name {
					return fmt.Errorf("文件名或目录冲突 %s", name)
				}
				if fi.IsDir() {
					return nil
				}
				c.conflicts = append(c.conflicts, name)
				c.drop[id] = true
			}
			c.add = append(c.add, addition{name: name, file: f, info: fi})
			if len(c.add) > maxEntries {
				return errors.New("条目过多")
			}
			return nil
		})
		if err != nil {
			return c, err
		}
	}
	if len(c.add) == 0 {
		return c, errors.New("没有需要添加的文件")
	}
	return c, nil
}

// Keep Unicode path and ZIP64 overrides from reintroducing an old name or
// old size. The ZIP writer supplies fresh ZIP64 metadata where necessary.
func cleanExtras(data []byte, renamed bool) []byte {
	var out []byte
	for len(data) >= 4 {
		id, n := binary.LittleEndian.Uint16(data), int(binary.LittleEndian.Uint16(data[2:]))+4
		if n > len(data) {
			break
		}
		if id != 1 && (!renamed || id != 0x7075) {
			out = append(out, data[:n]...)
		}
		data = data[n:]
	}
	return out
}
func (c changes) newName(i int, e entry) string {
	name, ok := c.rename[i]
	if !ok {
		return e.name
	}
	if e.dir {
		return name + "/"
	}
	return name
}
func (c changes) writeZIP(ctx context.Context, b *book, w *zip.Writer, m *meter) error {
	if err := w.SetComment(b.rawZIP.Comment); err != nil {
		return err
	}
	for i, z := range b.rawZIP.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if c.drop[i] {
			continue
		}
		h := z.FileHeader
		_, renamed := c.rename[i]
		if renamed {
			h.Name = c.newName(i, b.items[i])
			h.NonUTF8 = false
			h.Flags |= 0x800
		}
		h.Extra = cleanExtras(h.Extra, renamed)
		// Deflated empty directories can have a non-zero compressed size.
		// Go's directory writer accepts only an empty body.
		if strings.HasSuffix(h.Name, "/") {
			if h.UncompressedSize64 != 0 {
				return errors.New("目录条目包含数据")
			}
			h.Method = zip.Store
			h.Flags &^= 8
			h.CompressedSize = 0
			h.CompressedSize64 = 0
			h.CRC32 = 0
			if _, err := w.CreateRaw(&h); err != nil {
				return err
			}
			continue
		}
		r, err := z.OpenRaw()
		if err != nil {
			return err
		}
		out, err := w.CreateRaw(&h)
		if err != nil {
			return err
		}
		if err = m.copy(out, r, entry{name: h.Name, size: int64(h.CompressedSize64)}); err != nil {
			return err
		}
	}
	return nil
}
func (c changes) writeTAR(ctx context.Context, b *book, w *tar.Writer, m *meter) error {
	count := 0
	err := b.readTar(ctx, func(i int, e entry, r io.Reader, h *tar.Header) error {
		if i >= b.tree.raw || strings.ReplaceAll(e.name, "\\", "/") != b.items[i].name || (!e.dir && b.items[i].size != e.size) {
			return errors.New("原压缩包已改变")
		}
		count++
		if c.drop[i] {
			return nil
		}
		if _, ok := c.rename[i]; ok {
			h.Name = c.newName(i, e)
			delete(h.PAXRecords, "path")
			h.Format = tar.FormatUnknown
		}
		if err := w.WriteHeader(h); err != nil {
			return err
		}
		if e.dir {
			return nil
		}
		return m.copy(w, r, e)
	})
	if err == nil && count != b.tree.raw {
		return io.ErrUnexpectedEOF
	}
	return err
}
func (in addition) write(m *meter, zw *zip.Writer, tw *tar.Writer) error {
	name := in.name
	fi, err := os.Lstat(in.file)
	if err != nil {
		return err
	}
	if !sameVersion(fi, in.info) || (!fi.IsDir() && !fi.Mode().IsRegular()) {
		return fmt.Errorf("来源已更改 %s", name)
	}
	if fi.IsDir() {
		name += "/"
	}
	var w io.Writer
	if zw != nil {
		h, e := zip.FileInfoHeader(fi)
		if e != nil {
			return e
		}
		h.Name = name
		if !fi.IsDir() {
			h.Method = zip.Deflate
		}
		w, err = zw.CreateHeader(h)
	} else {
		h, e := tar.FileInfoHeader(fi, "")
		if e != nil {
			return e
		}
		h.Name = name
		w = tw
		err = tw.WriteHeader(h)
	}
	if err != nil || fi.IsDir() {
		return err
	}
	f, err := os.Open(in.file)
	if err != nil {
		return err
	}
	defer f.Close()
	if actual, e := f.Stat(); e != nil || !sameVersion(actual, fi) {
		return fmt.Errorf("来源已更改 %s", name)
	}
	sum := sha3.New256()
	if in.digest != nil {
		w = io.MultiWriter(w, sum)
	}
	if err = m.copy(w, f, entry{name: name, size: fi.Size()}); err != nil {
		return err
	}
	actual, err := os.Lstat(in.file)
	if err != nil || !sameVersion(actual, fi) || in.digest != nil && !slices.Equal(in.digest, sum.Sum(nil)) {
		return fmt.Errorf("文件仍在修改，请保存后重试 %s", name)
	}
	return nil
}

func (c changes) write(ctx context.Context, b *book, out *os.File, kind string, notify progress) (err error) {
	m := &meter{ctx: ctx, notify: notify}
	var expanded int64
	for i, e := range b.items[:b.tree.raw] {
		if c.drop[i] {
			continue
		}
		if !rootMarker(e) {
			if _, x := canonicalName(c.newName(i, e)); x != nil {
				return x
			}
		}
		if !e.dir {
			expanded += e.size
		}
		if kind == "zip" && b.rawZIP != nil && !b.encrypted {
			m.total += e.packed
		} else if !e.dir {
			m.total += e.size
		}
	}
	for _, in := range c.add {
		if _, x := canonicalName(in.name); x != nil {
			return x
		}
		if !in.info.IsDir() {
			if in.info.Size() > maxExpand-expanded {
				return errors.New("展开大小超过限制")
			}
			expanded += in.info.Size()
			m.total += in.info.Size()
		}
	}
	if expanded > maxExpand {
		return errors.New("展开大小超过限制")
	}
	var zw *zip.Writer
	var tw *tar.Writer
	if kind == "zip" {
		zw = zip.NewWriter(out)
		defer func() { err = errors.Join(err, zw.Close()) }()
		if b.rawZIP != nil && !b.encrypted {
			err = c.writeZIP(ctx, b, zw, m)
		} else {
			// Read-only input formats may only be converted into a separate ZIP.
			ids := map[int]bool{}
			for i := 0; i < b.tree.raw; i++ {
				if !c.drop[i] {
					ids[i] = true
				}
			}
			err = b.each(ctx, ids, func(i int, e entry, r io.Reader) error {
				name := c.newName(i, e)
				h := &zip.FileHeader{Name: name, Modified: e.mod, Method: zip.Deflate}
				if e.dir {
					h.Name = strings.TrimSuffix(name, "/") + "/"
					h.Method = zip.Store
				}
				w, x := zw.CreateHeader(h)
				if x != nil || e.dir {
					return x
				}
				return m.copy(w, r, e)
			})
		}
	} else {
		enc, e := streamWriter(out, strings.TrimPrefix(kind, "tar."), "normal")
		if e != nil {
			return e
		}
		if enc != nil {
			defer func() { err = errors.Join(err, enc.Close()) }()
			tw = tar.NewWriter(enc)
		} else {
			tw = tar.NewWriter(out)
		}
		defer func() { err = errors.Join(err, tw.Close()) }()
		err = c.writeTAR(ctx, b, tw, m)
	}
	if err != nil {
		return err
	}
	for _, in := range c.add {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err = in.write(m, zw, tw); err != nil {
			return err
		}
	}
	return nil
}

// Build, reopen and check the replacement in the destination directory. No
// change is published until the final rename. Save-as never overwrites a file.
func (c changes) commit(ctx context.Context, b *book, dest string, notify progress) (*book, error) {
	if b == nil || b.tree == nil || b.kind == "folder" || len(c.add)+len(c.rename)+len(c.drop) == 0 {
		return nil, errors.New("没有可保存的改动")
	}
	if err := b.unchanged(); err != nil {
		return nil, err
	}
	replace := dest == b.file
	kind := b.formatForUpdate()
	ext := b.kind
	if kind == "" {
		if replace {
			return nil, errors.New("此格式仅支持另存为 ZIP")
		}
		kind, ext = "zip", "zip"
	}
	if !replace {
		if formatOf(dest) != ext {
			return nil, fmt.Errorf("请另存为 .%s", ext)
		}
		if _, err := os.Lstat(dest); !os.IsNotExist(err) {
			return nil, errors.New("目标文件已存在，请换一个名称")
		}
	}
	count := b.tree.raw - len(c.drop) + len(c.add)
	if count < 0 || count > maxEntries {
		return nil, errors.New("条目数量异常")
	}
	stage, err := os.CreateTemp(filepath.Dir(dest), ".foldarc-*."+ext)
	if err != nil {
		return nil, err
	}
	tmp := stage.Name()
	defer os.Remove(tmp)
	err = c.write(ctx, b, stage, kind, notify)
	if err == nil && replace {
		err = stage.Chmod(b.snapshot.Mode().Perm())
	}
	if err == nil {
		err = stage.Sync()
	}
	if err = errors.Join(err, stage.Close()); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	ready, err := openBook(ctx, tmp, "")
	if err != nil {
		return nil, err
	}
	if len(ready.items) != count {
		ready.Close()
		return nil, errors.New("新压缩包条目校验失败")
	}
	n := 0
	for i, e := range b.items[:b.tree.raw] {
		if c.drop[i] {
			continue
		}
		item := ready.items[n]
		n++
		if path.Clean(item.name) != path.Clean(c.newName(i, e)) || item.dir != e.dir || !e.dir && item.size != e.size {
			ready.Close()
			return nil, errors.New("新压缩包目录校验失败")
		}
	}
	for _, f := range c.add {
		item := ready.items[n]
		n++
		if path.Clean(item.name) != f.name || item.dir != f.info.IsDir() || !item.dir && item.size != f.info.Size() {
			ready.Close()
			return nil, errors.New("新增文件校验失败")
		}
	}
	if err = ready.buildTree(ctx); err == nil {
		err = b.unchanged()
	}
	for _, in := range c.add {
		if err == nil && in.digest != nil {
			if !in.matches(ctx) {
				err = errors.New("文件仍在修改，请保存后重试")
			}
		}
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = publishVerified(ctx, ready, dest, b, replace)
	}
	if err != nil {
		ready.Close()
		return nil, err
	}
	ready.file = dest
	// A rename preserves the verified file identity. Never adopt the identity of another file placed at dest.
	return ready, nil
}

func publishVerified(ctx context.Context, ready *book, dest string, b *book, replace bool) error {

	// Win32 rejects replacement of a destination open even for reading.
	// Suspend only our reader during publication and restore it on failure.
	suspend := runtime.GOOS == "windows" && replace && b.source != nil
	if suspend {
		_ = b.source.Close()
	}
	err := publishStaged(ctx, func() error {
		// The indexer may have released its handle at the same time that
		// another writer replaced either file. Never adopt the new version.
		if err := ready.unchanged(); err != nil {
			return err
		}
		if replace {
			if err := b.unchanged(); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return publishFile(ready.file, dest, replace)
	})
	if err != nil && suspend {
		if f, e := openArchiveFile(b.file); e == nil {
			if current, check := f.Stat(); check == nil && sameVersion(current, b.snapshot) {
				b.source.File = f
			} else {
				_ = f.Close()
			}
		} else {
			err = errors.Join(err, e)
		}
	}

	return err
}
