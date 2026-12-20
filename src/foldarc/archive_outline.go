package main

import (
	"archive/tar"
	"archive/zip"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/bodgit/sevenzip"
	"github.com/nwaples/rardecode/v2"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// Cap central-directory reads even for archives with misleading entry counts.
type directoryReader struct {
	ctx  context.Context
	r    io.ReaderAt
	left int64
}

func (r *directoryReader) ReadAt(p []byte, off int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(p)) > r.left {
		return 0, errors.New("目录过大，请双击打开压缩包")
	}
	n, e := r.r.ReadAt(p, off)
	r.left -= int64(n)
	return n, e
}

// IDs are private to this read-only outline. They never address the parent
// book or trigger extraction, file associations, or a shell command.
const outlinePageSize = 48
const maxOutlineNodes = 32768

type outlineNode struct {
	name, modified   string
	parent           int
	folder           bool
	children, ranked []int
	plain, packed    int64
}
type outlineCatalog struct {
	bySize              bool
	nodes               []outlineNode
	dir, offset, picked int
}
type outlineRow struct {
	ID                      int
	Icon, Name, Size, Share string
	Fraction                float64
}
type outlineView struct {
	Dir, Count, Page, Pages, Picked  int
	BySize                           bool
	Total, Path, Title, Detail, Date string
	Rows                             []outlineRow
}

func outlineKind(name string) string {
	if !nestedArchive(name) {
		return ""
	}
	kind := archiveKinds[formatOf(name)]
	if oneOf(kind, "zip 7z rar tar cpio ar iso") || strings.HasPrefix(kind, "tar.") {
		return kind
	}
	return ""
}

// Preview parsers get a bounded read-only section, never a filesystem name.
// Do not probe passwords or extract anything on a single click.
func (d *previewData) archiveDirectory(ctx context.Context, r io.ReaderAt, n int64, kind string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	kind = actualContainer(kind, r)
	budget := int64(32 << 20)
	if kind == "zip" {
		budget = 12 << 20
	}
	src := io.NewSectionReader(&directoryReader{ctx, r, budget}, 0, n)
	files := make([]entry, 0, 128)
	add := func(e entry) bool {
		if len(files) >= maxOutlineNodes {
			d.Note = "仅显示部分目录，双击打开压缩包"
			return false
		}
		files = append(files, e)
		return ctx.Err() == nil
	}
	switch kind {
	case "zip":
		z, err := zip.NewReader(src, n)
		if err != nil {
			return err
		}
		for _, f := range z.File {
			name := f.Name
			if f.NonUTF8 && !utf8.ValidString(name) {
				if s, x := simplifiedchinese.GB18030.NewDecoder().String(name); x == nil {
					name = s
				}
			}
			if !add(entry{name: name, size: int64(f.UncompressedSize64), packed: int64(f.CompressedSize64), dir: f.FileInfo().IsDir(), mod: f.Modified}) {
				break
			}
		}
	case "7z":
		z, err := sevenzip.NewReader(src, n)
		if err != nil {
			return err
		}
		for _, f := range z.File {
			if !add(entry{name: f.Name, size: int64(f.UncompressedSize), packed: -1, dir: f.FileInfo().IsDir(), mod: f.Modified}) {
				break
			}
		}
	case "rar":
		reader, err := rardecode.NewReader(src)
		if err != nil {
			return err
		}
		for {
			h, err := reader.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			if !add(entry{name: h.Name, size: h.UnPackedSize, packed: h.PackedSize, dir: h.IsDir, mod: h.ModificationTime}) {
				break
			}
		}
	case "iso", "cpio", "ar":
		b := book{kind: kind, section: src}
		if err := b.indexContainer(ctx, kind); err != nil {
			return err
		}
		files = b.items
	default:
		if kind != "tar" && !strings.HasPrefix(kind, "tar.") {
			return errors.New("双击打开压缩包")
		}
		var input io.Reader = src
		var limit *io.LimitedReader
		if kind != "tar" {
			decoder, err := streamReader(src, strings.TrimPrefix(kind, "tar."))
			if err != nil {
				return err
			}
			defer decoder.Close()
			limit = &io.LimitedReader{R: cancelReader{ctx, decoder}, N: 64 << 20}
			input = limit
		}
		reader := tar.NewReader(input)
		for {
			h, err := reader.Next()
			if limit != nil && limit.N == 0 {
				d.Note = "仅显示部分目录，双击打开压缩包"
				break
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			if !add(entry{name: h.Name, size: h.Size, packed: -1, dir: h.FileInfo().IsDir(), mod: h.ModTime}) {
				break
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c := &outlineCatalog{nodes: []outlineNode{{folder: true}}, picked: -1}
	type key struct {
		parent int
		name   string
	}
	folders := map[key]int{}
outer:
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := strings.ReplaceAll(f.name, "\\", "/")
		parts := strings.SplitN(name, "/", 66)
		if len(parts) > 65 || len(name) > 4096 || f.packed < -1 || f.size < 0 {
			d.Note = "仅显示部分目录，双击打开压缩包"
			continue
		}
		parent := 0
		for i, part := range parts {
			if part == "" || part == "." {
				continue
			}
			if part == ".." {
				d.Note = "仅显示部分目录，双击打开压缩包"
				continue outer
			}
			k := key{parent, part}
			folder := i < len(parts)-1 || f.dir
			if folder && folders[k] != 0 {
				parent = folders[k]
				continue
			}
			if len(c.nodes) >= maxOutlineNodes {
				d.Note = "仅显示部分目录，双击打开压缩包"
				break outer
			}
			id := len(c.nodes)
			node := outlineNode{parent: parent, folder: folder, name: strings.Map(func(r rune) rune {
				if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
					return '�'
				}
				return r
			}, part)}
			if folder {
				folders[k] = id
			} else {
				node.plain = f.size
				node.packed = f.packed
				if !f.mod.IsZero() {
					node.modified = f.mod.Format("2006-01-02 15:04")
				}
			}
			c.nodes[parent].children = append(c.nodes[parent].children, id)
			c.nodes = append(c.nodes, node)
			parent = id
		}
	}
	// Parents were appended before their children. One reverse pass obtains
	// the uncompressed size of every subtree without reading file contents.
	for id := len(c.nodes) - 1; id > 0; id-- {
		n := &c.nodes[id]
		parent := &c.nodes[n.parent]
		if n.plain > math.MaxInt64-parent.plain {
			return errors.New("目录大小超出范围")
		}
		parent.plain += n.plain
	}
	for _, p := range c.nodes {
		if len(p.children) < 2 {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		slices.SortStableFunc(p.children, func(i, j int) int {
			a, b := &c.nodes[i], &c.nodes[j]
			if a.folder != b.folder {
				if a.folder {
					return -1
				}
				return 1
			}
			return naturalCompare(a.name, b.name)
		})
	}
	d.catalog = c
	d.Kind = "archive"
	d.Outline = c.view()
	return nil
}

// Keep the original natural order intact. Sort at most once per visited
// directory, using the same order for rendering, hit testing and going up.
func (c *outlineCatalog) children(dir int) []int {
	n := &c.nodes[dir]
	if !c.bySize {
		return n.children
	}
	if n.ranked == nil {
		n.ranked = slices.Clone(n.children)
		slices.SortStableFunc(n.ranked, func(i, j int) int {
			return cmp.Compare(c.nodes[j].plain, c.nodes[i].plain)
		})
	}
	return n.ranked
}

func (c *outlineCatalog) view() *outlineView {
	ids := c.children(c.dir)
	total := c.nodes[c.dir].plain
	v := &outlineView{
		BySize: c.bySize, Total: size(total), Dir: c.dir, Count: len(ids), Picked: c.picked,
		Page: c.offset/outlinePageSize + 1, Pages: max(1, (len(ids)+outlinePageSize-1)/outlinePageSize),
	}
	var parts []string
	for i := c.dir; i != 0; i = c.nodes[i].parent {
		parts = append(parts, c.nodes[i].name)
	}
	slices.Reverse(parts)
	v.Path = "/" + strings.Join(parts, " / ")
	for _, id := range ids[c.offset:min(c.offset+outlinePageSize, len(ids))] {
		n := &c.nodes[id]
		r := outlineRow{ID: id, Icon: "dir", Name: shorten(n.name, 100)}
		if !n.folder {
			r.Icon = fileIcon(row{Name: n.name, Type: strings.TrimPrefix(path.Ext(n.name), ".")})
		}
		if !n.folder || c.bySize {
			r.Size = size(n.plain)
		}
		if c.bySize && total > 0 {
			r.Fraction = float64(n.plain) / float64(total)
			r.Share = fmt.Sprintf("%.1f%%", r.Fraction*100)
			if n.plain > 0 && r.Fraction < 0.001 {
				r.Share = "<0.1%"
			}
		}
		v.Rows = append(v.Rows, r)
	}
	if c.picked >= 0 {
		n := &c.nodes[c.picked]
		v.Title = shorten(n.name, 120)
		v.Detail = size(n.plain)
		if n.packed >= 0 {
			v.Detail += "  →  " + size(n.packed)
		}
		v.Date = n.modified
	}
	return v
}

func (a *app) navigateOutline(c command) {
	d := a.peek.data
	if d == nil || d.catalog == nil || !a.v.listing() || a.previewHidden() ||
		c.Text != strconv.FormatUint(d.Serial, 10) {
		return
	}
	z := d.catalog
	ids := z.children(z.dir)
	switch c.Index {
	case -1:
		if z.dir == 0 {
			return
		}
		parent := z.nodes[z.dir].parent
		z.offset = slices.Index(z.children(parent), z.dir) / outlinePageSize * outlinePageSize
		z.dir = parent
	case -2:
		z.dir, z.offset = 0, 0
	case -3:
		if z.offset == 0 {
			return
		}
		z.offset -= outlinePageSize
	case -4:
		if z.offset+outlinePageSize >= len(ids) {
			return
		}
		z.offset += outlinePageSize
	case -5:
		z.bySize = !z.bySize
		z.offset = 0
	default:
		if !slices.Contains(ids[z.offset:min(len(ids), z.offset+outlinePageSize)], c.Index) {
			return
		}
		if !z.nodes[c.Index].folder {
			if z.picked == c.Index {
				z.picked = -1
			} else {
				z.picked = c.Index
			}
			d.Outline = z.view()
			a.v.Preview = d.preview
			return
		}
		z.dir = c.Index
		z.offset = 0
	}
	z.picked = -1
	a.peek.serial++
	d.Serial = a.peek.serial
	d.Outline = z.view()
	a.v.Preview = d.preview
}
