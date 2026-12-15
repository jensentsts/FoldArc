//go:build !portable

package main

import (
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unsafe"
)

// Compile only the application's template literals. Core UI re-evaluates
// @keys (including <option> items) and $t expressions on the existing page.
// Never translate JS variables, file names or text held in an input.
func bindNativeLabels(src string) (string, []string) {
	prefix, template, ok := strings.Cut(src, "<template>")
	if !ok {
		return src, nil
	}
	var words []string
	ids := make(map[string]string)
	key := func(text string) string {
		if k, ok := ids[text]; ok {
			return k
		}
		k := "m" + strconv.Itoa(len(words))
		ids[text] = k
		words = append(words, text)
		return k
	}
	// Plain text nodes and single-quoted literals inside bound expressions.
	literals := regexp.MustCompile(`>[^<>{}\r\n]*\p{Han}[^<>{}\r\n]*</(?:label|button|option)>|'[^'"\r\n]*\p{Han}[^'"\r\n]*'`)
	template = literals.ReplaceAllStringFunc(template, func(x string) string {
		if x[0] == '\'' {
			return "$t('" + key(x[1:len(x)-1]) + "')"
		}
		n := strings.IndexByte(x, '<')
		return ">@" + key(x[1:n]) + x[n:]
	})
	return prefix + "<template>" + template, words
}

// Load each requested dictionary at most once per window. String keys are
// ASCII, even when the UI copy contains punctuation, spaces or non-Latin text.
func nativeLocale(ui uiCall, page uintptr, words []string) func(*app) {
	var loaded [3]bool
	return func(a *app) {
		if a.lang < 0 || a.lang >= len(loaded) {
			return
		}
		id := cstr([]string{"zh-CN", "en", "ja"}[a.lang])
		if !loaded[a.lang] {
			var data strings.Builder
			for i, s := range words {
				data.WriteByte('m')
				data.WriteString(strconv.Itoa(i))
				data.WriteByte('=')
				data.WriteString(a.translate(s))
				data.WriteByte('\n')
			}
			p := cstr(data.String())
			ui("page_load_language_string", page, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(p)))
			runtime.KeepAlive(p)
			loaded[a.lang] = true
		}
		ui("page_set_locale", page, uintptr(unsafe.Pointer(id)))
		runtime.KeepAlive(id)
		pickerLanguage = a.lang
	}
}
