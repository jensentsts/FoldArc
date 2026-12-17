package preview

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/richardlehane/mscfb"
)

// BIFF8 is record based. Do not interpret the compound file's strings as a
// document. Only cached cell values are read, never macros or formula tokens.
func (d *Document) legacySheet(ctx context.Context, raw []byte) bool {
	cf, err := mscfb.New(bytes.NewReader(raw))
	if err != nil {
		return false
	}
	for _, f := range cf.File {
		if f.Name != "Workbook" && f.Name != "Book" {
			continue
		}
		stream, err := io.ReadAll(io.LimitReader(f, (16<<20)+1))
		if err != nil || len(stream) > 16<<20 {
			return false
		}
		return d.biffPages(ctx, stream)
	}
	return false
}

func biffString(b []byte, n int) (string, int) {
	if len(b) < 1 || n < 0 || n > 32767 {
		return "", 0
	}
	flags, i := b[0], 1
	tail := 0
	if flags&8 != 0 {
		if len(b) < i+2 {
			return "", 0
		}
		tail = 4 * int(binary.LittleEndian.Uint16(b[i:]))
		i += 2
	}
	if flags&4 != 0 {
		if len(b) < i+4 {
			return "", 0
		}
		ext := binary.LittleEndian.Uint32(b[i:])
		if ext > uint32(len(b)) {
			return "", 0
		}
		tail += int(ext)
		i += 4
	}
	size := n * (1 + int(flags&1))
	if i+size+tail > len(b) {
		return "", 0
	}
	chars := make([]uint16, n)
	for j := range chars {
		if flags&1 == 0 {
			chars[j] = uint16(b[i+j])
		} else {
			chars[j] = binary.LittleEndian.Uint16(b[i+2*j:])
		}
	}
	return strings.ReplaceAll(string(utf16.Decode(chars)), "\x00", "�"), i + size + tail
}

func rkNumber(v uint32) string {
	x := math.Float64frombits(uint64(v&^3) << 32)
	if v&2 != 0 {
		x = float64(int32(v) >> 2)
	}
	if v&1 != 0 {
		x /= 100
	}
	return strconv.FormatFloat(x, 'g', -1, 64)
}

func (d *Document) biffPages(ctx context.Context, stream []byte) bool {
	le := binary.LittleEndian
	if len(stream) < 8 || le.Uint16(stream) != 0x0809 || le.Uint16(stream[4:]) != 0x600 {
		return false
	}
	var labels, shared []string
	offsets := map[uint32]int{}
	var grid sheetGrid
	sheet := -1
	for offset := 0; offset+4 <= len(stream) && !grid.full(); {
		if ctx.Err() != nil {
			return false
		}
		op, n := le.Uint16(stream[offset:]), int(le.Uint16(stream[offset+2:]))
		start := offset
		offset += 4
		if offset+n > len(stream) {
			return false
		}
		b := stream[offset : offset+n]
		offset += n
		switch op {
		case 0x002f:
			return false // FILEPASS
		case 0x0085: // BOUNDSHEET
			if len(b) >= 8 && b[5] == 0 && len(labels) < 4096 {
				title, used := biffString(b[7:], int(b[6]))
				if used == 0 {
					return false
				}
				offsets[le.Uint32(b)] = len(labels)
				labels = append(labels, title)
			}
		case 0x00fc: // SST. Never decode a partial string across unsupported continuations.
			if len(b) >= 8 {
				count := le.Uint32(b[4:])
				for j := 8; j+3 <= len(b) && len(shared) < 90000 && uint32(len(shared)) < count; {
					value, used := biffString(b[j+2:], int(le.Uint16(b[j:])))
					if used == 0 {
						break
					}
					j += used + 2
					shared = append(shared, value)
				}
				grid.partial = uint32(len(shared)) != count
			}
		case 0x0809:
			sheet = -1
			if len(b) >= 4 && le.Uint16(b[2:]) == 0x10 {
				if i, ok := offsets[uint32(start)]; ok {
					sheet = i
				}
			}
		case 0x000a:
			sheet = -1
		default:
			if sheet < 0 || len(b) < 6 {
				continue
			}
			x, y := int(le.Uint16(b[2:])), int(le.Uint16(b))
			switch {
			case op == 0xfd && len(b) >= 10:
				index := le.Uint32(b[6:])
				if uint64(index) < uint64(len(shared)) {
					grid.add(sheet, x, y, shared[index])
				}
			case op == 0x204 && len(b) >= 9:
				val, _ := biffString(b[8:], int(le.Uint16(b[6:])))
				grid.add(sheet, x, y, val)
			case (op == 0x203 || op == 6) && len(b) >= 14:
				if op == 6 && le.Uint16(b[12:]) == 0xffff {
					grid.partial = true
					continue
				}
				grid.add(sheet, x, y, strconv.FormatFloat(math.Float64frombits(le.Uint64(b[6:])), 'g', -1, 64))
			case op == 0x27e && len(b) >= 10:
				grid.add(sheet, x, y, rkNumber(le.Uint32(b[6:])))
			case op == 0xbd && len(b) >= 12:
				for j := 6; j+4 <= len(b)-2 && !grid.full(); j += 6 {
					grid.add(sheet, x, y, rkNumber(le.Uint32(b[j:])))
					x++
				}
			case op == 0x205 && len(b) >= 8 && b[7] == 0:
				grid.add(sheet, x, y, strings.ToUpper(strconv.FormatBool(b[6] != 0)))
			}
		}
	}
	return d.gridPages(ctx, &grid, labels)
}

func embeddedSheet(ctx context.Context, raw []byte) *Document {
	cf, err := mscfb.New(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	for _, f := range cf.File {
		if f.Name != "Package" {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, (8<<20)+1))
		if err != nil || len(data) > 8<<20 || !bytes.HasPrefix(data, []byte("PK")) {
			return nil
		}
		return Open(ctx, "xlsx", data)
	}
	return Open(ctx, "xls", raw)
}
