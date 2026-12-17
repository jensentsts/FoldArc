package preview

import (
	"context"
	"encoding/xml"
	"image"
	"path"
	"strings"
)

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
	}
	var pages [][]line
	var h int
	var paragraph, body strings.Builder
	var heading, partial bool
	var embedded string
	push := func(s string, end bool) {
		height := 39
		if heading {
			height = 60
		} else if end {
			height = 49
		}
		if len(pages) == 0 || h+height > 1320 {
			if len(pages) >= 512 {
				partial = true
				return
			}
			pages = append(pages, nil)
			h = 0
		}
		pages[len(pages)-1] = append(pages[len(pages)-1], line{s, heading, height})
		h += height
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
	elements(xmlData, func(e xml.StartElement, dec *xml.Decoder) bool {
		switch e.Name.Local {
		case "p":
			flush()
			heading = false
		case "pStyle":
			name := attr(e, "val")
			heading = name == "Title" || name == "Subtitle" || name == "标题" || strings.HasPrefix(name, "Heading")
		case "t":
			paragraph.WriteString(textOf(e, dec))
		case "br", "cr":
			paragraph.WriteByte('\n')
		case "tab":
			paragraph.WriteByte('\t')
		case "OLEObject":
			if embedded == "" {
				embedded = attr(e, "id")
			}
		}
		return !partial && ctx.Err() == nil
	})
	flush()
	var workbook *Document
	count := len(pages)
	if embedded != "" {
		name := parts.links(main)[embedded]
		ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
		if strings.HasPrefix(name, "word/embeddings/") && oneOf(ext, "xlsx xltx xlsm xltm xls bin") {
			if data := parts.get(name, 8<<20); len(data) > 0 {
				if ext == "bin" {
					workbook = embeddedSheet(ctx, data)
				} else {
					workbook = Open(ctx, ext, data)
				}
			}
			if workbook == nil || workbook.ReadingText == nil || len(workbook.SheetNames) != workbook.Pages {
				workbook = nil
				partial = true
			} else {
				d.SheetNames = append(make([]string, count), workbook.SheetNames...)
				count += workbook.Pages
				partial = partial || workbook.Note != ""
			}
		}
	}
	if partial {
		d.Note = "预览已截取"
	}
	d.ReadingText = func() string {
		if workbook == nil {
			return body.String()
		}
		return body.String() + workbook.ReadingText()
	}
	return d.usePages(ctx, count, func(c context.Context, i int) (image.Image, error) {
		if c.Err() != nil {
			return nil, c.Err()
		}
		if i > len(pages) {
			return workbook.Page(c, i-len(pages))
		}
		p := sheetPaper(984, 1392)
		y := 30
		for _, l := range pages[i-1] {
			pt := 26
			if l.heading {
				pt = 36
			}
			p.words(image.Rect(38, y, 946, y+l.height), strings.ReplaceAll(l.text, "\t", "    "), pt, textInk)
			y += l.height
		}
		return p.finish(), nil
	})
}
