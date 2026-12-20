// Package phonetic expands Chinese filenames locally. It never opens files.
package phonetic

import (
	"bytes"
	_ "embed"
	"sort"
	"strings"
	"unicode/utf8"
)

//go:embed han.bin
var table string

func syllable(r, before, after rune) string {
	const base = (0xa000 - 0x3400) * 2
	if r < 0x3400 || r >= 0xa000 {
		return ""
	}
	// Common alternate readings in names of places, documents and folders.
	switch r {
	case '重':
		if strings.ContainsRune("庆慶新复複叠启啟建命装排试做组", after) {
			return "chong"
		}
	case '长', '長':
		if strings.ContainsRune("沙春安江城期度短途久征三方线", after) {
			return "chang"
		}
	case '行':
		if strings.ContainsRune("银銀同各本分总支", before) || strings.ContainsRune("业業号数列情距", after) {
			return "hang"
		}
	case '乐', '樂':
		if strings.ContainsRune("音声交民管弦器", before) || strings.ContainsRune("器谱团队章", after) {
			return "yue"
		}
	case '厦', '廈':
		if after == '门' || after == '門' {
			return "xia"
		}
	case '藏':
		if before == '西' || after == '族' {
			return "zang"
		}
	case '调', '調':
		if strings.ContainsRune("整试节优音解", after) {
			return "tiao"
		}
	case '还', '還':
		if strings.ContainsRune("款原书债车贷", after) {
			return "huan"
		}
	}
	i := int(r-0x3400) * 2
	pos := base + int(table[i]) + int(table[i+1])*256
	return table[pos : pos+strings.IndexByte(table[pos:], 0)]
}

// Ordinary one-letter filters stay literal. py: permits one-letter initials.
func Eligible(text string, explicit bool) bool {
	n := 0
	for i := 0; i < len(text); i++ {
		if c := text[i]; c >= 'a' && c <= 'z' {
			n++
		} else if c < '0' || c > '9' {
			return false
		}
	}
	return n >= 2 || explicit && n > 0
}

// Scratch belongs to one compiled query on one worker. Reuse its buffers
// across all entries, without caching transliterations of the whole tree.
type Scratch struct {
	full, initials []byte
	// Each expanded unit ends at a syllable boundary in full. Keep the
	// corresponding source byte range for highlighting without slicing UTF-8.
	ends, starts, stops, han []int
}

func (s *Scratch) Match(name, needle string) bool {
	return s.Visit(name, needle, nil)
}

// Visit matches whole syllables or consecutive initials, never a fragment
// inside a syllable ("ai" in "zai") or a Latin-only run joined over gaps.
func (s *Scratch) Visit(name, needle string, visit func(int, int)) bool {
	if needle == "" || len(name) == 0 {
		return false
	}
	i := 0
	for i < len(name) && name[i] < utf8.RuneSelf {
		i++
	}
	if i == len(name) {
		return false
	}
	s.full, s.initials = s.full[:0], s.initials[:0]
	s.ends, s.starts, s.stops, s.han = s.ends[:0], s.starts[:0], s.stops[:0], s.han[:0]
	var prev rune
	count := 0
	for at := 0; at < len(name); {
		r, n := utf8.DecodeRuneInString(name[at:])
		var next rune
		if r >= 0x3400 && r < 0xa000 {
			next, _ = utf8.DecodeRuneInString(name[at+n:])
		}
		if part := syllable(r, prev, next); part != "" {
			count++
			s.full = append(s.full, part...)
			s.initials = append(s.initials, part[0])
		} else if r == '-' || r == '_' || r == ' ' {
			prev = r
			at += n
			continue
		} else {
			b := r
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b >= utf8.RuneSelf {
				b = 0
			}
			s.full = append(s.full, byte(b))
			s.initials = append(s.initials, byte(b))
		}
		s.ends = append(s.ends, len(s.full))
		s.han = append(s.han, count)
		if visit != nil {
			s.starts = append(s.starts, at)
			s.stops = append(s.stops, at+n)
		}
		prev = r
		at += n
	}
	if count == 0 {
		return false
	}
	found := false
	for pass, data := range [][]byte{s.initials, s.full} {
		for from := 0; from < len(data); {
			pos := bytes.Index(data[from:], []byte(needle))
			if pos < 0 {
				break
			}
			pos += from
			from = pos + 1
			a, b := pos, pos+len(needle)
			if pass == 1 {
				if a != 0 {
					j := sort.SearchInts(s.ends, a)
					if j == len(s.ends) || s.ends[j] != a {
						continue
					}
					a = j + 1
				}
				j := sort.SearchInts(s.ends, b)
				if j == len(s.ends) || s.ends[j] != b {
					continue
				}
				b = j + 1
			}
			if a > 0 && s.han[a-1] == s.han[b-1] || s.han[b-1] == 0 {
				continue
			}
			if visit == nil {
				return true
			}
			found = true
			for j := a; j < b; j++ {
				visit(s.starts[j], s.stops[j])
			}
			from = pos + len(needle)
		}
	}
	return found
}
