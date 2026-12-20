package preview

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"image"
	"image/color"
	"image/draw"
	"io"
	"math"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Keep a read-only handle for the lifetime of the cached face. ReaderAt
// avoids loading an entire collection to render a few glyphs.
var pageFont = sync.OnceValue(func() *opentype.Font {
	for _, file := range documentFonts() {
		stream, err := os.Open(file)
		if err != nil {
			continue
		}
		if fc, err := opentype.ParseCollectionReaderAt(stream); err == nil {
			if f, err := fc.Font(0); err == nil {
				return f
			}
		}
		stream.Close()
	}
	return nil
})

type paper struct {
	*image.RGBA
	Rect     image.Rectangle
	commands *Drawing
	faces    map[int]font.Face
}

var textInk = color.RGBA{31, 45, 64, 255}
var gridInk = color.RGBA{212, 222, 233, 255}

func sheetPaper(w, h int) *paper {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Rect, image.White, image.Point{}, draw.Src)
	return &paper{RGBA: img, Rect: img.Rect, faces: map[int]font.Face{}}
}
func (p *paper) finish() image.Image {
	for _, f := range p.faces {
		f.Close()
	}
	return p.RGBA
}
func (p *paper) box(r image.Rectangle, fill, edge color.RGBA) {
	r = r.Intersect(p.Rect)
	if r.Empty() {
		return
	}
	if fill.A > 0 {
		p.fill(r, fill)
	}
	if edge.A == 0 {
		return
	}
	a, b := r.Min, r.Max.Sub(image.Pt(1, 1))
	for _, r := range []image.Rectangle{image.Rect(a.X, a.Y, b.X, a.Y+2), image.Rect(a.X, a.Y, a.X+2, b.Y), image.Rect(b.X-1, a.Y, b.X+1, b.Y), image.Rect(a.X, b.Y-1, b.X, b.Y+1)} {
		p.fill(r, edge)
	}
}
func (p *paper) words(r image.Rectangle, s string, pt int, c color.RGBA) {
	r = r.Intersect(p.Rect)
	if r.Empty() || s == "" {
		return
	}
	pt = min(84, max(12, pt))
	if p.commands != nil {
		p.commands.add(len(s), "text", bounds(r), rgbCode(c), pt, false, s)
		return
	}
	f := p.faces[pt]
	if f == nil && pageFont() == nil {
		f = basicfont.Face7x13
	}
	if f == nil {
		f, _ = opentype.NewFace(pageFont(), &opentype.FaceOptions{Size: float64(pt), DPI: 72})
		p.faces[pt] = f
	}
	d := font.Drawer{Dst: p.SubImage(r).(draw.Image), Src: image.NewUniform(c), Face: f}
	x, y := r.Min.X, r.Min.Y+pt
	for _, ch := range s {
		n, _ := f.GlyphAdvance(ch)
		if x+n.Ceil() > r.Max.X || ch == '\n' {
			x = r.Min.X
			y += pt * 5 / 4
		}
		if y > r.Max.Y {
			break
		}
		if ch == '\n' {
			continue
		}
		d.Dot = fixed.P(x, y)
		d.DrawString(string(ch))
		x += n.Ceil()
	}
}

type officeParts map[string]*zip.File

func (parts officeParts) get(name string, limit uint64) []byte {
	f := parts[path.Clean(name)]
	if f == nil || f.UncompressedSize64 > limit {
		return nil
	}
	r, err := f.Open()
	if err != nil {
		return nil
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil || uint64(len(b)) > limit {
		return nil
	}
	return b
}
func attr(e xml.StartElement, key string) string {
	for _, a := range e.Attr {
		if a.Name.Local == key {
			return a.Value
		}
	}
	return ""
}
func elements(b []byte, fn func(xml.StartElement, *xml.Decoder) bool) {
	d := xml.NewDecoder(bytes.NewReader(b))
	for n := 0; n < 600000; n++ {
		t, err := d.Token()
		if err != nil {
			return
		}
		if e, ok := t.(xml.StartElement); ok && !fn(e, d) {
			return
		}
	}
}
func textOf(e xml.StartElement, d *xml.Decoder) string {
	var s string
	_ = d.DecodeElement(&s, &e)
	return s
}
func (parts officeParts) links(part string) map[string]string {
	refs := map[string]string{}
	elements(parts.get(path.Join(path.Dir(part), "_rels", path.Base(part)+".rels"), 1<<20), func(e xml.StartElement, _ *xml.Decoder) bool {
		if e.Name.Local == "Relationship" && attr(e, "TargetMode") != "External" {
			name := attr(e, "Target")
			if strings.HasPrefix(name, "/") {
				name = strings.TrimPrefix(name, "/")
			} else {
				name = path.Join(path.Dir(part), name)
			}
			if parts[name] != nil {
				refs[attr(e, "Id")] = name
			}
		}
		return len(refs) < 4096
	})
	return refs
}

var officeName = regexp.MustCompile(`^(ppt/slides/slide|xl/worksheets/sheet|visio/pages/page)[0-9]+\.xml$`)
var noPage = errors.New("预览失败")

func (d *Document) officePages(ctx context.Context, raw []byte) bool {
	if !oneOf(d.ext, "docx docm dotx pptx pptm ppsx potx xlsx xlsm xltx xltm vsdx vsdm") {
		return false
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(z.File) > 24000 {
		return false
	}
	parts := officeParts{}
	var pages []string
	prefix, manifest := "ppt/", "ppt/presentation.xml"
	if strings.HasPrefix(d.ext, "xl") {
		prefix, manifest = "xl/", "xl/workbook.xml"
	} else if strings.HasPrefix(d.ext, "vs") {
		prefix, manifest = "visio/", "visio/pages/pages.xml"
	}
	for _, f := range z.File {
		parts[f.Name] = f
		if strings.HasPrefix(f.Name, prefix) && officeName.MatchString(f.Name) {
			pages = append(pages, f.Name)
		}
	}
	if oneOf(d.ext, "docx docm dotx") {
		return d.wordPages(ctx, parts)
	}
	if len(pages) == 0 {
		return false
	}
	slices.SortFunc(pages, func(a, b string) int {
		if a == b {
			return 0
		}
		if pageNumber(a) < pageNumber(b) {
			return -1
		}
		return 1
	})
	links := parts.links(manifest)
	var order []string
	titles := map[string]string{}
	w, h := 12192000., 6858000.
	elements(parts.get(manifest, 2<<20), func(e xml.StartElement, _ *xml.Decoder) bool {
		if e.Name.Local == "sldSz" {
			if u, v := decimal(attr(e, "cx")), decimal(attr(e, "cy")); u > 0 && v > 0 {
				w, h = u, v
			}
		}
		if e.Name.Local == "sldId" || e.Name.Local == "sheet" || e.Name.Local == "Rel" {
			for _, a := range e.Attr {
				if a.Name.Local == "id" && officeName.MatchString(links[a.Value]) {
					part := links[a.Value]
					order = append(order, part)
					titles[part] = attr(e, "name")
				}
			}
		}
		return len(order) <= len(pages)
	})
	if len(order) > 0 && len(order) <= len(pages) {
		pages = order
	}
	if prefix == "xl/" {
		return d.spreadsheets(ctx, parts, pages, titles)
	}
	ok := d.usePages(ctx, len(pages), func(c context.Context, i int, canvas func(int, int) *paper) (*paper, error) {
		if c.Err() != nil {
			return nil, c.Err()
		}
		part := pages[i-1]
		b := parts.get(part, 6<<20)
		if len(b) == 0 {
			return nil, noPage
		}
		if prefix == "visio/" {
			return visioPage(b, canvas)
		}
		return parts.slide(c, part, b, w, h, canvas)
	})
	if ok {
		d.Note = "简化预览 · 用默认应用查看原版"
	}
	return ok
}
func rgb(s string, fallback color.RGBA) color.RGBA {
	if len(s) != 6 {
		return fallback
	}
	v, err := strconv.ParseUint(s, 16, 24)
	if err != nil {
		return fallback
	}
	return color.RGBA{byte(v >> 16), byte(v >> 8), byte(v), 255}
}
func (parts officeParts) slide(ctx context.Context, part string, b []byte, w, h float64, canvas func(int, int) *paper) (*paper, error) {
	scale := 1800 / max(w, h)
	p := canvas(max(64, int(w*scale)), max(64, int(h*scale)))
	refs := parts.links(part)
	count := 0
	pixels := 0
	charts := 0
	fallback := 48
	elements(b, func(e xml.StartElement, dec *xml.Decoder) bool {
		switch e.Name.Local {
		case "sp", "pic", "cxnSp", "graphicFrame":
		default:
			return true
		}
		count++
		var body strings.Builder
		var pic, placeholder, geom, chart string
		var table [][]string
		var x, y, cx, cy, pt int
		fill, stroke, ink := color.RGBA{}, color.RGBA{}, textInk
		mode := ""
		for {
			token, err := dec.Token()
			if err != nil {
				return false
			}
			switch t := token.(type) {
			case xml.StartElement:
				coord := func(k string) int { return int(decimal(attr(t, k)) * scale) }
				switch t.Name.Local {
				case "off":
					x, y = coord("x"), coord("y")
				case "ext":
					if attr(t, "cx") != "" {
						cx, cy = coord("cx"), coord("cy")
					}
				case "ph":
					placeholder = attr(t, "type")
				case "chart":
					chart = refs[attr(t, "id")]
				case "tr":
					if len(table) < 40 {
						table = append(table, nil)
					}
				case "tc":
					if i := len(table) - 1; i >= 0 && len(table[i]) < 24 {
						table[i] = append(table[i], "")
					}
				case "blip":
					pic = refs[attr(t, "embed")]
				case "prstGeom":
					geom = attr(t, "prst")
				case "ln":
					mode = "ln"
					stroke = inkBlue
				case "solidFill":
					if mode == "" {
						mode = "fill"
					}
				case "rPr", "defRPr":
					mode = "text"
					if size := decimal(attr(t, "sz")); size > 0 {
						pt = int(size * 127 * scale)
					}
				case "srgbClr":
					switch mode {
					case "text":
						ink = rgb(attr(t, "val"), ink)
					case "ln":
						stroke = rgb(attr(t, "val"), stroke)
					case "fill":
						fill = rgb(attr(t, "val"), fill)
					}
				case "p":
					if body.Len() > 0 {
						body.WriteByte('\n')
					}
				case "t":
					v := textOf(t, dec)
					if i := len(table) - 1; i >= 0 && len(table[i]) > 0 {
						j := len(table[i]) - 1
						if len(table[i][j]) < 512 {
							table[i][j] += shortenCellText(v)
						}
					} else {
						body.WriteString(v)
					}
				}
			case xml.EndElement:
				if t.Name.Local == e.Name.Local {
					goto render
				}
				switch t.Name.Local {
				case "ln", "rPr", "defRPr", "solidFill":
					mode = ""
				}
			}
		}
	render:
		if pt == 0 {
			pt = 36
			if placeholder == "title" || placeholder == "ctrTitle" {
				pt = 58
			}
		}
		if cx <= 0 || cy <= 0 {
			if geom == "line" {
				p.line(x, y, x+cx, y+cy, inkBlue)
				return count < 600
			}
			x, y, cx, cy = 64, fallback, p.Rect.Dx()-128, max(90, pt*2*(1+strings.Count(body.String(), "\n")))
			fallback += cy + 12
		}
		r := image.Rect(x, y, x+cx, y+cy).Intersect(p.Rect)
		if !r.Empty() {
			if geom == "line" {
				p.line(x, y, x+cx, y+cy, inkBlue)
			} else {
				p.box(r, fill, stroke)
			}
			if pic != "" && pixels < 24000000 {
				img := parts.get(pic, 6<<20)
				cfg, _, err := image.DecodeConfig(bytes.NewReader(img))
				if err == nil && cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= 12000 && cfg.Height <= 12000 && cfg.Width*cfg.Height <= 12000000 {
					pixels += cfg.Width * cfg.Height
					if p.commands != nil {
						p.commands.add(len(img), "image", bounds(r), img)
					} else if src, _, err := image.Decode(bytes.NewReader(img)); err == nil {
						xdraw.ApproxBiLinear.Scale(p, r, src, src.Bounds(), draw.Over, nil)
					}
				}
			}
			if len(table) > 0 {
				for i, row := range table {
					for j, v := range row {
						cell := image.Rect(r.Min.X+j*r.Dx()/len(row), r.Min.Y+i*r.Dy()/len(table), r.Min.X+(j+1)*r.Dx()/len(row), r.Min.Y+(i+1)*r.Dy()/len(table))
						bg := color.RGBA{255, 255, 255, 255}
						if i == 0 {
							bg = color.RGBA{226, 238, 251, 255}
						}
						p.box(cell, bg, gridInk)
						p.words(cell.Inset(4), v, min(26, cell.Dy()-10), textInk)
					}
				}
			} else if strings.HasPrefix(chart, "ppt/charts/") && charts < 8 {
				charts++
				p.cachedChart(r, parts.get(chart, 1<<20))
			} else {
				p.words(r.Inset(4), body.String(), min(pt, max(12, cy-6)), ink)
			}
		}
		return ctx.Err() == nil && count < 600
	})
	if count == 0 {
		return nil, noPage
	}
	return p, nil
}

func shortenCellText(s string) string {
	if len(s) > 4096 {
		n := 0
		for i := range s {
			if n == 4096 {
				return s[:i] + "…"
			}
			n++
		}
	}
	return s
}

type cellAt struct{ col, row int }

func letters(col int) string {
	s := ""
	for col >= 0 {
		s = string(rune('A'+col%26)) + s
		col = col/26 - 1
	}
	return s
}
func (d *Document) spreadsheets(ctx context.Context, parts officeParts, names []string, titles map[string]string) bool {
	var shared []string
	elements(parts.get("xl/sharedStrings.xml", 6<<20), func(e xml.StartElement, dec *xml.Decoder) bool {
		switch e.Name.Local {
		case "si":
			shared = append(shared, "")
		case "t":
			if len(shared) > 0 {
				i := len(shared) - 1
				shared[i] += textOf(e, dec)
			}
		}
		return len(shared) < 80000
	})
	formats := sheetFormats(parts)
	var grid sheetGrid
	budget := uint64(16 << 20)
	for i, name := range names {
		if ctx.Err() != nil || budget == 0 || grid.full() {
			d.Note = "预览已截取"
			break
		}
		b := parts.get(name, budget)
		if len(b) == 0 {
			continue
		}
		budget -= uint64(len(b))
		x, y := -1, -1
		var typ, formula, style string
		numbers := map[cellAt]float64{}
		flush := func() {
			if formula != "" {
				v := "=" + formula
				if n, ok := previewCalc(formula, numbers); ok {
					numbers[cellAt{x, y}] = n
					v = formats.value(strconv.FormatFloat(n, 'g', 15, 64), style)
				}
				grid.add(i, x, y, v)
				formula = ""
			}
		}
		elements(b, func(e xml.StartElement, dec *xml.Decoder) bool {
			switch e.Name.Local {
			case "row":
				flush()
				y++
				x = -1
				if n, err := strconv.Atoi(attr(e, "r")); err == nil && n > 0 && n <= 1048576 {
					y = n - 1
				}
			case "c":
				flush()
				x++
				typ = attr(e, "t")
				style = attr(e, "s")
				formula = ""
				ref := attr(e, "r")
				idx := 0
				for _, c := range ref {
					if c < 'A' || c > 'Z' || idx > 16384 {
						break
					}
					idx = idx*26 + int(c-'A') + 1
				}
				if idx > 0 {
					x = idx - 1
				}
			case "f":
				// Cached values take precedence over preview arithmetic.
				formula = textOf(e, dec)
			case "v", "t":
				if x < 0 || y < 0 || x >= 16384 || y >= 1048576 {
					return true
				}
				v := textOf(e, dec)
				if v == "" && formula != "" {
					flush()
					return !grid.full()
				}
				formula = ""
				if typ == "b" {
					if v == "1" {
						v = "TRUE"
					} else if v == "0" {
						v = "FALSE"
					}
				}
				if typ == "s" {
					if j, err := strconv.Atoi(v); err == nil && j >= 0 && j < len(shared) {
						v = shared[j]
					}
				}
				if e.Name.Local == "v" && (typ == "" || typ == "n") {
					if n, err := strconv.ParseFloat(v, 64); err == nil {
						numbers[cellAt{x, y}] = n
					}
					v = formats.value(v, style)
				}
				grid.add(i, x, y, v)
			}
			return !grid.full() && ctx.Err() == nil
		})
		flush()
	}
	labels := make([]string, len(names))
	for i, name := range names {
		labels[i] = titles[name]
	}
	return d.gridPages(ctx, &grid, labels)
}

const cols, rows = 4, 22

type tile struct {
	sheet int
	cellAt
}
type sheetGrid struct {
	pages        []tile
	cells        map[tile]map[cellAt]string
	total, chars int
	partial      bool
}

func (g *sheetGrid) full() bool { return g.total >= 90000 || len(g.pages) >= 2048 || g.chars >= 4<<20 }
func (g *sheetGrid) add(i, x, y int, v string) {
	if v == "" || x < 0 || x >= 16384 || y < 0 || y >= 1048576 || g.full() {
		return
	}
	if g.cells == nil {
		g.cells = map[tile]map[cellAt]string{}
	}
	k := tile{i, cellAt{x / cols, y / rows}}
	if g.cells[k] == nil {
		g.cells[k] = map[cellAt]string{}
		g.pages = append(g.pages, k)
	}
	at := cellAt{x % cols, y % rows}
	if len(g.cells[k][at]) < 4096 {
		short := shortenCellText(v)
		g.chars += len(short)
		if len(short) < len(v) {
			g.partial = true
		}
		g.cells[k][at] += short
	}
	g.total++
}
func (d *Document) gridPages(ctx context.Context, g *sheetGrid, labels []string) bool {
	cells, pages := g.cells, g.pages
	if g.partial || g.full() {
		d.Note = "预览已截取"
	}
	slices.SortStableFunc(pages, func(a, b tile) int {
		if a.sheet != b.sheet {
			return a.sheet - b.sheet
		}
		if a.row != b.row {
			return a.row - b.row
		}
		return a.col - b.col
	})
	ok := d.usePages(ctx, len(pages), func(c context.Context, i int, canvas func(int, int) *paper) (*paper, error) {
		if c.Err() != nil {
			return nil, c.Err()
		}
		k := pages[i-1]
		const gutter, cw, ch = 72, 228, 43
		p := canvas(gutter+cols*cw, (rows+1)*ch)
		// The first header cell starts at the viewport origin. Paint only
		// internal grid lines, with no paper margin or surrounding stroke.
		p.box(p.Rect, gridInk, color.RGBA{})
		for y := -1; y < rows; y++ {
			for x := -1; x < cols; x++ {
				r := image.Rect(max(0, gutter+x*cw), (y+1)*ch, gutter+(x+1)*cw, (y+2)*ch)
				if x+1 < cols {
					r.Max.X--
				}
				if y+1 < rows {
					r.Max.Y--
				}
				bg := color.RGBA{255, 255, 255, 255}
				value := cells[k][cellAt{x, y}]
				if y < 0 || x < 0 {
					bg = color.RGBA{234, 242, 250, 255}
					if y < 0 && x >= 0 {
						value = letters(k.col*cols + x)
					} else if x < 0 && y >= 0 {
						value = strconv.Itoa(k.row*rows + y + 1)
					}
				}
				p.box(r, bg, color.RGBA{})
				p.words(r.Inset(7), shortCell(value), 23, textInk)
			}
		}
		return p, nil
	})
	if ok {
		d.ReadingText = func() string {
			var out strings.Builder
			for i := 0; i < len(pages); {
				tile := pages[i]
				if i == 0 || pages[i-1].sheet != tile.sheet {
					out.WriteString("〔" + d.SheetNames[i] + "〕\r\n")
				}
				end := i + 1
				for end < len(pages) && pages[end].sheet == tile.sheet && pages[end].row == tile.row {
					end++
				}
				for row := 0; row < rows; row++ {
					previous := -1
					for _, part := range pages[i:end] {
						for col := 0; col < cols; col++ {
							value := cells[part][cellAt{col, row}]
							if value == "" {
								continue
							}
							x := part.col*cols + col
							if previous >= 0 {
								out.WriteString(strings.Repeat("\t", min(x-previous, 8)))
							}
							out.WriteString(value)
							previous = x
							if out.Len() > 1<<20 {
								return out.String() + "\r\n…"
							}
						}
					}
					if previous >= 0 {
						out.WriteString("\r\n")
					}
				}
				i = end
			}
			return out.String()
		}
		d.SheetNames = make([]string, len(pages))
		for i, tile := range pages {
			title := strings.TrimSpace(labels[tile.sheet])
			if title == "" {
				title = fmt.Sprintf("Sheet %d", tile.sheet+1)
			}
			d.SheetNames[i] = title
		}
	}
	return ok
}
func visioPage(b []byte, canvas func(int, int) *paper) (*paper, error) {
	type shape struct {
		v     map[string]float64
		label string
	}
	var list []*shape
	var stack []*shape
	var cur *shape
	d := xml.NewDecoder(bytes.NewReader(b))
	for len(list) < 1500 {
		t, err := d.Token()
		if err != nil {
			break
		}
		switch el := t.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "Shape":
				stack = append(stack, cur)
				cur = &shape{v: map[string]float64{}}
				list = append(list, cur)
			case "Cell":
				if cur != nil {
					switch name := attr(el, "N"); name {
					case "PinX", "PinY", "Width", "Height", "BeginX", "BeginY", "EndX", "EndY":
						cur.v[name] = decimal(attr(el, "V"))
					}
				}
			case "Text":
				if cur != nil {
					cur.label = strings.TrimSpace(textOf(el, d))
				}
			}
		case xml.EndElement:
			if el.Name.Local == "Shape" && len(stack) > 0 {
				cur = stack[len(stack)-1]
				stack = stack[:len(stack)-1]
			}
		}
	}
	x, y, u, v := 1e15, 1e15, -1e15, -1e15
	for _, s := range list {
		a := s.v
		if _, ok := a["BeginX"]; ok {
			x = min(x, a["BeginX"], a["EndX"])
			y = min(y, a["BeginY"], a["EndY"])
			u = max(u, a["BeginX"], a["EndX"])
			v = max(v, a["BeginY"], a["EndY"])
			continue
		}
		x = min(x, a["PinX"]-a["Width"]/2)
		y = min(y, a["PinY"]-a["Height"]/2)
		u = max(u, a["PinX"]+a["Width"]/2)
		v = max(v, a["PinY"]+a["Height"]/2)
	}
	if max(u-x, v-y) <= 0 {
		return nil, noPage
	}
	scale := 1600 / max(u-x, v-y)
	X := func(n float64) int { return 60 + int((n-x)*scale) }
	Y := func(n float64) int { return 60 + int((v-n)*scale) }
	p := canvas(max(200, X(u)+60), max(200, Y(y)+60))
	for _, s := range list {
		a := s.v
		if _, ok := a["BeginX"]; ok {
			p.line(X(a["BeginX"]), Y(a["BeginY"]), X(a["EndX"]), Y(a["EndY"]), inkBlue)
			continue
		}
		xx, yy := a["PinX"], a["PinY"]
		w, h := a["Width"]/2, a["Height"]/2
		r := image.Rect(X(xx-w), Y(yy+h), X(xx+w), Y(yy-h))
		p.box(r, color.RGBA{239, 246, 255, 255}, inkBlue)
		p.words(r.Inset(6), s.label, min(28, r.Dy()-12), textInk)
	}
	return p, nil
}

var previewRef = regexp.MustCompile(`^[$]?([A-Z]{1,3})[$]?([1-9][0-9]{0,6})$`)

func previewCalc(s string, m map[cellAt]float64) (float64, bool) {
	if len(s) > 128 {
		return 0, false
	}
	budget := 512
	return calcExpr(strings.ToUpper(strings.TrimSpace(s)), m, 0, &budget)
}

func calcRef(t string) (cellAt, bool) {
	a := previewRef.FindStringSubmatch(strings.TrimSpace(t))
	if a == nil {
		return cellAt{}, false
	}
	c := 0
	for _, ch := range a[1] {
		c = c*26 + int(ch-'A') + 1
	}
	r, _ := strconv.Atoi(a[2])
	return cellAt{c - 1, r - 1}, c <= 16384 && r <= 1048576
}

// Only evaluate numeric expressions over already available cells. Unknown
// dependencies and invalid intermediates leave the original formula visible.
func calcExpr(s string, m map[cellAt]float64, depth int, budget *int) (float64, bool) {
	s = strings.TrimSpace(s)
	if depth > 12 || s == "" {
		return 0, false
	}
	finite := func(v float64) (float64, bool) { return v, !math.IsNaN(v) && !math.IsInf(v, 0) }
	sub := func(t string) (float64, bool) { return calcExpr(t, m, depth+1, budget) }
	level, split, priority := 0, -1, 3
	var prev rune
	for i, ch := range s {
		switch ch {
		case ' ', '\t', '\r', '\n':
			continue
		case '(':
			level++
		case ')':
			level--
			if level < 0 {
				return 0, false
			}
		case '+', '-', '*', '/':
			if level == 0 && prev != 0 && !strings.ContainsRune("+-*/", prev) {
				rank := 2
				if ch == '+' || ch == '-' {
					rank = 1
				}
				if rank <= priority {
					split, priority = i, rank
				}
			}
		}
		prev = ch
	}
	if level != 0 {
		return 0, false
	}
	if split >= 0 {
		a, ok := sub(s[:split])
		if !ok {
			return 0, false
		}
		b, ok := sub(s[split+1:])
		if !ok {
			return 0, false
		}
		switch s[split] {
		case '+':
			return finite(a + b)
		case '-':
			return finite(a - b)
		case '*':
			return finite(a * b)
		default:
			return finite(a / b)
		}
	}
	if s[0] == '-' || s[0] == '+' {
		n, ok := sub(s[1:])
		if s[0] == '-' {
			n = -n
		}
		return n, ok
	}
	if strings.HasSuffix(s, "%") {
		v, ok := sub(s[:len(s)-1])
		return v / 100, ok
	}
	if i := strings.IndexByte(s, '('); i >= 0 && strings.HasSuffix(s, ")") {
		fn, args := strings.TrimSpace(s[:i]), s[i+1:len(s)-1]
		if fn == "" {
			return sub(args)
		}
		switch fn {
		case "SUM", "AVERAGE", "MIN", "MAX", "COUNT":
		default:
			return 0, false
		}
		l, r, ok := strings.Cut(args, ":")
		if !ok {
			return 0, false
		}
		a, ok := calcRef(l)
		b, yes := calcRef(r)
		if !ok || !yes || a.col > b.col || a.row > b.row {
			return 0, false
		}
		size := int64(b.col-a.col+1) * int64(b.row-a.row+1)
		if size > int64(*budget) {
			return 0, false
		}
		*budget -= int(size)
		// Compensate for small values lost when summing dissimilar magnitudes.
		n, correction := 0., 0.
		for y := a.row; y <= b.row; y++ {
			for x := a.col; x <= b.col; x++ {
				v, found := m[cellAt{x, y}]
				if !found || math.IsInf(v, 0) || math.IsNaN(v) {
					return 0, false
				}
				switch fn {
				case "MIN":
					if (cellAt{x, y}) == a || v < n {
						n = v
					}
				case "MAX":
					if (cellAt{x, y}) == a || v > n {
						n = v
					}
				case "COUNT":
					n++
				default:
					sum := n + v
					if math.Abs(n) >= math.Abs(v) {
						correction += (n - sum) + v
					} else {
						correction += (v - sum) + n
					}
					n = sum
				}
			}
		}
		n += correction
		if fn == "AVERAGE" {
			n /= float64(size)
		}
		return finite(n)
	}
	if a, ok := calcRef(s); ok {
		v, found := m[a]
		if !found {
			return 0, false
		}
		return finite(v)
	}
	// Uncached literals beyond Excel's decimal precision are ambiguous.
	if strings.Trim(s, "0123456789.") != "" || len(strings.TrimLeft(strings.ReplaceAll(s, ".", ""), "0")) > 15 {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return finite(v)
}

// Preserve sparse point indices when matching cached categories to values.
// Never follow chart references to a workbook or an external data source.
type chartPoint struct {
	kind, name, cat string
	idx             int
	label           string
	n               float64
	series          int
}

func chartRows(data []byte) []chartPoint {
	type series struct {
		kind, name string
		labels     [16]string
		values     [16]float64
		present    [16]bool
	}
	var sets []series
	kind := ""
	elements(data, func(e xml.StartElement, d *xml.Decoder) bool {
		switch e.Name.Local {
		case "lineChart", "barChart":
			kind = e.Name.Local
		case "barDir":
			if attr(e, "val") == "bar" {
				kind = ""
			}
		case "grouping":
			if strings.HasSuffix(strings.ToLower(attr(e, "val")), "stacked") {
				kind = ""
			}
		default:
			if strings.HasSuffix(e.Name.Local, "Chart") {
				kind = ""
			}
		}
		if e.Name.Local != "ser" {
			return true
		}
		set := series{kind: kind}
		field := ""
		idx := -1
		for {
			t, err := d.Token()
			if err != nil {
				return false
			}
			switch a := t.(type) {
			case xml.EndElement:
				switch a.Name.Local {
				case "ser":
					sets = append(sets, set)
					return len(sets) < 4
				case "pt":
					idx = -1
				case field:
					field = ""
				}
			case xml.StartElement:
				switch a.Name.Local {
				case "tx", "cat", "xVal", "val", "yVal":
					field = a.Name.Local
				case "pt":
					n, err := strconv.Atoi(attr(a, "idx"))
					idx = -1
					if err == nil && n >= 0 && n < 16 {
						idx = n
					}
				case "v":
					v := strings.TrimSpace(textOf(a, d))
					if field == "tx" {
						set.name = chartLabel(v)
						continue
					}
					if idx < 0 {
						continue
					}
					switch field {
					case "cat", "xVal":
						set.labels[idx] = chartLabel(v)
					case "val", "yVal":
						if n, err := strconv.ParseFloat(v, 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
							set.values[idx] = n
							set.present[idx] = true
						}
					}
				}
			}
		}
	})
	var out []chartPoint
	for i := 0; i < 16; i++ {
		for j, set := range sets {
			if !set.present[i] {
				continue
			}
			label := set.labels[i]
			if label == "" {
				label = strconv.Itoa(i + 1)
			}
			if set.name != "" {
				label = set.name + " · " + label
			} else if len(sets) > 1 {
				label = fmt.Sprintf("S%d · %s", j+1, label)
			}
			out = append(out, chartPoint{set.kind, set.name, set.labels[i], i, label, set.values[i], j})

		}
	}
	return out
}
func chartLabel(v string) string {
	n := 0
	for i := range v {
		if n == 24 {
			return v[:i]
		}
		n++
	}
	return v
}

// A shared zero baseline preserves sign. Keep gaps between missing points.
func (p *paper) plotChart(r image.Rectangle, values []chartPoint, colors []color.RGBA) bool {
	if len(values) == 0 || r.Dx() < 240 || r.Dy() < 160 {
		return false
	}
	kind := values[0].kind
	if kind == "" {
		return false
	}
	var names [4]string
	var cats [16]string
	groups, series := 0, 0
	lo, hi := 0., 0.
	for _, v := range values {
		if v.kind != kind {
			return false
		}
		groups = max(groups, v.idx+1)
		series = max(series, v.series+1)
		names[v.series] = v.name
		if v.cat != "" {
			cats[v.idx] = v.cat
		}
		lo = min(lo, v.n)
		hi = max(hi, v.n)
	}
	if math.IsInf(hi-lo, 0) {
		return false
	}
	if hi == lo {
		hi = 1
	}
	left, top, right, bottom := r.Min.X+70, r.Min.Y+38, r.Max.X-10, r.Max.Y-30
	width := (right - left) / groups
	if width < series*4 {
		return false
	}
	y := func(n float64) int { return top + int((hi-n)/(hi-lo)*float64(bottom-top)) }
	zero := y(0)
	for i := 0; i < series; i++ {
		x := left + i*(right-left)/series
		name := names[i]
		if name == "" {
			name = fmt.Sprintf("S%d", i+1)
		}
		p.box(image.Rect(x, r.Min.Y+9, x+12, r.Min.Y+21), colors[i], color.RGBA{})
		p.words(image.Rect(x+16, r.Min.Y+4, left+(i+1)*(right-left)/series, r.Min.Y+26), name, 16, textInk)
	}
	for _, n := range []float64{hi, lo, 0} {
		yy := y(n)
		ink := gridInk
		if n == 0 {
			ink = textInk
		}
		p.box(image.Rect(left, yy, right, yy+1), ink, color.RGBA{})
		if n == 0 || max(yy-zero, zero-yy) > 17 {
			p.words(image.Rect(r.Min.X+3, yy-9, left-2, yy+10), strconv.FormatFloat(n, 'g', 4, 64), 14, textInk)
		}
	}
	for i := 0; i < groups; i++ {
		label := cats[i]
		if label == "" {
			label = strconv.Itoa(i + 1)
		}
		x := left + i*width
		p.words(image.Rect(x+2, bottom+4, x+width, bottom+25), label, 15, textInk)
	}
	var last [4]image.Point
	var next [4]int
	for _, v := range values {
		j := v.series
		x, yy := left+v.idx*width, y(v.n)
		if kind == "lineChart" {
			x += width / 2
			if v.idx > 0 && next[j] == v.idx {
				a := last[j]
				for k := -1; k <= 1; k++ {
					p.line(a.X, a.Y+k, x, yy+k, colors[j])
				}
			}
			last[j], next[j] = image.Pt(x, yy), v.idx+1
			p.box(image.Rect(x-4, yy-4, x+5, yy+5), colors[j], color.RGBA{})
		} else {
			bar := width * 4 / 5 / series
			x += width/10 + j*bar
			p.box(image.Rect(x, min(yy, zero), x+bar-1, max(yy, zero)), colors[j], color.RGBA{})
		}
	}
	return true
}
func (p *paper) cachedChart(r image.Rectangle, data []byte) {
	values := chartRows(data)
	colors := [...]color.RGBA{inkBlue, {31, 148, 124, 255}, {197, 105, 42, 255}, {128, 92, 176, 255}}
	if p.plotChart(r, values, colors[:]) {
		return
	}
	if len(values) > 16 {
		values = values[:16]
	}
	peak := 0.
	for _, v := range values {
		peak = max(peak, math.Abs(v.n))
	}
	mid := r.Min.X + r.Dx()/2
	for i, v := range values {
		n := v.n
		top := r.Min.Y + i*r.Dy()/len(values)
		bottom := r.Min.Y + (i+1)*r.Dy()/len(values)
		if peak > 0 && bottom-top > 4 {
			p.box(image.Rect(mid, top+2, mid+int(n/peak*float64(r.Dx()/2)), bottom-2), colors[v.series], color.RGBA{})
		}
		left, right := r.Min.X, mid
		if n < 0 {
			left, right = mid, r.Max.X
		}
		p.words(image.Rect(left+4, top, right, bottom), strconv.FormatFloat(n, 'g', 6, 64)+"  "+v.label, min(24, bottom-top), textInk)
	}
}
