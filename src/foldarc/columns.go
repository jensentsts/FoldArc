package main

import (
	"math"
	"path"
	"strconv"
	"strings"
)

// IDs never depend on column position. A zero width means automatic.
const columnIDs = "ntspdr"

var fileColumns = [...]struct {
	key, field, label string
	width, floor      int
}{
	{"name", "Display", "名称", 200, 96},
	{"type", "Type", "类型", 74, 48},
	{"size", "Size", "大小", 98, 62},
	{"packed", "Packed", "压缩后", 98, 64},
	{"date", "Date", "修改时间", 152, 92},
	{"ratio", "Ratio", "节省空间", 90, 64},
}

type tablePrefs struct {
	Order      string
	Width      [6]int
	Hidden     uint8
	Mode, Zoom int
}

func (t tablePrefs) order() string {
	if t.Order == "" {
		return columnIDs
	}
	return t.Order
}
func (t tablePrefs) valid() bool {
	if t.Mode < 0 || t.Mode > 3 || t.Zoom != 0 && (t.Zoom < 70 || t.Zoom > 200) || len(t.order()) != len(columnIDs) || t.Hidden&1 != 0 {
		return false
	}
	for i, c := range columnIDs {
		if !strings.ContainsRune(t.order(), c) || t.Width[i] != 0 && (t.Width[i] < fileColumns[i].floor || t.Width[i] > 1800) {
			return false
		}
	}
	return true
}
func (p preferences) visibleColumn(i int) bool {
	if i == 3 {
		return !p.HidePacked
	}
	// The savings column is opt-in, including when migrating old preferences.
	return (p.Table.Hidden&(1<<i) == 0) != (i == 5)
}
func (t tablePrefs) scale() int {
	if t.Zoom == 0 {
		return 100
	}
	return t.Zoom
}

// The row includes its two half-gaps. Keep the gap in logical pixels so
// zooming changes the file target without changing the blank-area gesture.
func (p preferences) listRowMetrics() (height, gap int) {
	body := 34
	if p.Compact {
		body = 26
	} else if p.Table.Mode == 1 {
		body = 32
	}
	if !p.TiledTight {
		gap = 4
	}
	return max(24, body*p.Table.scale()/100) + gap, gap
}

func (p *preferences) tablePreference(key string, index int) bool {
	t := &p.Table
	switch key {
	case "mode":
		t.Mode = index
	case "zoom":
		t.Zoom = min(200, max(70, index))
	case "column":
		if index <= 0 || index >= len(fileColumns) {
			return false
		}
		if index == 3 {
			p.HidePacked = !p.HidePacked
		} else {
			t.Hidden ^= 1 << index
		}
	case "moveColumn":
		from, to := index/10, index%10
		if from < 0 || to < 0 || from >= len(columnIDs) || to >= len(columnIDs) {
			return false
		}
		order := []byte(t.order())
		c := order[from]
		order = append(order[:from], order[from+1:]...)
		order = append(order, 0)
		copy(order[to+1:], order[to:])
		order[to] = c
		t.Order = string(order)
	case "columnsReset":
		t.Order = ""
		t.Width = [6]int{}
		t.Hidden = 0
		p.HidePacked = false
	default:
		key, ok := strings.CutPrefix(key, "width-")
		if !ok || len(key) != 1 {
			return false
		}
		i := strings.Index(columnIDs, key)
		if i < 0 {
			return false
		}
		if index != 0 {
			index = min(1800, max(index, fileColumns[i].floor))
		}
		t.Width[i] = index
	}
	return t.valid()
}

type columnSlot struct {
	Key, Field, Title           string
	Width, ID, Order, Direction int
}

// Reserve a permanent gutter. The scroll thumb must never overlap selection.
const listGutter = 12
const checkWidth = 68

func (a *app) columnLayout(available int, p preferences) [6]columnSlot {
	var slots [6]columnSlot
	field, desc := a.sortState()
	left := available - checkWidth - listGutter
	for pos, c := range p.Table.order() {
		slots[pos].Order = pos
		id := strings.IndexRune(columnIDs, c)
		if id < 0 || !p.visibleColumn(id) || a.v.Local && (id == 3 || id == 5) || p.Table.Mode != 0 && id != 0 {
			continue
		}
		spec := fileColumns[id]
		if a.v.Draft {
			if id == 5 {
				continue
			}
			if id == 3 {
				spec.key, spec.field, spec.label, spec.width = "origin", "Origin", "原位置", 168
			}
		}
		w := p.Table.Width[id]
		if w == 0 {
			w = spec.width
		}
		direction := 0
		if field == spec.key {
			direction = 1
			if desc {
				direction = -1
			}
		}
		slots[pos] = columnSlot{spec.key, spec.field, a.translate(spec.label), w, id, pos, direction}
	}
	// On narrow windows collapse low-priority automatic columns first.
	sum := func() int {
		n := 0
		for _, c := range slots {
			n += c.Width
		}
		return n
	}
	find := func(id int) *columnSlot {
		for i := range slots {
			if slots[i].ID == id && slots[i].Key != "" {
				return &slots[i]
			}
		}
		return nil
	}
	name := find(0)
	if name == nil {
		return slots
	}
	name.Width = fileColumns[0].floor
	if p.Table.Mode == 0 && p.Table.Width[0] > 0 {
		name.Width = min(p.Table.Width[0], left)
	}
	priority := [...]int{5, 3, 4, 1, 2}
	if a.v.Draft {
		priority = [...]int{5, 4, 1, 3, 2}
	}
	for _, id := range priority {
		if sum() <= left {
			break
		}
		if c := find(id); c != nil && p.Table.Width[id] == 0 && field != c.Key && !(id == 5 && p.visibleColumn(5)) {
			c.Width = 0
		}
	}
	for _, id := range []int{5, 3, 4, 1, 2} {
		if sum() <= left {
			break
		}
		if c := find(id); c != nil && c.Width > 0 {
			c.Width = max(fileColumns[id].floor, c.Width-(sum()-left))
		}
	}
	for _, id := range []int{5, 3, 4, 1, 2} {
		if sum() <= left {
			break
		}
		if c := find(id); c != nil {
			c.Width = 0
		}
	}
	space := max(64, left-sum()+name.Width)
	if want := p.Table.Width[0]; want > 0 && p.Table.Mode == 0 {
		name.Width = min(space, want)
	} else {
		name.Width = space
	}
	return slots
}
func typeName(e entry) string {
	if e.dir {
		return "目录"
	}
	ext := strings.TrimPrefix(path.Ext(e.name), ".")
	if ext == "" || len(ext) > 16 {
		return "文件"
	}
	return strings.ToUpper(ext)
}
func savings(e entry) float64 {
	if e.size <= 0 || e.packed < 0 || e.dir {
		return math.Inf(-1)
	}
	return 100 - 100*float64(e.packed)/float64(e.size)
}
func savingsLabel(e entry) string {
	v := savings(e)
	if math.IsInf(v, 0) {
		return "—"
	}
	var buf [32]byte
	return string(append(strconv.AppendFloat(buf[:0], v, 'f', 1, 64), '%'))
}
