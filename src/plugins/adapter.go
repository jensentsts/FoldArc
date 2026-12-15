package plugins

// Item is an owned snapshot. Adapters must copy bytes while the source is valid.
// A File is only permitted after an explicit import into a manual shelf.
// A text representation is UTF-8, an image is PNG. Extra formats stay opaque.
type Item struct {
	Name, Kind, File string
	Data             []byte
	Extra            []Representation
}
type Representation struct {
	Name string
	Data []byte
}

// Clipboard exposes no window handles, launcher, archive writer or storage root.
// Sequence must be cheap. Zero means no automatic observation is available.
// Automatic reads must honor privacy exclusions and never dereference file paths.
// Manual reads are triggered by the user's paste gesture. A returned path list
// is consumed only by the manual shelf. Restore runs on the UI thread.
type Clipboard interface {
	Sequence() uintptr
	Capture(automatic, objects bool) (paths []string, items []Item, err error)
	Restore(Item) error
}
