package main

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// Bounds are inclusive, including the last second of an end date. Calendar
// boundaries are local midnights, even on a daylight-saving transition.
type searchRange struct {
	lo, hi int64
	date   bool
	valid  bool
}

func compileRange(s string, date bool, now time.Time) *searchRange {
	f := &searchRange{lo: 0, hi: math.MaxInt64, date: date}
	parse := func(value string) (int64, int64, bool) {
		value = strings.TrimSpace(value)
		if date {
			return dateSpan(value, now)
		}
		size, ok := searchBytes(value)
		return size, size, ok
	}
	if a, b, ok := strings.Cut(s, ".."); ok {
		if a == "" && b == "" {
			return f
		}
		if a != "" {
			if f.lo, _, ok = parse(a); !ok {
				return f
			}
		}
		if b != "" {
			if _, f.hi, ok = parse(b); !ok {
				return f
			}
		}
	} else {
		op := ""
		for _, p := range []string{">=", "<=", ">", "<", "="} {
			if strings.HasPrefix(s, p) {
				op = p
				s = s[len(p):]
				break
			}
		}
		lo, hi, ok := parse(s)
		if !ok {
			return f
		}
		switch op {
		case ">=":
			f.lo = lo
		case "<=":
			f.hi = hi
		case ">":
			if hi == math.MaxInt64 {
				return f
			}
			f.lo = hi + 1
		case "<":
			f.hi = lo - 1
		default:
			f.lo, f.hi = lo, hi
		}
	}
	f.valid = f.lo <= f.hi
	return f
}

func searchBytes(s string) (int64, bool) {
	n := 0
	for n < len(s) && (s[n] >= '0' && s[n] <= '9' || s[n] == '.') {
		n++
	}
	x, err := strconv.ParseFloat(s[:n], 64)
	if err != nil {
		return 0, false
	}
	switch strings.TrimSpace(s[n:]) {
	case "", "b", "字节":
	case "k", "kb", "kib":
		x *= 1 << 10
	case "m", "mb", "mib":
		x *= 1 << 20
	case "g", "gb", "gib":
		x *= 1 << 30
	case "t", "tb", "tib":
		x *= 1 << 40
	default:
		return 0, false
	}
	if x >= 1<<63 {
		return 0, false
	}
	return int64(x), true
}

func dateSpan(s string, now time.Time) (int64, int64, bool) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	start, end := today, today
	switch s {
	case "today", "今天", "今日":
	case "yesterday", "昨天", "昨日":
		start = today.AddDate(0, 0, -1)
		end = start
	case "week", "本周":
		start = today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
	case "month", "本月":
		start = today.AddDate(0, 0, 1-today.Day())
	default:
		if strings.HasSuffix(s, "d") || strings.HasSuffix(s, "天") {
			days, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSuffix(s, "天"), "d"))
			if err != nil || days < 1 || days > 36500 {
				return 0, 0, false
			}
			start = today.AddDate(0, 0, 1-days)
		} else {
			d, err := time.ParseInLocation("2006-01-02", strings.ReplaceAll(s, "/", "-"), now.Location())
			if err != nil || d.Year() < 1970 {
				return 0, 0, false
			}
			start, end = d, d
		}
	}
	return start.Unix(), end.AddDate(0, 0, 1).Unix() - 1, true
}
