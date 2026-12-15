package plugins_test

import (
	"bytes"
	"fmt"

	"foldarc/src/plugins"
)

// A host-independent fixture for an adapter. It never touches the machine's
// clipboard. Replace these three methods when porting to another platform.
type memoryDevice struct {
	seq  uintptr
	text []byte
}

func (d *memoryDevice) Sequence() uintptr { return d.seq }
func (d *memoryDevice) Capture(automatic, objects bool) ([]string, []plugins.Item, error) {
	return nil, []plugins.Item{{Name: "note.txt", Kind: "文本", Data: bytes.Clone(d.text)}}, nil
}
func (d *memoryDevice) Restore(item plugins.Item) error {
	d.seq++
	d.text = bytes.Clone(item.Data)
	return nil
}
func ExampleClipboard() {
	var device plugins.Clipboard = &memoryDevice{}
	original := plugins.Item{Name: "note.txt", Kind: "文本", Data: []byte("FoldArc")}
	_ = device.Restore(original)
	original.Data[0] = 'X'
	_, items, _ := device.Capture(false, false)
	fmt.Println(device.Sequence(), string(items[0].Data))
	// Output: 1 FoldArc
}
