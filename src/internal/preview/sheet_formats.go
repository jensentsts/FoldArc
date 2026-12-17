package preview

import (
	"encoding/xml"
	"math"
	"strconv"
	"strings"
	"time"
)

type cellFormat struct{ date, clock bool }
type workbookFormats struct {
	styles    []cellFormat
	epoch1904 bool
}

// Interpret only the date/time subset. Numeric-looking text and identifiers
// remain untouched. A custom format's quoted words are not date tokens.
func sheetFormats(parts officeParts) workbookFormats {
	var formats workbookFormats
	elements(parts.get("xl/workbook.xml", 2<<20), func(e xml.StartElement, _ *xml.Decoder) bool {
		if e.Name.Local != "workbookPr" {
			return true
		}
		v := attr(e, "date1904")
		formats.epoch1904 = v == "1" || strings.EqualFold(v, "true")
		return false
	})
	custom := map[int]cellFormat{}
	elements(parts.get("xl/styles.xml", 2<<20), func(e xml.StartElement, d *xml.Decoder) bool {
		switch e.Name.Local {
		case "numFmt":
			n, err := strconv.Atoi(attr(e, "numFmtId"))
			if err != nil || n < 164 {
				return true
			}
			var style cellFormat
			quote, bracket, skip := false, false, false
			for _, ch := range strings.ToLower(attr(e, "formatCode")) {
				if skip {
					skip = false
					continue
				}
				if ch == '"' {
					quote = !quote
					continue
				}
				if quote {
					continue
				}
				if ch == '[' {
					bracket = true
					continue
				}
				if ch == ']' {
					bracket = false
					continue
				}
				if bracket {
					continue
				}
				if ch == ';' {
					break
				}
				switch ch {
				case '\\', '_', '*':
					skip = true
				case 'y', 'd':
					style.date = true
				case 'h', 's':
					style.clock = true
				}
			}
			custom[n] = style
		case "cellXfs":
			for len(formats.styles) < 65536 {
				tok, err := d.Token()
				if err != nil {
					return false
				}
				if end, ok := tok.(xml.EndElement); ok && end.Name.Local == "cellXfs" {
					break
				}
				if child, ok := tok.(xml.StartElement); ok && child.Name.Local == "xf" {
					id, _ := strconv.Atoi(attr(child, "numFmtId"))
					style := custom[id]
					switch {
					case id >= 14 && id <= 17 || id >= 27 && id <= 31 || id >= 34 && id <= 36 || id >= 50 && id <= 58:
						style.date = true
					case id >= 18 && id <= 21 || id == 32 || id == 33 || id == 45 || id == 47:
						style.clock = true
					case id == 22:
						style = cellFormat{true, true}
					}
					formats.styles = append(formats.styles, style)
				}
			}
			return false
		}
		return true
	})
	return formats
}
func (f workbookFormats) value(raw, style string) string {
	if raw == "" || len(raw) > 64 {
		return raw
	}
	x, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
		return raw
	}
	i, _ := strconv.Atoi(style)
	if i >= 0 && i < len(f.styles) && x >= 0 && x < 2958466 {
		fmt := f.styles[i]
		if fmt.date || fmt.clock {
			days := int(x)
			base := time.Date(1899, 12, 31, 0, 0, 0, 0, time.UTC)
			if f.epoch1904 {
				base = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
			} else if days >= 60 {
				days--
			}
			date := base.AddDate(0, 0, days).Add(time.Duration(math.Round((x-math.Floor(x))*86400)) * time.Second)
			if !fmt.date {
				return date.Format("15:04:05")
			}
			if !fmt.clock {
				return date.Format("2006-01-02")
			}
			return date.Format("2006-01-02 15:04:05")
		}
	}
	if strings.Contains(raw, ".") && len(raw) > 15 {
		return strconv.FormatFloat(x, 'g', 15, 64)
	}
	return raw
}
