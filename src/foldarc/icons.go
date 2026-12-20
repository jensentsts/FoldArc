package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

var cellWidths = [...]string{"cellWidth0", "cellWidth1", "cellWidth2", "cellWidth3", "cellWidth4", "cellWidth5"}

// Drawn on the same 24-unit grid in Core UI and the portable window.
var paths = map[string]string{
	"officeDoc":  "M5 3H14L19 8V21H5Z M14 3V8H19 M8 12H16M8 16H13",
	"circuit":    "M5 5H19V19H5Z M9 9H15V15H9Z M9 2V5M15 2V5M9 19V22M15 19V22 M2 9H5M2 15H5M19 9H22M19 15H22",
	"pageFind":   "M10.5 3a7.5 7.5 0 1 0 0 15a7.5 7.5 0 1 0 0-15M16 16l5 5",
	"backSheet":  "M5 5v14M18 5l-7 7 7 7",
	"nextSheet":  "M19 5v14M6 5l7 7-7 7",
	"matchPrev":  "M5 15l7-7 7 7",
	"matchNext":  "M5 9l7 7 7-7",
	"undoText":   "M8 5L3 10l5 5M3 10h11a6 6 0 0 1 6 6v3",
	"redoText":   "M16 5l5 5-5 5M21 10H10a6 6 0 0 0-6 6v3",
	"selectText": "M3 8V3h5m8 0h5v5m0 8v5h-5m-8 0H3v-5M7 12l3 3 7-7",
	"drawing":    "M12 2v2m2.5 2.5a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0ZM10.7 8.6 5 21m8.3-12.4L19 21M4 13.5Q12 20 20 13.5",
	"workbench":  "M4 4h16a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2ZM8 4v16M12 9h6m-6 5h4",
	"more":       "M4 12a1 1 0 1 1 2 0a1 1 0 1 1-2 0M11 12a1 1 0 1 1 2 0a1 1 0 1 1-2 0M18 12a1 1 0 1 1 2 0a1 1 0 1 1-2 0",
	"info":       "M21.5 12a9.5 9.5 0 1 1-19 0 9.5 9.5 0 1 1 19 0ZM11 11h1v5h1M12 7.5v.3",
	"codeBranch": "M8 5a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0ZM8 19a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0ZM21 5a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0ZM5.5 7.5v9M18.5 7.5v1Q18.5 12 14 12H10q-4.5 0-4.5 4.5",
	"notice":     "M6 3h12a2 2 0 0 1 2 2v16H6a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2ZM4 19a2 2 0 0 1 2-2h14M8 8h8M8 12h5",
	"station":    "M3 13l3-9h12l3 9v6a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1z M3 13h5l2 3h4l2-3h5 M9 8h6",
	"plugins":    "M4 4h6v6H4z M14 14h6v6h-6z M4 14h6v6H4z M17 3v8 M13 7h8",
	"compass":    "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0ZM16.5 7.5l-3 6-6 3 3-6Z",
	"explorer":   "M2 5h8l3 3h9v12H2zM2 13l10 2 10-2",
	"pc":         "M3 4h18v13H3zM8 21h8M12 17v4",
	"minusZoom":  "M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0ZM15 15l6 6M7 10h6",
	"plusZoom":   "M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0ZM15 15l6 6M7 10h6M10 7v6",
	"grid":       "M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z",
	"cut":        "M8 8l12 12M20 4 8 16M9 6a3 3 0 1 1-6 0 3 3 0 1 1 6 0M9 18a3 3 0 1 1-6 0 3 3 0 1 1 6 0",
	"eye":        "M2 12C7 3 17 3 22 12C17 21 7 21 2 12ZM15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0",
	"eyeOff":     "M3 3l18 18M10 5.5c5-1 9 1.5 12 6.5l-2.5 3.3M6 7C4.5 8 3 10 2 12c4 6.5 10 8.5 15 5M9 9a4 4 0 0 0 6 6",
	"expand":     "M3 9V3h6m6 0h6v6m0 6v6h-6m-6 0H3v-6",
	"shrink":     "M9 3v6H3m18 0h-6V3m0 18v-6h6M3 15h6v6",
	"sound":      "M3 9h4l5-4v14l-5-4H3ZM16 9a4 4 0 0 1 0 6M19 6a8 8 0 0 1 0 12",
	"mute":       "M3 9h4l5-4v14l-5-4H3ZM16 9l6 6m0-6-6 6",
	"music":      "M9 17V5l12-2v12M9 9l12-2M9 17a3.5 3 0 1 1-7 0 3.5 3 0 1 1 7 0M21 15a3.5 3 0 1 1-7 0 3.5 3 0 1 1 7 0",
	"drive":      "M3 13l3-9h12l3 9M3 13h18v7H3zM6 16.5h1m3 0h1",
	"download":   "M12 3v12M7 10l5 5 5-5M4 17v4h16v-4",
	"disc":       "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0M6 10a7 7 0 0 1 4-4M18 14a7 7 0 0 1-4 4",
	"rename":     "M4 16l-1 5 5-1L21 7l-4-4z M14 6l4 4 M12 21h9",
	"paste":      "M8 5H5v16h14V5h-3 M8 3h8v4H8z M9 12h6 M9 16h5",
	"path":       "M10 14l4-4M8 11l-2 2a4 4 0 0 0 6 6l2-2M16 13l2-2a4 4 0 0 0-6-6l-2 2",
	"tree":       "M2.5 5Q2.5 3 5 3H19Q21.5 3 21.5 5V19Q21.5 21 19 21H5Q2.5 21 2.5 19ZM9 3.5v17M5.4 8h.6m-.6 4h.6m-.6 4h.6",
	"side":       "M2.5 5Q2.5 3 5 3H19Q21.5 3 21.5 5V19Q21.5 21 19 21H5Q2.5 21 2.5 19ZM14.5 3.5v17M17.5 8h1m-1 4h1",
	"up":         "M5 10l7-7 7 7M12 3v18", "down": "M5 9l7 7 7-7", "fold": "M6 8l6-5 6 5M6 16l6 5 6-5",
	"smart": "M4 18l12-12 3 3L7 21zM13 9l3 3M6 3v6M3 6h6M18 14v6M15 17h6",
	"start": "M6 4l13 8-13 8Z", "pause": "M8 5v14M16 5v14",
	"sheet": "M3 4h18v16H3zM3 9h18M3 14h18M10 9v11",
	"slide": "M3 4h18v13H3zM8 21l4-4 4 4M8 8h8M8 12h4",

	"file":       "M5 2h9l5 5v15H5ZM14 2v6h5",
	"text":       "M5 2h9l5 5v15H5ZM14 2v6h5M9 12h6M9 16h6",
	"app":        "M3 4h18v16H3zM3 9h18M6 6.5h.5M9 6.5h.5M7 13h3v3H7z",
	"play":       "M3 4h18v16H3zM10 8l6 4-6 4z",
	"copy":       "M8 10q0-2 2-2h9q2 0 2 2v9q0 2-2 2h-9q-2 0-2-2ZM4 16q-1 0-1-2V5q0-2 2-2h9q2 0 2 1",
	"invert":     "M5 3h14q2 0 2 2v14q0 2-2 2H5q-2 0-2-2V5q0-2 2-2Z M4 20 20 4M11 18l7-7m-2 7 2-2",
	"minus":      "M6 12h12",
	"gear":       "M10 2h4l.7 2.8 2 .9 2.5-1.4 2.2 3.5-2.1 2V14l2.1 2.1-2.2 3.5-2.5-1.3-2 .9L14 22h-4l-.7-2.8-2-.9-2.5 1.3-2.2-3.5L4.7 14V9.8l-2.1-2 2.2-3.5 2.5 1.4 2-.9ZM15.5 12a3.5 3.5 0 1 1-7 0 3.5 3.5 0 1 1 7 0Z",
	"sun":        "M17 12a5 5 0 1 1-10 0 5 5 0 1 1 10 0ZM12 1.8V4M12 20v2.2M1.8 12H4M20 12h2.2M4.7 4.7l1.6 1.6M17.7 17.7l1.6 1.6M4.7 19.3l1.6-1.6M17.7 6.3l1.6-1.6",
	"moon":       "M21 13.2A9.3 9.3 0 1 1 10.8 3a7.1 7.1 0 0 0 10.2 10.2Z",
	"display":    "M4 3.5h16q2 0 2 2V15q0 2-2 2H4q-2 0-2-2V5.5q0-2 2-2ZM12 17v4M8 21h8",
	"home":       "M3 10.5 10.6 3a2 2 0 0 1 2.8 0l7.6 7.5V19a2 2 0 0 1-2 2h-4v-7H9v7H5a2 2 0 0 1-2-2Z",
	"folder":     "M2 18V6q0-2 2-2h5l2 2.5h9q2 0 2 2V18q0 2-2 2H4q-2 0-2-2ZM2 10h20",
	"zip":        "M4 4q0-2 2-2h12q2 0 2 2v16q0 2-2 2H6q-2 0-2-2ZM11 3h2m-2 3h2m-2 3h2m-2 3h2M10 15h4v4h-4z",
	"box":        "M3 8v9l9 5 9-5V7l-9-5-9 5 9 5 9-5M12 12v10M7.5 4.5l9 5v4",
	"parentTurn": "M19 18v-5a4 4 0 0 0-4-4H5m5-5L5 9l5 5",
	"picture":    "M4 4h16q1 0 1 1v14q0 1-1 1H4q-1 0-1-1V5q0-1 1-1ZM3 17l5-5 4 4 3-3 6 6M17 9a1.6 1.6 0 1 1-3.2 0 1.6 1.6 0 0 1 3.2 0Z",
	"fit":        "M3 9V4h5m8 0h5v5m0 6v5h-5m-8 0H3v-5m4-7h10v8H7z",
	"actual":     "M3 8l3-2v12M18 8l3-2v12M12 9v.5M12 15v.5",
	"rotate":     "M19 7a9 9 0 1 0 1.5 8M19 2v5h-5M8 10h7v6H8Z",
	"external":   "M13 4h7v7M20 4 10 14M9 5H5q-2 0-2 2v12q0 2 2 2h12q2 0 2-2v-4",
	"list":       "M4 5h1M4 12h1M4 19h1M9 5h12M9 12h12M9 19h12",
	"search":     "M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0ZM15 15l6 6",
	"left":       "M15 5l-7 7 7 7", "right": "M9 5l7 7-7 7", "back": "M20 12H4m7-7-7 7 7 7",
	"newCircle": "M22 12a10 10 0 1 1-20 0a10 10 0 1 1 20 0M12 7v10M7 12h10",
	"plus":      "M12 4v16M4 12h16", "close": "M5 5l14 14M19 5 5 19",
	"check": "M4 12l5 5L20 6", "verify": "M12 2 4 5v6c0 5 3 8 8 11 5-3 8-6 8-11V5ZM8 12l3 3 5-6",
	"extract": "M3 14v5q0 2 2 2h14q2 0 2-2v-5M12 3v12M7 10l5 5 5-5",
	"quick":   "M14 2 4 14h7l-1 8L20 9h-7Z",
	"restore": "M4 9a8.5 8.5 0 0 1 15-2M20 3v5h-5M20 15a8.5 8.5 0 0 1-15 2M4 21v-5h5",
	"trash":   "M3 6h18M9 5V3h6v2M5 6l1 13q0 2 2 2h8q2 0 2-2l1-13M10 11v5m4-5v5",
	"lock":    "M6 10h12q2 0 2 2v7q0 2-2 2H6q-2 0-2-2v-7q0-2 2-2ZM7 10V7a5 5 0 1 1 10 0v3M12 14v3",
	"adddir":  "M3 19V5h6l2 3h10v11ZM9 14h6M12 11v6",
	"select":  "M4 3h16q1 0 1 1v16q0 1-1 1H4q-1 0-1-1V4q0-1 1-1ZM7 12l3 3 7-7",
	"exit":    "M10 3H4v18h6M9 12h12m-5-5 5 5-5 5",
	"sort":    "M8 20V4M4 8l4-4 4 4M16 4v16m-4-4 4 4 4-4",
	"density": "M3 6h3m4 0h11M3 12h3m4 0h11M3 18h3m4 0h11",
	"columns": "M3 4h18v16H3ZM3 9h18M10 9v11M16 9v11",
	"loop":    "M4 11V8q0-2 2-2h14l-3-3m3 3-3 3m3 4v3q0 2-2 2H4l3 3m-3-3 3-3",
	"tune":    "M3 7h9M17 7h4M3 17h4M12 17h9M17 7a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0ZM12 17a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0Z",
}

func (f newFileType) icon() string {
	icon := fileGlyphs["text"]
	switch f.Ext {
	case ".xlsx":
		icon = fileGlyphs["sheet"]
	case ".pptx":
		icon = fileGlyphs["slide"]
	case ".csv":
		icon = strings.ReplaceAll(fileGlyphs["sheet"], "#1e976c", "#18868b")
	case ".docx":
		icon = strings.ReplaceAll(icon, "#4b87dc", "#2464bf")
	case ".html":
		icon = strings.ReplaceAll(icon, "#4b87dc", "#d26d30")
	case ".json":
		icon = strings.ReplaceAll(icon, "#4b87dc", "#9170cb")
	case ".md":
		icon = strings.ReplaceAll(icon, "#4b87dc", "#387e96")
	default:
		icon = strings.ReplaceAll(icon, "#4b87dc", "#75869c")
	}
	return `<svg class="glyph" width="19" height="19" viewBox="0 0 24 24">` + icon + "</svg>"
}

func nativeMarkup(s string) string {
	s = aboutMarkup(s)
	var files strings.Builder
	for i, f := range newFileTypes {
		hint := f.Ext
		if hint == "" {
			hint = "自定义扩展名"
		}
		fmt.Fprintf(&files, `<div id="%s" v-show="!v.ReadOnly" class="newRow" :class="viewFocus==%d?'keyFocus':''" @click="doIt('newFile',%d)"><div class="newIcon">%s</div><label class="flex">%s</label><label class="newHint">%s</label></div>`, f.ID, i+3, i+1, f.icon(), f.Label, hint)
	}
	s = strings.Replace(s, "<!--@newFiles-->", files.String(), 1)
	s = strings.Replace(s, "<!--@contextMenus-->", nativeMenus(), 1)
	var cells strings.Builder
	for i := range fileColumns {
		fmt.Fprintf(&cells, `<div class="cellBox" v-show="cellWidth%[1]d>0" :width="cellWidth%[1]d"><label class="fileCell" :highlights="cellLayout.Slots[%[1]d].Key=='name'?r.Hits:null" :class="cellLayout.Slots[%[1]d].Key=='name'?(r.Mark?'filename pickedTitle':'filename'):'sub'">{{r[cellLayout.Slots[%[1]d].Field]}}</label></div>`, i)
	}
	s = strings.ReplaceAll(s, "<!--@columnCells-->", cells.String())
	parked := strings.ReplaceAll(cells.String(), "cellLayout.", "peerGrid.")
	for i, field := range cellWidths {
		parked = strings.ReplaceAll(parked, field, fmt.Sprintf("peerGrid.Slots[%d].Width", i))
	}
	s = strings.ReplaceAll(s, "<!--@peerColumnCells-->", parked)
	var opts strings.Builder
	var singles []string
	var ordered []string
	for i, id := range formatOrder {
		ext := createFormats[id]
		ordered = append(ordered, ext)
		if singleFormat(ext) {
			singles = append(singles, "fmt=="+strconv.Itoa(i))
		}
		opts.WriteString("<option>" + strings.ToUpper(ext) + "</option>")
	}
	encoded, _ := json.Marshal(ordered)
	repl := []string{"/*@singleFormats*/false", "(" + strings.Join(singles, "||") + ")", "<!--@formats-->", opts.String(), "/*@createFormats*/[]", string(encoded)}
	for name, d := range paths {
		if name == "explorer" {
			repl = append(repl, "<!--@explorer-->", `<svg width="21" height="21" viewBox="0 0 24 24"><path fill="#ffb52b" d="M1 5Q1 3 3 3H10L13 6H21Q23 6 23 8V19H1Z"/><path fill="#ffdb70" d="M1 8H23V18Q23 20 21 20H3Q1 20 1 18Z"/><path fill="#1286d9" d="M1 13L12 15L23 13V18Q23 21 20 21H4Q1 21 1 18Z"/><path fill="#144990" d="M8 15H16V17H8Z"/></svg>`)
			continue
		}
		if name == "box" || name == "folder" {
			body := fileGlyphs[name]
			if body == "" {
				body = fmt.Sprintf(`<path fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round" d="%s"/>`, d)
			}
			repl = append(repl, "<!--@large"+name+"-->", `<svg class="glyph" width="48" height="48" viewBox="0 0 24 24">`+body+"</svg>")
		}
		if svg := fileGlyphs[name]; svg != "" {
			repl = append(repl, "<!--@"+name+"-->", `<svg class="glyph" width="20" height="20" viewBox="0 0 24 24">`+svg+"</svg>")
			continue
		}
		repl = append(repl, "<!--@"+name+"-->", "<svg class=\"glyph\" width=\"20\" height=\"20\" viewBox=\"0 0 24 24\"><path fill=\"none\" stroke=\"currentColor\" stroke-width=\"1.7\" stroke-linecap=\"round\" stroke-linejoin=\"round\" d=\""+d+"\"/></svg>")
	}
	repl = append(repl, "<!--@photoLine-->", `<svg class="glyph" width="20" height="20" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round" d="`+paths["picture"]+`"/></svg>`)
	parentBody := fileGlyphs["folder"] + `<path d="M8 14.5l4-4 4 4m-4-4v7" stroke="#67430c" stroke-width="2" fill="none" stroke-linecap="round" stroke-linejoin="round"/>`
	repl = append(repl,
		"<!--@volumeArt-->", `<svg class="glyph" width="24" height="24" viewBox="0 0 24 24"><path fill="#a0abba" d="M1 14L5.3 7Q5.7 6 7 6H17Q18.3 6 18.7 7L23 14V18Q23 20 21 20H3Q1 20 1 18Z"/><path fill="#e2e8ee" d="M1.5 14L5.8 7H18.2L22.5 14Z"/><rect x="1" y="13" width="22" height="6" rx="1.7" fill="#4a5460"/><rect x="3" y="15" width="2.5" height="2" rx="1" fill="#89e38f"/></svg>`,
		"<!--@computerArt-->", `<svg class="glyph" width="24" height="24" viewBox="0 0 24 24"><path fill="#97a6b0" d="M10 15h4v5h3v1H7v-1h3Z"/><rect x="1" y="3" width="22" height="15" rx="1.6" fill="#687987"/><path fill="#2294c7" d="M2 4h20v12H2z"/><path fill="#34baea" d="M2 4h20L2 16Z"/></svg>`,
		"<!--@parentFolder-->", `<svg class="glyph" width="20" height="20" viewBox="0 0 24 24">`+parentBody+"</svg>",
		"<!--@parentTileIcon-->", `<svg :width="gridLayout.IconSize" :height="gridLayout.IconSize" viewBox="0 0 24 24">`+parentBody+"</svg>")

	return strings.NewReplacer(repl...).Replace(s)
}

// Layered file pictograms remain recognizable at both 18 and 64 DIP.
var fileGlyphs = map[string]string{
	"folder":  `<path fill="#df9626" d="M2 6a2 2 0 0 1 2-2h5l2.2 2.4H20a2 2 0 0 1 2 2V18H2Z"/><path fill="#ffe6a0" d="M3 8h18v9H3Z"/><path fill="#ffbf42" d="M1.5 10h21l-.8 8a2 2 0 0 1-2 2H4.3a2 2 0 0 1-2-2Z"/><path fill="#f2a72a" d="M2.4 18h19.2q-.2 2-2 2H4.4q-1.8 0-2-2Z"/>`,
	"zip":     `<rect x="3" y="2" width="18" height="20" rx="4" fill="#3675d9"/><path fill="#6b9efa" d="M3 6q0-4 4-4h10q4 0 4 4v2H3Z"/><path stroke="#ffffff" stroke-width="2" d="M10 4h3m-2 3h3m-4 3h3m-2 3h3"/><rect x="10" y="15" width="4" height="4" rx="1" fill="none" stroke="#ffffff" stroke-width="1.5"/>`,
	"text":    `<path fill="#4b87dc" d="M5 2h10l5 5v14q0 1-2 1H5q-1 0-1-2V4q0-2 1-2Z"/><path fill="#b8d9ff" d="M14 2v6h6Z"/><path stroke="#fff" stroke-width="1.6" stroke-linecap="round" d="M8 11h8M8 14h8M8 17h5"/>`,
	"picture": `<rect x="2" y="3" width="20" height="18" rx="4" fill="#7e6adb"/><circle cx="16.5" cy="8" r="2.1" fill="#fff3b0"/><path fill="#ece8ff" d="M4 18l5-8 5 6 3-3 3 5Z"/>`,
	"sheet":   `<rect x="3" y="2" width="18" height="20" rx="3" fill="#1e976c"/><path stroke="#e8fff5" stroke-width="1.35" d="M6 7h12v11H6ZM6 11h12M6 14.5h12M11 7v11"/>`,
	"slide":   `<rect x="2" y="3" width="20" height="17" rx="3" fill="#e56b3d"/><path fill="#ffffff" d="M10.5 6v6h6a6 6 0 1 1-6-6Zm2 0a5 5 0 0 1 5 4h-5Z"/>`,
}
