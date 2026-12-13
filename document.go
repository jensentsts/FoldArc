package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/richardlehane/mscfb"
)

func (d *previewData) document(raw []byte) error {
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return err
	}
	if len(z.File) > 24000 {
		return errors.New("内嵌文件过多")
	}
	sort.SliceStable(z.File, func(i, j int) bool { return natural(z.File[i].Name, z.File[j].Name) })
	if oneOf(d.ext, "zip cbz jar apk") {
		d.Note = "双击打开压缩包"
		d.add("section", fmt.Sprintf("内含 %d 项", len(z.File)))
		for _, f := range z.File {
			d.add("text", f.Name)
			if len(d.Lines) >= maxLines {
				break
			}
		}
		return nil
	}
	remaining := int64(12 << 20)
	var shared []string
	pages := 0
	for _, f := range z.File {
		name := strings.ToLower(f.Name)
		sheet := strings.HasPrefix(name, "xl/worksheets/sheet") && strings.HasSuffix(name, ".xml")
		slide := strings.HasPrefix(name, "ppt/slides/slide") && strings.HasSuffix(name, ".xml")
		chapter := d.ext == "epub" && (strings.HasSuffix(name, ".xhtml") || strings.HasSuffix(name, ".html"))
		if !sheet && !slide && !chapter && name != "xl/sharedstrings.xml" && name != "word/document.xml" && name != "content.xml" {
			continue
		}
		if remaining <= 0 || len(d.Lines) >= maxLines || pages >= 30 {
			d.Note = "预览已截取"
			break
		}
		r, x := f.Open()
		if x != nil {
			return x
		}
		data, x := io.ReadAll(io.LimitReader(r, remaining))
		r.Close()
		if x != nil {
			return x
		}
		remaining -= int64(len(data))
		if sheet || slide || chapter {
			pages++
			title := "工作表"
			if slide {
				title = "幻灯片"
			} else if chapter {
				title = "章节"
			}
			d.add("section", fmt.Sprintf("%s  %d", title, pages))
		}
		dec := xml.NewDecoder(bytes.NewReader(data))
		if chapter {
			dec.Strict = false
		}
		var val, typ string
		var buf strings.Builder
		var cells []string
		row := 0
		capture := false
		for len(d.Lines) < maxLines {
			tok, ex := dec.Token()
			if ex != nil {
				break
			}
			switch t := tok.(type) {
			case xml.StartElement:
				switch t.Name.Local {
				case "c":
					val = ""
					typ = ""
					for _, a := range t.Attr {
						if a.Name.Local == "t" {
							typ = a.Value
						}
						if a.Name.Local == "r" {
							col := 0
							for _, c := range a.Value {
								if c < 'A' || c > 'Z' || col > 32 {
									break
								}
								col = col*26 + int(c-'A'+1)
							}
							for len(cells) < min(col-1, 32) {
								cells = append(cells, "")
							}
						}
					}
				case "v", "t":
					capture = true
				case "tab", "br":
					buf.WriteString(" ")
				case "si", "p", "h", "h1", "h2", "li":
					buf.Reset()
				}
			case xml.CharData:
				if !capture && name != "content.xml" && !chapter {
					continue
				}
				if sheet {
					if len(val) < 500 {
						val += shorten(string(t), 500)
					}
				} else if buf.Len() < 2048 {
					buf.WriteString(shorten(string(t), 2048))
				}
			case xml.EndElement:
				switch t.Name.Local {
				case "v", "t":
					capture = false
				case "si":
					if len(shared) < 100000 {
						shared = append(shared, buf.String())
					}
					buf.Reset()
				case "c":
					if typ == "s" {
						if id, x := strconv.Atoi(val); x == nil && id >= 0 && id < len(shared) {
							val = shared[id]
						}
					}
					if len(cells) < 32 {
						cells = append(cells, shorten(val, 120))
					}
				case "row", "table-row":
					d.table(cells, row == 0)
					row++
					cells = nil
				case "p", "li", "h", "h1", "h2":
					text := strings.TrimSpace(buf.String())
					if d.ext == "ods" {
						if len(cells) < 32 {
							cells = append(cells, text)
						}
					} else if strings.HasPrefix(t.Name.Local, "h") {
						d.add("section", text)
					} else {
						d.add("text", text)
					}
					buf.Reset()
				}
			}
		}
	}
	if len(d.Lines) == 0 {
		return errors.New("没有可提取的正文或文档已加密")
	}
	if len(d.Lines) >= maxLines {
		d.Note = "预览已截取"
	}
	return nil
}

func readUTF16(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

// Older OLE presentations store slide text in TextCharsAtom/TextBytesAtom.
// Word and Excel fall back to bounded text fragments, never automation or macros.
func (d *previewData) legacyDocument(raw []byte) error {
	cf, x := mscfb.New(bytes.NewReader(raw))
	if x != nil {
		return x
	}
	for _, f := range cf.File {
		if !oneOf(f.Name, "WordDocument Workbook Book") && f.Name != "PowerPoint Document" {
			continue
		}
		data, x := io.ReadAll(io.LimitReader(f, 12<<20))
		if x != nil {
			return x
		}
		if f.Name == "PowerPoint Document" {
			binaryText := binary.LittleEndian
			for i := 0; i+8 <= len(data) && len(d.Lines) < maxLines; {
				version := data[i] & 15
				kind := binaryText.Uint16(data[i+2:])
				length := int(binaryText.Uint32(data[i+4:]))
				i += 8
				if i+length > len(data) {
					break
				}
				if version == 15 {
					continue
				}
				switch kind {
				case 4000:
					d.plain(strings.ReplaceAll(readUTF16(data[i:i+length]), "\r", "\n"), false)
				case 4008:
					d.plain(strings.ReplaceAll(string(data[i:i+length]), "\r", "\n"), false)
				}
				i += length
			}
		} else {
			if f.Name == "WordDocument" && len(data) > 32 {
				start, end := int(binary.LittleEndian.Uint32(data[24:])), int(binary.LittleEndian.Uint32(data[28:]))
				if start >= 32 && end > start && end <= len(data) {
					data = data[start:end]
				}
			}
			for _, s := range []string{readUTF16(data), string(data)} {
				var run []rune
				for _, r := range s + "\n" {
					if len(d.Lines) >= maxLines {
						break
					}
					if r >= 32 && r < 127 || unicode.Is(unicode.Han, r) || unicode.IsPunct(r) {
						if len(run) < 240 {
							run = append(run, r)
						}
					} else {
						if len(run) >= 5 {
							d.add("text", string(run))
						}
						run = nil
					}
				}
			}
		}
		if len(d.Lines) > 0 {
			d.Note = "旧版 Office · 仅提取文本片段"
			return nil
		}
	}
	return errors.New("未找到可预览的文本")
}
