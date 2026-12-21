// Package ui embeds FoldArc's Core UI and portable layouts. Each binary
// retains only the assets referenced by its frontend.
package ui

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed icons.json
var icons []byte

func Icons() (map[string]string, map[string]string) {
	var data struct{ Paths, Colors map[string]string }
	if err := json.Unmarshal(icons, &data); err != nil {
		panic(err)
	}
	return data.Paths, data.Colors
}

//go:embed main.uix
var desktop string

//go:embed peer.uix
var peer string

//go:embed browser.uix
var browser string

//go:embed browser.json
var bindings []byte

// The browser owns the markup. A binding selects the live or parked model,
// event target and widget namespace, independently of split orientation.
func browserSlot(parked bool) string {
	var props map[string][2]string
	if err := json.Unmarshal(bindings, &props); err != nil {
		panic(err)
	}
	column := 0
	if parked {
		column = 1
	}
	var pairs []string
	for key, pair := range props {
		pairs = append(pairs, "__"+key+"__", pair[column])
	}
	return strings.NewReplacer(pairs...).Replace(browser)
}

func composeBrowsers(page string) string {
	page = strings.Replace(page, "<!--BROWSER-->", browserSlot(false), 1)
	slot := strings.Replace(peer, "<!--BROWSER-->", browserSlot(true), 1)
	for _, side := range []string{"Top", "Left", "Right", "Bottom"} {
		axis := "width"
		if side == "Top" || side == "Bottom" {
			axis = "height"
		}
		content := strings.NewReplacer("SPLIT_AXIS", axis, "gridLayout.", "peerGrid.", "cellLayout.", "peerGrid.", "<!--@columnCells-->", "<!--@peerColumnCells-->", "SHOW_SIDE", "panes.PeerSide=='"+side+"'", "SIDE", side).Replace(slot)
		page = strings.Replace(page, "<!--PEER_"+strings.ToUpper(side)+"-->", content, 1)
	}
	return page
}

//go:embed text_action.uix
var textAction string

// Expand at startup, not on focus changes. Stable widget IDs preserve the caret,
// the IME context and the command handlers when a field changes state.
func expandFields(page string) string {
	const start = "<!--FIELD:"
	var out strings.Builder
	for {
		before, rest, found := strings.Cut(page, start)
		out.WriteString(before)
		if !found {
			return out.String()
		}
		spec, rest, _ := strings.Cut(rest, "-->")
		extra, tail, ok := strings.Cut(rest, "<!--/FIELD-->")
		var field struct{ Input, Model, Submit, Button, Icon string }
		if !ok || json.Unmarshal([]byte(spec), &field) != nil || field.Input == "" || field.Model == "" || field.Submit == "" || field.Button == "" || field.Icon == "" {
			panic("invalid text action: " + spec)
		}
		out.WriteString(strings.NewReplacer(
			"FIELD_INPUT", field.Input, "FIELD_MODEL", field.Model,
			"FIELD_SUBMIT", field.Submit, "FIELD_BUTTON", field.Button,
			"FIELD_ICON", field.Icon, "FIELD_EXTRA", extra,
		).Replace(textAction))
		page = tail
	}
}

//go:embed shelf_filters.uix
var shelfFilters string

//go:embed preview_actions.uix
var previewActions string

var Desktop = composeBrowsers(expandFields(strings.NewReplacer(
	"<!--SHELF_FILTERS-->", shelfFilters,
	"<!--PREVIEW_ACTIONS-->", previewActions,
).Replace(desktop)))

//go:embed assets/foldarc.png
var Icon []byte

//go:embed assets/caption.png
var Caption []byte

//go:embed portable.html
var Portable string

//go:embed assets/mark-small.svg
var SmallIcon []byte

// GitHub Invertocat, from https://brand.github.com/foundations/logo.
// The original path inherits the black or white foreground of the link.
//
//go:embed assets/github.svg
var GitHubMark string

//go:embed assets/roll-lines.svg
var RollLines string

//go:embed assets/alpine.svg
var Alpine []byte
