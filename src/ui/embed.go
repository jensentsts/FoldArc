// Package ui embeds FoldArc's Core UI and portable layouts. Each binary
// retains only the assets referenced by its frontend.
package ui

import _ "embed"

//go:embed main.uix
var Desktop string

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
