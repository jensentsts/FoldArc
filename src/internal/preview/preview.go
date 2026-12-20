// Package preview renders bounded, read-only document and CAD views.
// No shell, filesystem associations or archive extraction are required.
package preview

import (
	"context"
	"image"
	"path"
	"strconv"
	"strings"
)

type pageLayout func(context.Context, int, func(int, int) *paper) (*paper, error)

type Document struct {
	ext   string
	Note  string
	Image image.Image
	Pages int
	// SheetNames follows the page order, including repeated regions of one sheet.
	SheetNames []string
	// ReadingText is evaluated only when the user opens the find pane.
	ReadingText func() string
	read        pageLayout
}

func Open(ctx context.Context, ext string, data []byte) *Document {
	if ctx.Err() != nil {
		return nil
	}
	d := &Document{ext: ext}
	if oneOf(ext, EngineeringExtensions) {
		if d.drawing(ctx, data) {
			return d
		}
	} else if ext == "xls" {
		if d.legacySheet(ctx, data) {
			return d
		}
	} else if d.officePages(ctx, data) {
		return d
	}
	return nil
}

func (d *Document) usePages(ctx context.Context, count int, read pageLayout) bool {
	if count <= 0 || ctx.Err() != nil {
		return false
	}
	d.Pages = count
	d.read = read
	return true
}

// Page returns a 1-based page. Standalone drawings expose Image directly.
func (d *Document) Page(ctx context.Context, n int) (image.Image, error) {
	if n < 1 || n > d.Pages || d.read == nil {
		return nil, noPage
	}
	p, err := d.read(ctx, n, sheetPaper)
	if err != nil {
		return nil, err
	}
	return p.finish(), nil
}
func oneOf(v, set string) bool { return v != "" && strings.Contains(" "+set+" ", " "+v+" ") }
func pageNumber(s string) int {
	name := strings.TrimSuffix(path.Base(s), ".xml")
	i := strings.IndexAny(name, "0123456789")
	if i < 0 {
		return 0
	}
	n, _ := strconv.Atoi(name[i:])
	return n
}
func shortCell(s string) string {
	if len(s) <= 180 {
		return s
	}
	i := 0
	for off := range s {
		if i == 180 {
			return s[:off] + "…"
		}
		i++
	}
	return s
}
