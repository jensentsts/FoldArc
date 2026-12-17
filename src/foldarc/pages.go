package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Pages are 1-based in the UI. Only the displayed page and its neighbours
// are retained, even for documents with thousands of pages.
type pageReader func(context.Context, int) (*frame, error)
type pageSet struct {
	count      int
	read       pageReader
	back, next *frame
	sheets     []string
}

func (d *previewData) usePages(ctx context.Context, n int, read pageReader) bool {
	if n < 1 {
		return false
	}
	f, err := read(ctx, 1)
	if err != nil || f == nil {
		return false
	}
	d.frame = f
	d.Kind = "image"
	d.Page = 1
	d.Pages = n
	d.Note = ""
	d.source = pageSet{count: n, read: read}
	return true
}

// Each occupied region is one page. Skip all regions of the current sheet.
func (d *previewData) adjacentSheet(next bool) int {
	if d == nil || d.Page < 1 || d.Page > len(d.source.sheets) {
		return 0
	}
	names := d.source.sheets
	at, step := d.Page-1, -1
	if next {
		step = 1
	}
	i := at
	for i >= 0 && i < len(names) && names[i] == names[at] {
		i += step
	}
	if i < 0 || i >= len(names) {
		return 0
	}
	for i > 0 && names[i-1] == names[i] {
		i--
	}
	return i + 1
}
func (a *app) jumpPreview(text string) {
	n, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || n < 1 || n > a.v.Preview.Pages {
		a.status("请输入 1 到 "+strconv.Itoa(a.v.Preview.Pages)+" 之间的页码", false)
		return
	}
	a.pagePreview(n - a.v.Preview.Page)
}
func (a *app) pagePreview(step int) {
	d := a.peek.data
	if d == nil || d.source.read == nil || a.v.Preview.Turning || step == 0 || d.Page+step < 1 || d.Page+step > d.source.count {
		return
	}
	if a.peek.stop != nil {
		a.peek.stop()
	}
	ctx, cancel := context.WithCancel(d.options.TempRoot.context(context.Background()))
	a.peek.stop = cancel
	a.v.Preview.Turning = true
	go func() {
		next := *d
		next.Page += step
		if next.Page <= len(next.source.sheets) {
			next.SheetName = next.source.sheets[next.Page-1]
		}
		next.reverse = step == -1 && next.SheetName == d.SheetName
		next.source.back, next.source.next = d.frame, nil
		next.frame = d.source.next
		if step < 0 {
			next.frame = d.source.back
			next.source.back, next.source.next = nil, d.frame
		}
		if step != 1 && step != -1 {
			next.frame, next.source.back, next.source.next = nil, nil, nil
		}
		if next.frame == nil {
			func() {
				defer func() {
					if recover() != nil {
						next.frame = nil
					}
				}()
				next.frame, _ = d.source.read(ctx, next.Page)
			}()
		}
		select {
		case a.update <- func() {
			if ctx.Err() != nil || a.peek.data != d {
				return
			}
			a.v.Preview.Turning = false
			if next.frame == nil {
				a.v.Preview.Note = "预览失败"
				return
			}
			a.peek.serial++
			next.Serial = a.peek.serial
			a.peek.data = &next
			a.v.Preview = next.preview
		}:
		case <-ctx.Done():
		}
	}()
}
func previewExtension(ext string) bool {
	if len(ext) < 1 || len(ext) > 25 || !canChooseEditor("preview."+ext) {
		return false
	}
	for _, c := range ext {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func systemPage(ctx context.Context, raw []byte, ext string, page int) (*frame, int) {
	if runtime.GOOS != "windows" || !previewExtension(ext) || ctx.Err() != nil {
		return nil, 0
	}
	exe, err := os.Executable()
	if err != nil || strings.HasSuffix(exe, ".test.exe") {
		return nil, 0
	}
	if _, err = os.Stat(filepath.Join(filepath.Dir(exe), "core-ui.dll")); err != nil {
		return nil, 0
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	b, err := convertPDF(ctx, raw, exe, "--preview-render", ext, strconv.Itoa(page-1))
	if err != nil || len(b) <= 12 {
		return nil, 0
	}
	num := func(i int) int { return int(binary.LittleEndian.Uint32(b[i:])) }
	count, w, h := num(0), num(4), num(8)
	if count < 1 || count > 1000000 {
		return nil, 0
	}
	if w > 0 && w <= 4096 && h > 0 && h <= 4096 && len(b) == 12+4*w*h {
		return takeDecodedPreview(&image.RGBA{Pix: b[12:], Stride: 4 * w, Rect: image.Rect(0, 0, w, h)}), 1
	}
	im, err := decodePhoto(b[12:])
	if err != nil {
		return nil, 0
	}
	return takeDecodedPreview(im), count
}

func (d *previewData) pdfPages(ctx context.Context, raw []byte) bool {
	if !d.options.DisableSystemPreview {
		if f, n := systemPage(ctx, raw, "pdf", 1); f != nil {
			d.Kind = "image"
			d.frame = f
			d.Page = 1
			d.Pages = n
			d.Note = ""
			d.source = pageSet{count: n, read: func(c context.Context, i int) (*frame, error) {
				next, _ := systemPage(c, raw, "pdf", i)
				if next == nil {
					return popplerPage(c, raw, i)
				}
				return next, nil
			}}
			return true
		}
	}
	if ctx.Err() != nil {
		return false
	}
	n := 1
	if meta, err := convertPDF(ctx, raw, "pdfinfo", "-"); err == nil {
		for _, l := range strings.Split(string(meta), "\n") {
			key, val, ok := strings.Cut(l, ":")
			if ok && key == "Pages" {
				count, _ := strconv.Atoi(strings.TrimSpace(val))
				if count > 0 && count <= 1000000 {
					n = count
				}
				break
			}
		}
	}
	return d.usePages(ctx, n, func(c context.Context, i int) (*frame, error) { return popplerPage(c, raw, i) })
}
func popplerPage(ctx context.Context, raw []byte, page int) (*frame, error) {
	i := strconv.Itoa(page)
	data, err := convertPDF(ctx, raw, "pdftoppm", "-f", i, "-l", i, "-singlefile", "-scale-to", "2048", "-png", "-")
	if err != nil || !bytes.HasPrefix(data, []byte("\x89PNG")) {
		return nil, errors.New("预览失败")
	}
	im, err := decodePhoto(data)
	if err != nil {
		return nil, err
	}
	return takeDecodedPreview(im), nil
}
func (d *previewData) systemThumbnail(ctx context.Context, raw []byte) bool {
	if d.options.DisableSystemPreview || len(raw) == 0 || d.ext == "pdf" || !hasThumbnail(d.ext) {
		return false
	}
	f, _ := systemPage(ctx, raw, d.ext, 1)
	if f == nil {
		return false
	}
	d.frame = f
	d.Kind = "image"
	d.Note = "系统缩略图"
	return true
}
