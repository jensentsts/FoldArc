package main

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// A comparable, compact representation for recycled rows. Only generated
// numbers can reach the JSON encoder, never untrusted filename characters.
type labelSpans string

func (s labelSpans) MarshalJSON() ([]byte, error) {
	if s == "" {
		return []byte("[]"), nil
	}
	return []byte(s), nil
}

// Compute marks for mounted rows only. The native renderer consumes pairs
// of UTF-16 positions, including supplementary characters before a hit.
func (q *searchPlan) marks(text string, path bool) labelSpans {
	spans := q.matchRanges(text, path)
	if len(spans) == 0 {
		return ""
	}
	b, _ := json.Marshal(spans)
	return labelSpans(b)
}
func (q *searchPlan) matchRanges(text string, path bool) []int {
	if text == "" || q.invalid || path && !q.path {
		return nil
	}
	var bits []bool
	mark := func(a, b int) {
		if bits == nil {
			bits = make([]bool, len(text))
		}
		for i := a; i < b; i++ {
			bits[i] = true
		}
	}
	var folded strings.Builder
	var source []int
	literal := func(needle string) bool {
		if needle == "" {
			return false
		}
		if source == nil {
			for i, c := range text {
				if c == '\\' {
					c = '/'
				}
				c = unicode.ToLower(c)
				for j := 0; j < utf8.RuneLen(c); j++ {
					source = append(source, i)
				}
				folded.WriteRune(c)
			}
			source = append(source, len(text))
		}
		s := folded.String()
		hit := false
		for off := 0; off < len(s); {
			i := strings.Index(s[off:], needle)
			if i < 0 {
				break
			}
			i += off
			off = i + len(needle)
			mark(source[i], source[off])
			hit = true
		}
		return hit
	}
	for _, t := range q.terms {
		if t.exclude || t.bounds != nil || t.kind != "" || t.path != path {
			continue
		}
		switch {
		case t.pattern != nil:
			for _, span := range t.pattern.FindAllStringIndex(text, -1) {
				if span[1] > span[0] {
					mark(span[0], span[1])
				}
			}
		case t.suffix != "" || len(t.extensions) > 0:
			if i := strings.LastIndexByte(text, '.'); i >= 0 {
				mark(i+1, len(text))
			}
		case t.glob:
			for _, frag := range strings.FieldsFunc(t.text.lower, func(c rune) bool { return c == '*' || c == '?' }) {
				literal(frag)
			}
		case !t.phoneticOnly && literal(t.text.lower):
		case t.phonetic:
			q.sounds.Visit(text, t.text.lower, mark)
		}
	}
	if bits == nil {
		return nil
	}
	var spans []int
	pos, start := 0, -1
	for i, c := range text {
		if bits[i] && start < 0 {
			start = pos
		}
		if !bits[i] && start >= 0 {
			spans = append(spans, start, pos-start)
			start = -1
		}
		pos += utf16.RuneLen(c)
	}
	if start >= 0 {
		spans = append(spans, start, pos-start)
	}
	return spans
}

// Mount the marks on a copy. The backing rows are also used without a
// query and the portable view always renders Display (including prefixes).
func (v *view) markSearchRows(portable bool) {
	if v.Query == "" || len(v.Rows) == 0 {
		return
	}
	plan := compileSearch(v.Query)
	v.Rows = slices.Clone(v.Rows)
	for i := range v.Rows {
		name := v.Rows[i].Name
		if portable || v.Draft || v.Shelf == 1 {
			name = v.Rows[i].Display
		}
		v.Rows[i].Hits = plan.marks(name, false)
	}
}
