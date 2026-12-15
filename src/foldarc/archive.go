package main

import (
	"archive/tar"
	"archive/zip"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	securezip "github.com/yeka/zip"
)

type progress func(done, total int64, name string)
type meter struct {
	ctx         context.Context
	notify      progress
	done, total int64
	last        time.Time
	buf         []byte
}

func (m *meter) copy(dst io.Writer, src io.Reader, e entry) error {
	if m.buf == nil {
		m.buf = make([]byte, 256<<10)
	}
	var n int64
	for {
		if err := m.ctx.Err(); err != nil {
			return err
		}
		count, err := src.Read(m.buf)
		if count > 0 {
			n += int64(count)
			if n > e.size {
				return fmt.Errorf("大小与目录不符 %s", e.name)
			}
			if w, ex := dst.Write(m.buf[:count]); ex != nil {
				return ex
			} else if w != count {
				return io.ErrShortWrite
			}
			m.done += int64(count)
			if m.notify != nil && time.Since(m.last) > 80*time.Millisecond {
				m.notify(m.done, m.total, e.name)
				m.last = time.Now()
			}
		}
		if err == io.EOF {
			if n != e.size {
				return io.ErrUnexpectedEOF
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Treat a separator-only directory header as the archive root. This applies
// only to directory metadata, never to rooted file paths or parent segments.
func rootMarker(e entry) bool {
	return e.dir && strings.Trim(e.name, "/") == ""
}

func safeName(name string) (string, error) {
	n := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(n, "/") || strings.ContainsAny(n, ":\x00") {
		return "", fmt.Errorf("不安全的路径 %q", name)
	}
	for _, s := range strings.Split(n, "/") {
		if s == ".." || s != "." && strings.TrimRight(s, ". ") != s {
			return "", fmt.Errorf("非法路径分量 %q", s)
		}
	}
	return filepath.Localize(path.Clean(n))
}

// A fresh root and exclusive files keep existing data safe, even on failure.
func (b *book) unpack(ctx context.Context, out string, ids map[int]bool, gallery bool, notify progress) (err error) {
	return b.unpackTo(ctx, out, ids, gallery, notify, "")
}
func (b *book) unpackTo(ctx context.Context, out string, ids map[int]bool, gallery bool, notify progress, strip string) (err error) {
	m := meter{ctx: ctx, notify: notify}
	names := map[int]string{}
	if gallery {
		if len(b.photos) == 0 {
			return errors.New("没有图片")
		}
		ids = map[int]bool{}
		for pos, i := range b.photos {
			ids[i] = true
			name := path.Base(b.items[i].name)
			if _, ex := safeName(name); ex != nil || len(name) > 160 {
				name = "image" + path.Ext(name)
			}
			names[i] = fmt.Sprintf("%07d_%s", pos+1, name)
		}
	}
	for i, e := range b.items {
		if (ids == nil || ids[i]) && !e.dir {
			m.total += e.size
		}
	}
	if m.total > maxExpand || gallery && m.total > maxGallery {
		return errors.New("超出单次展开上限（解压 64 GiB，外部相册 8 GiB）")
	}
	var root *os.Root
	if out != "" {
		if err = os.Mkdir(out, 0700); err != nil {
			return fmt.Errorf("须使用新目录，%w", err)
		}
		defer func() {
			if err != nil {
				os.RemoveAll(out)
			}
		}()
		root, err = os.OpenRoot(out)
		if err != nil {
			return err
		}
		defer root.Close()
	}
	return b.each(ctx, ids, func(i int, e entry, r io.Reader) error {
		if root == nil {
			if e.dir {
				return nil
			}
			return m.copy(io.Discard, r, e)
		}
		if rootMarker(e) {
			return nil
		}
		name := e.name
		if gallery {
			name = names[i]
		}
		rel, ex := safeName(name)
		if ex != nil {
			return ex
		}
		if strip != "" {
			if e.dir && (rel == "." || rel == strip) {
				return nil
			}
			var ok bool
			rel, ok = strings.CutPrefix(rel, strip+string(filepath.Separator))
			if !ok || !filepath.IsLocal(rel) {
				return errors.New("解压路径超出预期目录")
			}
		}
		if e.dir {
			return root.MkdirAll(rel, 0755)
		}
		if ex = root.MkdirAll(filepath.Dir(rel), 0755); ex != nil {
			return ex
		}
		f, ex := root.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if ex != nil {
			return ex
		}
		ex = m.copy(f, r, e)
		closeErr := f.Close()
		if ex != nil {
			return ex
		}
		if !e.mod.IsZero() {
			_ = root.Chtimes(rel, e.mod, e.mod)
		}
		return closeErr
	})
}
func unused(p string) string {
	return unusedWithSuffix(p, filepath.Ext(p))
}
func unusedWithSuffix(p, ext string) string {
	for i := 1; i < 10000; i++ {
		n := p
		if i > 1 {
			n = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(p, ext), i, ext)
		}
		if _, err := os.Lstat(n); err != nil {
			return n
		}
	}
	return p
}
func stem(file string) string {
	n, _ := volumeNumber(filepath.Base(file))
	if ext := formatOf(n); ext != "" {
		n = n[:len(n)-len(ext)-1]
	}
	if strings.Trim(n, ". ") == "" {
		n = "解压文件"
	}
	return n
}
func zipLevel(mode string) int {
	switch mode {
	case "fast":
		return flate.BestSpeed
	case "max":
		return flate.BestCompression
	}
	return flate.DefaultCompression
}
func pack(ctx context.Context, files []string, out, mode string, notify progress) error {
	return packWithPassword(ctx, files, out, mode, "", notify)
}
func packWithPassword(ctx context.Context, files []string, out, mode, pw string, notify progress) (err error) {
	return packVolumes(ctx, files, out, mode, pw, 0, notify)
}

type packInput struct {
	p, name string
	info    os.FileInfo
}

func (in packInput) copyTo(m *meter, w io.Writer) error {
	f, err := os.Open(in.p)
	if err != nil {
		return err
	}
	defer f.Close()
	return m.copy(w, f, entry{name: in.name, size: in.info.Size()})
}

func packVolumes(ctx context.Context, files []string, out, mode, pw string, limit int64, notify progress) error {
	return packNamedVolumes(ctx, files, out, mode, pw, limit, notify, nil)
}
func packNamedVolumes(ctx context.Context, files []string, out, mode, pw string, limit int64, notify progress, names draftNames) (err error) {
	if len(files) == 0 {
		return errors.New("请添加文件或目录")
	}
	kind := formatOf(out)
	if pw != "" && kind != "zip" && kind != "cbz" {
		return errors.New("加密仅支持 ZIP / CBZ，请更换格式或清空密码")
	}
	if kind != "zip" && kind != "cbz" {
		kind = archiveKinds[kind]
		if kind == "zip" {
			return errors.New("文档包仅支持读取")
		}
	}
	if !slices.Contains(createFormats, kind) {
		return errors.New("无法新建此格式，请选择支持的扩展名")
	}
	single := singleFormat(kind)
	if single {
		if len(files) != 1 {
			return errors.New("此格式只能压缩一个普通文件，多文件请选 TAR 或 ZIP")
		}
		info, x := os.Lstat(files[0])
		if x != nil {
			return x
		}
		if !info.Mode().IsRegular() {
			return errors.New("压缩目录请选 TAR 或 ZIP 格式")
		}
	}
	var list []packInput
	m := meter{ctx: ctx, notify: notify}
	seen := map[string]bool{}
	for _, p := range files {
		aliases := names[p]
		p, err = filepath.Abs(p)
		if err != nil {
			return err
		}
		if filepath.Dir(p) == p {
			return errors.New("请选择具体文件夹")
		}
		err = filepath.Walk(p, func(f string, info os.FileInfo, x error) error {
			if x != nil {
				return x
			}
			if x = ctx.Err(); x != nil {
				return x
			}
			if info.IsDir() && isAlbumCache(f) {
				if f == p {
					return errors.New("不能将外部相册缓存作为压缩来源")
				}
				return filepath.SkipDir
			}
			if !info.Mode().IsRegular() && !info.IsDir() {
				return fmt.Errorf("不能添加链接或特殊文件 %s", f)
			}
			n, x := filepath.Rel(filepath.Dir(p), f)
			if x != nil {
				return x
			}
			if len(aliases) != 0 {
				n = draftMemberName(n, aliases)
			}
			n = filepath.ToSlash(n)
			if _, x = safeName(n); x != nil || strings.Contains(n, "\\") {
				return fmt.Errorf("无法跨平台保存 %q", n)
			}
			key := strings.ToLower(n)
			if seen[key] {
				return fmt.Errorf("同名条目 %s", n)
			}
			seen[key] = true
			if pw != "" && info.Size() > 120<<20 {
				return errors.New("本版加密 ZIP 每个源文件不能超过 120 MiB")
			}
			if info.IsDir() {
				n += "/"
			} else {
				m.total += info.Size()
			}
			list = append(list, packInput{f, n, info})
			if len(list) > maxEntries {
				return errors.New("条目过多")
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	f, finish, err := archiveOutput(ctx, out, limit)
	if err != nil {
		return err
	}
	defer func() { err = finish(err) }()
	switch kind {
	case "7z":
		return write7z(f, list, mode, &m)
	case "rar":
		if mode == "rar-compress" {
			return compressRAR(f, list, &m)
		}
		return writeRAR(f, list, &m)
	case "iso":
		return writeISO(f, list, &m)
	}
	var az *securezip.Writer
	var zw *zip.Writer
	var tw *tar.Writer
	var enc io.WriteCloser
	if pw != "" {
		az = securezip.NewWriter(f)
	} else if kind == "zip" || kind == "cbz" {
		zw = zip.NewWriter(f)
		if mode == "fast" || mode == "max" {
			var reused *flate.Writer
			zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
				if reused == nil {
					v, x := flate.NewWriter(w, zipLevel(mode))
					reused = v
					return v, x
				}
				reused.Reset(w)
				return reused, nil
			})
		}
	} else {
		if kind == "sz" && list[0].info.Size() == 0 {
			// The buffered Snappy writer emits no header for an empty input.
			_, err = io.WriteString(f, "\xff\x06\x00\x00sNaPpY")
			return err
		}
		enc, err = streamWriter(f, strings.TrimPrefix(kind, "tar."), mode)
		if err != nil {
			return err
		}
		if enc != nil {
			// Finish or release the stream before the file closes, including
			// canceled copies with outstanding Zstandard worker blocks.
			defer func() {
				if closeErr := enc.Close(); err == nil {
					err = closeErr
				}
			}()
		}
		if single {
			src, x := os.Open(list[0].p)
			if x != nil {
				return x
			}
			defer src.Close()
			return m.copy(enc, src, entry{name: list[0].name, size: list[0].info.Size()})
		}
		if enc != nil {
			tw = tar.NewWriter(enc)
		} else {
			tw = tar.NewWriter(f)
		}
	}
	for _, in := range list {
		if err = ctx.Err(); err != nil {
			return err
		}
		var w io.Writer
		if az != nil {
			h, x := securezip.FileInfoHeader(in.info)
			if x != nil {
				return x
			}
			h.Name = in.name
			h.Flags |= 0x800
			if !in.info.IsDir() {
				h.Method = securezip.Deflate
				h.SetPassword(pw)
				h.SetEncryptionMethod(securezip.AES256Encryption)
			}
			w, err = az.CreateHeader(h)
		} else if zw != nil {
			h, x := zip.FileInfoHeader(in.info)
			if x != nil {
				return x
			}
			h.Name = in.name
			if !in.info.IsDir() && mode != "store" {
				h.Method = zip.Deflate
				if mode != "max" {
					switch strings.ToLower(path.Ext(in.name)) {
					case ".jpg", ".jpeg", ".webp", ".mp4", ".zip", ".rar", ".7z", ".png", ".gif", ".mkv", ".mp3", ".gz", ".zst":
						h.Method = zip.Store
					}
				}
			}
			w, err = zw.CreateHeader(h)
		} else {
			h, x := tar.FileInfoHeader(in.info, "")
			if x != nil {
				return x
			}
			h.Name = in.name
			h.Uid = 0
			h.Gid = 0
			h.Uname = ""
			h.Gname = ""
			err = tw.WriteHeader(h)
			w = tw
		}
		if err != nil {
			return err
		}
		if in.info.IsDir() {
			continue
		}
		if x := in.copyTo(&m, w); x != nil {
			return x
		}
	}
	if az != nil {
		return az.Close()
	}
	if zw != nil {
		return zw.Close()
	}
	return tw.Close()
}
