package main

import "strings"

// Both frontends have one embedded stylesheet. Resolve corners once before
// parsing it, without touching icon artwork, preview documents or scripts.
func windowLayout(layout string, rounded bool) string {
	if rounded {
		return layout
	}
	before, css, ok := strings.Cut(layout, "<style>")
	if !ok {
		return layout
	}
	css, after, ok := strings.Cut(css, "</style>")
	if !ok {
		return layout
	}
	var out strings.Builder
	out.Grow(len(layout) + 64)
	out.WriteString(before)
	out.WriteString("<style>input,select,button{border-radius:0px;}")
	// Keep intrinsically circular indicators, thumbs and the hover ripple.
	for {
		left, rest, found := strings.Cut(css, "border-radius:")
		if !found {
			out.WriteString(css)
			break
		}
		end := strings.IndexAny(rest, ";}")
		if end < 0 {
			return layout
		}
		out.WriteString(left)
		out.WriteString("border-radius:")
		if strings.HasSuffix(rest[:end], "%") {
			out.WriteString(rest[:end])
		} else {
			out.WriteString("0px")
		}
		css = rest[end:]
	}
	out.WriteString("</style>")
	out.WriteString(after)
	return out.String()
}
