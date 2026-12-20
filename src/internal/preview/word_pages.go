package preview

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"image"
	"image/color"
	"path"
	"slices"
	"strings"
)

// Keep a row on one page when possible. Very tall or wide rows use the
// paragraph wrapper so all the text remains available to read and search.
func wordRowHeight(cells []string) int {
	if len(cells) == 0 || len(cells) > 12 {
		return 0
	}
	units := (908/len(cells) - 20) / 14
	lines, size := 1, len(cells)-1
	for _, s := range cells {
		size += len(s)
		if size > 1024 {
			return 0
		}
		w := 0
		for _, r := range s {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
				w++
			} else {
				w += 2
			}
		}
		lines = max(lines, (w+units-1)/units)
	}
	if lines > 8 {
		return 0
	}
	return 18 + lines*32
}

// Reflow the main story using the same pagination as the Rust reader. An
// embedded workbook stays in memory and follows the last page of body text.
func (d *Document) wordPages(ctx context.Context, parts officeParts) bool {
	const main = "word/document.xml"
	xmlData := parts.get(main, 4<<20)
	if len(xmlData) == 0 {
		return false
	}
	type line struct {
		text    string
		heading bool
		height  int
		cells   []string
	}
	var pages [][]line
	var h int
	var paragraph, body strings.Builder
	var heading, partial bool
	var embedded []string
	var overflow bool
	var links map[string]string
	addLine := func(l line) {
		height := l.height
		if len(pages) == 0 || h+height > 1320 {
			if len(pages) >= 512 {
				partial = true
				return
			}
			pages = append(pages, nil)
			h = 0
		}
		pages[len(pages)-1] = append(pages[len(pages)-1], l)
		h += height
	}
	push := func(s string, end bool) {
		height := 39
		if heading {
			height = 60
		} else if end {
			height = 49
		}
		addLine(line{text: s, heading: heading, height: height})
	}
	flush := func() {
		s := paragraph.String()
		paragraph.Reset()
		if strings.TrimSpace(s) == "" || partial {
			return
		}
		limit := 62
		if heading {
			limit = 44
		}
		start, width := 0, 0
		for i, r := range s {
			advance := 1
			if r == '\t' {
				advance = 4
			} else if r > 127 || r == 'm' || r == 'w' || (r >= 'A' && r <= 'Z') {
				advance = 2
			}
			if width+advance > limit || r == '\n' {
				push(s[start:i], r == '\n')
				if partial {
					body.WriteString(s[:i])
					return
				}
				start, width = i, 0
				if r == '\n' {
					start++
					continue
				}
			}
			width += advance
		}
		if start < len(s) {
			push(s[start:], true)
		}
		body.WriteString(s)
		body.WriteString("\r\n")
	}
	// Read the row boundaries in the same pass as the body, including
	// embedded spreadsheets that happen to be inside table cells.
	var cells []string
	var value strings.Builder
	var depth int
	dec := xml.NewDecoder(bytes.NewReader(xmlData))
	for n := 0; n < 600000 && !partial && ctx.Err() == nil; n++ {
		token, err := dec.Token()
		if err != nil {
			break
		}
		if end, ok := token.(xml.EndElement); ok && end.Name.Local == "tr" && depth > 0 {
			depth--
			if depth == 0 && len(cells) > 0 {
				cells[len(cells)-1] = value.String()
				value.Reset()
				text := strings.Join(cells, "\t")
				if height := wordRowHeight(cells); height > 0 {
					addLine(line{cells: cells, height: height})
					body.WriteString(text)
					body.WriteString("\r\n")
				} else {
					paragraph.WriteString(text)
					flush()
				}
				cells = nil
			}
			continue
		}
		e, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		if e.Name.Local == "tr" {
			if depth == 0 {
				flush()
				heading = false
			}
			depth++
			continue
		}
		if depth > 0 && e.Name.Local != "OLEObject" {
			switch e.Name.Local {
			case "tc":
				if depth == 1 {
					if len(cells) > 0 {
						cells[len(cells)-1] = value.String()
					}
					value.Reset()
					cells = append(cells, "")
				}
			case "t":
				if len(cells) > 0 {
					for _, r := range textOf(e, dec) {
						if r == '\t' || r == '\r' || r == '\n' {
							r = ' '
						}
						value.WriteRune(r)
					}
				}
			case "p", "tab", "br", "cr":
				if value.Len() > 0 {
					value.WriteByte(' ')
				}
			}
			continue
		}
		switch e.Name.Local {
		case "p":
			flush()
			heading = false
		case "pStyle":
			name := attr(e, "val")
			heading = name == "Title" || name == "Subtitle" || name == "标题" || strings.HasPrefix(name, "Heading")
		case "t":
			paragraph.WriteString(textOf(e, dec))
		case "pageBreakBefore":
			switch attr(e, "val") {
			case "false", "off", "0":
			default:
				h = 1320
			}
		case "br", "cr":
			if attr(e, "type") == "page" {
				flush()
				h = 1320
				break
			}
			paragraph.WriteByte('\n')
		case "tab":
			paragraph.WriteByte('\t')
		case "OLEObject":
			if !overflow {
				if links == nil {
					links = parts.links(main)
				}
				name := links[attr(e, "id")]
				ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
				if strings.HasPrefix(name, "word/embeddings/") && oneOf(ext, "xlsx xltx xlsm xltm xls bin") {
					if !slices.Contains(embedded, name) {
						if len(embedded) == 4 {
							overflow = true
						} else {
							embedded = append(embedded, name)
						}
					}
				}
			}
		}
	}
	flush()
	var books []*Document
	count := len(pages)
	budget := uint64(8 << 20)
	partial = partial || overflow
	for _, name := range embedded {
		var workbook *Document
		ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))

		if data := parts.get(name, budget); len(data) > 0 {
			budget -= uint64(len(data))
			if ext == "bin" {
				workbook = embeddedSheet(ctx, data)
			} else {
				workbook = Open(ctx, ext, data)
			}
		}
		if workbook == nil || workbook.ReadingText == nil || len(workbook.SheetNames) != workbook.Pages || count-len(pages)+workbook.Pages > 2048 {
			partial = true
		} else {
			if len(books) == 0 {
				d.SheetNames = make([]string, count)
			}
			books = append(books, workbook)
			for _, title := range workbook.SheetNames {
				if len(embedded) > 1 {
					title = fmt.Sprintf("工作簿%d · %s", len(books), title)
				}
				d.SheetNames = append(d.SheetNames, title)
			}
			count += workbook.Pages
			partial = partial || workbook.Note != ""
		}
	}
	if partial {
		d.Note = "预览已截取"
	}
	d.ReadingText = func() string {
		if len(books) == 0 {
			return body.String()
		}
		var text strings.Builder
		text.WriteString(body.String())
		for j, b := range books {
			if len(embedded) > 1 {
				fmt.Fprintf(&text, "工作簿%d\r\n", j+1)
			}
			text.WriteString(b.ReadingText())
		}
		return text.String()
	}
	return d.usePages(ctx, count, func(c context.Context, i int, canvas func(int, int) *paper) (*paper, error) {
		if c.Err() != nil {
			return nil, c.Err()
		}
		if i > len(pages) {
			i -= len(pages)
			for _, b := range books {
				if i <= b.Pages {
					return b.read(c, i, canvas)
				}
				i -= b.Pages
			}
			return nil, noPage
		}
		p := canvas(984, 1392)
		y := 30
		for _, l := range pages[i-1] {
			if cols := len(l.cells); cols > 0 {
				for j, text := range l.cells {
					r := image.Rect(38+j*908/cols, y, 38+(j+1)*908/cols, y+l.height)
					p.box(r, color.RGBA{}, gridInk)
					p.words(r.Inset(8), text, 23, textInk)
				}
				y += l.height
				continue
			}
			pt := 26
			if l.heading {
				pt = 36
			}
			p.words(image.Rect(38, y, 946, y+l.height), strings.ReplaceAll(l.text, "\t", "    "), pt, textInk)
			y += l.height
		}
		return p, nil
	})
}
