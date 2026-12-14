package main

import (
	"archive/zip"
	"context"
	"errors"
	"path"
	"slices"
	"strconv"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"io"
	"strings"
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
const zipPageSize = 48
const maxZipNodes = 32768

type zipNode struct {
	name, modified string
	parent         int
	folder         bool
	children       []int
	plain, packed  int64
}
type zipCatalog struct {
	nodes               []zipNode
	dir, offset, picked int
}
type zipRow struct {
	ID               int
	Icon, Name, Size string
}
type zipView struct {
	Dir, Count, Page, Pages, Picked int
	Path, Title, Detail, Date       string
	Rows                            []zipRow
}

func (d *previewData) zipDirectory(ctx context.Context, r io.ReaderAt, n int64) error {
	z, err := zip.NewReader(&directoryReader{ctx, r, 12 << 20}, n)
	if err != nil {
		return err
	}
	c := &zipCatalog{nodes: []zipNode{{folder: true}}, picked: -1}
	type key struct {
		parent int
		name   string
	}
	folders := map[key]int{}
outer:
	for _, f := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := f.Name
		if f.NonUTF8 && !utf8.ValidString(name) {
			if s, x := simplifiedchinese.GB18030.NewDecoder().String(name); x == nil {
				name = s
			}
		}
		name = strings.ReplaceAll(name, "\\", "/")
		parts := strings.SplitN(name, "/", 66)
		if len(parts) > 65 || len(name) > 4096 || f.CompressedSize64 > 1<<63-1 || f.UncompressedSize64 > 1<<63-1 {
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
			folder := i < len(parts)-1 || f.FileInfo().IsDir()
			if folder && folders[k] != 0 {
				parent = folders[k]
				continue
			}
			if len(c.nodes) >= maxZipNodes {
				d.Note = "仅显示部分目录，双击打开压缩包"
				break outer
			}
			id := len(c.nodes)
			node := zipNode{parent: parent, folder: folder, name: strings.Map(func(r rune) rune {
				if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
					return '�'
				}
				return r
			}, part)}
			if folder {
				folders[k] = id
			} else {
				node.plain = int64(f.UncompressedSize64)
				node.packed = int64(f.CompressedSize64)
				if !f.Modified.IsZero() {
					node.modified = f.Modified.Format("2006-01-02 15:04")
				}
			}
			c.nodes[parent].children = append(c.nodes[parent].children, id)
			c.nodes = append(c.nodes, node)
			parent = id
		}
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
	d.Kind = "zip"
	d.Zip = c.view()
	return nil
}
func (c *zipCatalog) view() *zipView {
	ids := c.nodes[c.dir].children
	v := &zipView{Dir: c.dir, Count: len(ids), Picked: c.picked, Page: c.offset/zipPageSize + 1, Pages: (len(ids) + zipPageSize - 1) / zipPageSize}
	var parts []string
	for i := c.dir; i != 0; i = c.nodes[i].parent {
		parts = append(parts, c.nodes[i].name)
	}
	slices.Reverse(parts)
	v.Path = "/" + strings.Join(parts, " / ")
	for _, id := range ids[c.offset:min(c.offset+zipPageSize, len(ids))] {
		n := &c.nodes[id]
		r := zipRow{ID: id, Icon: "dir", Name: shorten(n.name, 100)}
		if !n.folder {
			r.Icon = fileIcon(row{Name: n.name, Type: strings.TrimPrefix(path.Ext(n.name), ".")})
			r.Size = size(n.plain)
		}
		v.Rows = append(v.Rows, r)
	}
	if c.picked >= 0 {
		n := &c.nodes[c.picked]
		v.Title = shorten(n.name, 120)
		v.Detail = size(n.plain) + "  →  " + size(n.packed)
		v.Date = n.modified
	}
	return v
}

func (a *app) navigateZip(c command) {
	d := a.peek.data
	if d == nil || d.catalog == nil || a.v.Screen != "list" || a.cfg.HidePreview ||
		c.Text != strconv.FormatUint(d.Serial, 10) {
		return
	}
	z := d.catalog
	ids := z.nodes[z.dir].children
	switch c.Index {
	case -1, -2:
		if z.dir == 0 {
			return
		}
		parent := z.nodes[z.dir].parent
		z.offset = slices.Index(z.nodes[parent].children, z.dir) / zipPageSize * zipPageSize
		z.dir = parent
		if c.Index == -2 {
			z.dir = 0
			z.offset = 0
		}
	case -3:
		if z.offset == 0 {
			return
		}
		z.offset -= zipPageSize
	case -4:
		if z.offset+zipPageSize >= len(ids) {
			return
		}
		z.offset += zipPageSize
	default:
		if !slices.Contains(ids[z.offset:min(len(ids), z.offset+zipPageSize)], c.Index) {
			return
		}
		if !z.nodes[c.Index].folder {
			if z.picked == c.Index {
				z.picked = -1
			} else {
				z.picked = c.Index
			}
			d.Zip = z.view()
			a.v.Preview = d.preview
			return
		}
		z.dir = c.Index
		z.offset = 0
	}
	z.picked = -1
	a.peek.serial++
	d.Serial = a.peek.serial
	d.Zip = z.view()
	a.v.Preview = d.preview
}
