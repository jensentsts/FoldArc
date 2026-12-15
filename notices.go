// Package foldarc embeds the notices that accompany the distribution.
// They remain available offline, including in single-executable builds.
package foldarc

import _ "embed"

//go:embed LICENSE
var License string

//go:embed THIRD_PARTY.txt
var ThirdParty string
