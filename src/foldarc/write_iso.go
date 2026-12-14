package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

const isoSector = 2048
const isoExtent = 0xfffff800 // Last whole sector under 4 GiB.

type isoNode struct {
	in          packInput
	parent      *isoNode
	children    []*isoNode
	id          []byte
	number      uint16
	start, size int64
	mod         time.Time
	dir         bool
}
type isoTree struct {
	joliet                      bool
	dirs, files                 []*isoNode
	tableLE, tableBE, tableSize int64
}

func wideISO(s string) []byte {
	var b []byte
	for _, ch := range utf16.Encode([]rune(s)) {
		b = binary.BigEndian.AppendUint16(b, ch)
	}
	return b
}
func isoRound(n int64) int64 { return (n + isoSector - 1) / isoSector * isoSector }
func iso16(dst []byte, n int64) {
	binary.LittleEndian.PutUint16(dst, uint16(n))
	binary.BigEndian.PutUint16(dst[2:], uint16(n))
}
func iso32(dst []byte, n int64) {
	binary.LittleEndian.PutUint32(dst, uint32(n))
	binary.BigEndian.PutUint32(dst[4:], uint32(n))
}

// Build separate ISO 9660 and Joliet directory trees referencing the same
// payload. Primary identifiers are deterministic, collision-free 8.3 aliases.
func layoutISO(list []packInput, wide bool, cursor *int64, now time.Time) (*isoTree, error) {
	root := &isoNode{id: []byte{0}, dir: true, mod: now, number: 1}
	root.parent = root
	t := &isoTree{joliet: wide, dirs: []*isoNode{root}}
	byPath := map[string]*isoNode{".": root}
	for i, in := range list {
		full := strings.TrimSuffix(in.name, "/")
		base := path.Base(full)
		p := byPath[path.Dir(full)]
		if p == nil || strings.Count(full, "/") > 127 {
			return nil, errors.New("ISO 目录层级过深")
		}
		n := &isoNode{in: in, dir: in.info.IsDir(), parent: p, mod: in.info.ModTime().UTC()}
		if wide {
			n.id = wideISO(base)
			if len(n.id) > 128 || strings.HasSuffix(base, ".") || strings.Contains(base, ";") {
				return nil, fmt.Errorf("Joliet 文件名须在 64 个字符内且不含分号或末尾句点 %s", base)
			}
		} else {
			n.id = []byte(fmt.Sprintf("D%07X", i))
			if !n.dir {
				ext := strings.ToUpper(strings.TrimPrefix(path.Ext(base), "."))
				if len(ext) > 3 || strings.Trim(ext, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_") != "" {
					ext = "BIN"
				}
				n.id = []byte(fmt.Sprintf("F%07X.%s;1", i, ext))
			}
		}
		p.children = append(p.children, n)
		if n.dir {
			byPath[full] = n
		} else {
			n.size = in.info.Size()
			t.files = append(t.files, n)
		}
	}
	// Path table indices are 1-based breadth-first order.
	for i := 0; i < len(t.dirs); i++ {
		d := t.dirs[i]
		sort.Slice(d.children, func(i, j int) bool { return bytes.Compare(d.children[i].id, d.children[j].id) < 0 })
		t.tableSize += int64(8 + (len(d.id)+1)&^1)
		for _, n := range d.children {
			if n.dir {
				if len(t.dirs) >= 65535 {
					return nil, errors.New("ISO 目录数量超出限制")
				}
				t.dirs = append(t.dirs, n)
				n.number = uint16(len(t.dirs))
			}
		}
	}
	t.tableLE = *cursor
	*cursor += isoRound(t.tableSize) / isoSector
	t.tableBE = *cursor
	*cursor += isoRound(t.tableSize) / isoSector
	for _, d := range t.dirs {
		d.start = *cursor
		d.size = d.records(nil)
		if d.size > 64<<20 {
			return nil, errors.New("ISO 目录过大")
		}
		*cursor += d.size / isoSector
	}
	return t, nil
}

func (n *isoNode) record(b []byte, id []byte, off int64) {
	b[0] = byte((34 + len(id)) &^ 1)
	iso32(b[2:], n.start+off/isoSector)
	iso32(b[10:], min(isoExtent, n.size-off))
	dt := n.mod
	copy(b[18:], []byte{byte(dt.Year() - 1900), byte(dt.Month()), byte(dt.Day()), byte(dt.Hour()), byte(dt.Minute()), byte(dt.Second()), 0})
	if n.dir {
		b[25] = 2
	} else if n.size-off > isoExtent {
		b[25] = 128
	}
	iso16(b[28:], 1)
	b[32] = byte(len(id))
	copy(b[33:], id)
}
func (d *isoNode) records(b []byte) int64 {
	pos := int64(0)
	add := func(n *isoNode, id []byte, off int64) {
		l := int64((34 + len(id)) &^ 1)
		if pos%isoSector+l > isoSector {
			pos = isoRound(pos)
		}
		if b != nil {
			n.record(b[pos:pos+l], id, off)
		}
		pos += l
	}
	add(d, []byte{0}, 0)
	add(d.parent, []byte{1}, 0)
	for _, n := range d.children {
		add(n, n.id, 0)
		if !n.dir {
			for off := int64(isoExtent); off < n.size; off += isoExtent {
				add(n, n.id, off)
			}
		}
	}
	return isoRound(pos)
}
func (t *isoTree) descriptor(count int64, now time.Time) []byte {
	b := make([]byte, isoSector)
	copy(b, "\x01CD001\x01")
	writeText := func(d []byte, s string) {
		for i := range d {
			d[i] = ' '
		}
		if t.joliet {
			for i := 0; i < len(d); i += 2 {
				d[i] = 0
			}
			copy(d, wideISO(s))
		} else {
			copy(d, s)
		}
	}
	writeText(b[8:40], "")
	writeText(b[40:72], "FOLDARC")
	if t.joliet {
		b[0] = 2
		copy(b[88:], "%/E")
	}
	iso32(b[80:], count)
	iso16(b[120:], 1)
	iso16(b[124:], 1)
	iso16(b[128:], isoSector)
	iso32(b[132:], t.tableSize)
	binary.LittleEndian.PutUint32(b[140:], uint32(t.tableLE))
	binary.BigEndian.PutUint32(b[148:], uint32(t.tableBE))
	t.dirs[0].record(b[156:190], []byte{0}, 0)
	writeText(b[190:574], "")
	writeText(b[574:702], "FOLDARC")
	writeText(b[702:813], "")
	stamp := now.Format("20060102150405") + "00"
	copy(b[813:], stamp)
	copy(b[830:], stamp)
	copy(b[847:], "0000000000000000")
	copy(b[864:], stamp)
	b[881] = 1
	return b
}
func (t *isoTree) table(order binary.ByteOrder) []byte {
	buf := make([]byte, isoRound(t.tableSize))
	b := buf
	for _, d := range t.dirs {
		b[0] = byte(len(d.id))
		order.PutUint32(b[2:], uint32(d.start))
		order.PutUint16(b[6:], d.parent.number)
		copy(b[8:], d.id)
		b = b[8+(len(d.id)+1)&^1:]
	}
	return buf
}
func writeISO(w io.Writer, list []packInput, m *meter) error {
	now := time.Now().UTC()
	cursor := int64(19)
	primary, err := layoutISO(list, false, &cursor, now)
	if err != nil {
		return err
	}
	joliet, err := layoutISO(list, true, &cursor, now)
	if err != nil {
		return err
	}
	for i, n := range primary.files {
		n.start = cursor
		joliet.files[i].start = cursor
		cursor += isoRound(n.size) / isoSector
	}
	if cursor > 0xffffffff {
		return errors.New("ISO 总大小超过 8 TiB")
	}
	end := make([]byte, isoSector)
	copy(end, "\xffCD001\x01")
	for _, p := range [][]byte{make([]byte, 16*isoSector), primary.descriptor(cursor, now), joliet.descriptor(cursor, now), end} {
		if _, err = w.Write(p); err != nil {
			return err
		}
	}
	for _, tree := range []*isoTree{primary, joliet} {
		for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
			if _, err = w.Write(tree.table(order)); err != nil {
				return err
			}
		}
		for _, d := range tree.dirs {
			if err = m.ctx.Err(); err != nil {
				return err
			}
			b := make([]byte, d.size)
			d.records(b)
			if _, err = w.Write(b); err != nil {
				return err
			}
		}
	}
	var pad [isoSector]byte
	for _, n := range primary.files {
		if err = n.in.copyTo(m, w); err != nil {
			return err
		}
		if extra := isoRound(n.size) - n.size; extra > 0 {
			if _, err = w.Write(pad[:extra]); err != nil {
				return err
			}
		}
	}
	return m.ctx.Err()
}
