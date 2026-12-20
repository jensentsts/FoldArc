package main

import (
	"foldarc/src/phonetic"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Compile once per directory/filter, never once per candidate. Keep the
// literal fast path (including CJK) for ordinary terms and quoted phrases.
type searchPlan struct {
	terms        []searchTerm
	content      []searchTerm
	invalid      bool
	path         bool
	relativeGlob bool
	sounds       phonetic.Scratch
}
type searchTerm struct {
	pattern                *regexp.Regexp
	text                   nameQuery
	suffix                 string
	exclude, path, glob    bool
	extensions             []string
	phonetic, phoneticOnly bool
	bounds                 *searchRange
	kind                   string
}

func compileSearch(input string) *searchPlan {
	var plan searchPlan
	// Recognize a whole expression before quote splitting and path normalization.
	// A normal query (including wildcards and parentheses) keeps its old meaning.
	if raw, ok := strings.CutPrefix(input, "re:"); ok {
		if raw == "" || len(raw) > 4096 {
			plan.invalid = true
			return &plan
		}
		rx, err := regexp.Compile("(?i)" + raw)
		plan.invalid = err != nil
		plan.terms = []searchTerm{{pattern: rx}}
		return &plan
	}
	var word strings.Builder
	quoted, phrase := false, false
	flush := func() {
		raw := word.String()
		word.Reset()
		literal := phrase
		phrase = false
		if raw == "" {
			return
		}
		term := searchTerm{}
		if len(raw) > 1 && raw[0] == '-' && !literal {
			raw = raw[1:]
			term.exclude = true
		}
		if !literal {
			if key, value, ok := strings.Cut(strings.Replace(raw, "：", ":", 1), ":"); ok {
				switch strings.ToLower(key) {
				case "content", "text", "内容", "正文":
					term.text = newNameQuery(value)
					if value == "" {
						plan.invalid = true
					}
					plan.content = append(plan.content, term)
					return
				case "size", "大小", "date", "mtime", "modified", "日期", "修改日期":
					k := strings.ToLower(key)
					term.bounds = compileRange(strings.ToLower(value), k != "size" && k != "大小", time.Now())
					if !term.bounds.valid {
						plan.invalid = true
					}
					plan.terms = append(plan.terms, term)
					return
				case "py", "拼音":
					term.phoneticOnly = true
					raw = value
				case "path", "路径":
					term.path = true
					raw = value
				case "name", "名称":
					raw = value
				case "ext", "扩展名", "type", "类型":
					raw = key + ":" + value
				}
			}
		}
		raw = strings.ReplaceAll(raw, "\\", "/")
		term.text = newNameQuery(raw)
		term.path = term.path || strings.Contains(raw, "/")
		plan.path = plan.path || term.path
		if !literal {
			term.glob = strings.ContainsAny(raw, "*?")
			if term.glob && term.path && !strings.HasPrefix(raw, "/") && !strings.Contains(raw, ":/") {
				plan.relativeGlob = true
			}
			term.phonetic = !term.path && phonetic.Eligible(term.text.lower, term.phoneticOnly)
			if term.phoneticOnly && !term.phonetic {
				plan.invalid = true
			}
			if strings.HasPrefix(raw, "*.") && !strings.ContainsAny(raw[2:], "*.?/") && !term.path {
				term.suffix = term.text.lower[2:]
			}
			switch term.text.lower {
			case "type:folder", "类型:文件夹", "类型:目录":
				term.kind = "folder"
			case "type:file", "类型:文件":
				term.kind = "file"
			default:
				if prefix, suffix, ok := strings.Cut(term.text.lower, ":"); ok && (prefix == "ext" || prefix == "扩展名") {
					for _, ext := range strings.FieldsFunc(suffix, func(r rune) bool { return r == ',' || r == '，' || r == ';' }) {
						if ext = strings.TrimPrefix(ext, "."); ext != "" {
							term.extensions = append(term.extensions, ext)
						}
					}
				}
			}
		}
		if raw == "" {
			plan.invalid = true
		}
		plan.terms = append(plan.terms, term)
	}
	for _, r := range input {
		switch {
		case r == '"':
			if !quoted && word.Len() == 0 {
				phrase = true
			}
			quoted = !quoted
		case !quoted && unicode.IsSpace(r):
			flush()
		default:
			word.WriteRune(r)
		}
	}
	flush()
	return &plan
}

// Match the complete filename. A question mark consumes one Unicode scalar,
// and retries only advance the last star. No recursion or regular expressions.
func searchGlob(pattern, value string) bool {
	var retry, tail string
	for len(value) > 0 {
		if len(pattern) > 0 && pattern[0] == '*' {
			pattern = pattern[1:]
			retry, tail = pattern, value
			continue
		}
		r, n := utf8.DecodeRuneInString(value)
		p, m := utf8.DecodeRuneInString(pattern)
		if m != 0 && (p == '?' || unicode.ToLower(r) == p) {
			value, pattern = value[n:], pattern[m:]
			continue
		}
		if tail == "" {
			return false
		}
		// Restart from the next character following the previous star.
		_, skip := utf8.DecodeRuneInString(tail)
		tail = tail[skip:]
		value = tail
		pattern = retry
	}
	return strings.TrimLeft(pattern, "*") == ""
}

func (q *searchPlan) matches(name, path, details string, directory bool) bool {
	return q.matchesEntry(name, path, details, directory, -1, time.Time{})
}
func (q *searchPlan) matchesEntry(name, path, details string, directory bool, size int64, mod time.Time) bool {
	return len(q.content) == 0 && q.candidate(name, path, details, directory, size, mod)
}
func (q *searchPlan) candidate(name, path, details string, directory bool, size int64, mod time.Time) bool {
	if q.invalid || directory && len(q.content) != 0 {
		return false
	}
	for i := range q.terms {
		t := &q.terms[i]
		var hit bool
		switch {
		case t.pattern != nil:
			hit = t.pattern.MatchString(name)
		case t.bounds != nil:
			value := size
			if t.bounds.date {
				if mod.IsZero() {
					return false
				}
				value = mod.Unix()
			} else if directory || size < 0 {
				return false
			}
			hit = value >= t.bounds.lo && value <= t.bounds.hi
		case t.kind != "":
			hit = directory == (t.kind == "folder")
		case t.suffix != "":
			dot := strings.LastIndexByte(name, '.')
			hit = dot >= 0 && strings.EqualFold(name[dot+1:], t.suffix)
		case len(t.extensions) > 0:
			if dot := strings.LastIndexByte(name, '.'); dot >= 0 && !directory {
				for _, ext := range t.extensions {
					if strings.EqualFold(name[dot+1:], ext) {
						hit = true
						break
					}
				}
			}
		default:
			value := name
			if t.path && path != "" {
				value = path
			}
			if t.glob {
				hit = searchGlob(t.text.lower, value)
			} else {
				hit = !t.phoneticOnly && (t.text.matches(value) || details != "" && t.text.matches(details)) ||
					t.phonetic && q.sounds.Match(name, t.text.lower)
			}
		}
		if hit == t.exclude {
			return false
		}
	}
	return true
}
