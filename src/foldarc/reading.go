package main

import (
	"fmt"
	"strings"
	"unicode/utf16"
)

// Keep the paged view alive while the user reads or copies text. UIX sees
// only the count and input, not a large copy of the document in each frame.
type readPane struct {
	serial      uint64
	text, query string
	hits        [][2]int
	current     int
}

func (d *previewData) readable() bool {
	return d != nil && (d.readingText != nil || d.Selectable && d.Plain != "" ||
		len(d.Lines) > 0 && oneOf(d.ext, "doc docx docm dotx ppt pptx pptm pps ppsx potx odt odp ods xls"))
}

func (d *previewData) readContent() string {
	if d.readingText != nil {
		return d.readingText()
	}
	if d.Selectable {
		return d.Plain
	}
	var out strings.Builder
	for _, line := range d.Lines {
		out.WriteString(strings.TrimRight(line.Text+"\t"+line.Right+"\t"+line.Third, "\t") + "\r\n")
		if out.Len() > 1<<20 {
			out.WriteString("…")
			break
		}
	}
	return out.String()
}

// The editor uses UTF-16 offsets, even for supplementary characters.
func (r *readPane) seek(query string, forward bool) (int, int, string) {
	if query != r.query {
		r.query = query
		r.hits = nil
		r.current = 0
		if query != "" {
			lower := func(ch rune) rune {
				if ch >= 'A' && ch <= 'Z' {
					return ch + 32
				}
				return ch
			}
			haystack, needle := strings.Map(lower, r.text), strings.Map(lower, query)
			length := len(utf16.Encode([]rune(needle)))
			offset := 0
			for len(r.hits) < 10000 {
				i := strings.Index(haystack, needle)
				if i < 0 {
					break
				}
				for _, ch := range haystack[:i] {
					offset += utf16.RuneLen(ch)
				}
				r.hits = append(r.hits, [2]int{offset, offset + length})
				offset += length
				haystack = haystack[i+len(needle):]
			}
			if !forward && len(r.hits) > 0 {
				r.current = len(r.hits) - 1
			}
		}
	} else if n := len(r.hits); n > 0 {
		if forward {
			r.current = (r.current + 1) % n
		} else {
			r.current = (r.current + n - 1) % n
		}
	}
	if query == "" {
		return 0, 0, ""
	}
	if len(r.hits) == 0 {
		return 0, 0, "0/0"
	}
	count := fmt.Sprintf("%d/%d", r.current+1, len(r.hits))
	if len(r.hits) == 10000 {
		count += "+"
	}
	return r.hits[r.current][0], r.hits[r.current][1], count
}
