package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"foldarc/src/ui"
)

var cellWidths = [...]string{"cellWidth0", "cellWidth1", "cellWidth2", "cellWidth3", "cellWidth4", "cellWidth5"}

// Windows and the Qt host read the same vector artwork.
var paths, fileGlyphs = ui.Icons()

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
		if name == "photoLine" {
			continue
		}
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
