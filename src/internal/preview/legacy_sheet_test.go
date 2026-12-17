package preview

import (
	"context"
	"encoding/binary"
	"math"
	"strings"
	"testing"
)

func TestCachedBIFFCells(t *testing.T) {
	var raw []byte
	record := func(op uint16, b []byte) {
		raw = binary.LittleEndian.AppendUint16(raw, op)
		raw = binary.LittleEndian.AppendUint16(raw, uint16(len(b)))
		raw = append(raw, b...)
	}
	record(0x0809, []byte{0, 6, 5, 0})
	pos := len(raw) + 4
	record(0x85, []byte{0, 0, 0, 0, 0, 0, 1, 0, 'A'})
	record(0xfc, []byte{1, 0, 0, 0, 1, 0, 0, 0, 2, 0, 0, 'a', 'b'})
	record(10, nil)
	binary.LittleEndian.PutUint32(raw[pos:], uint32(len(raw)))
	record(0x0809, []byte{0, 6, 0x10, 0})
	record(0xfd, make([]byte, 10))
	record(0x203, binary.LittleEndian.AppendUint64([]byte{0, 0, 1, 0, 0, 0}, math.Float64bits(83.5)))
	record(10, nil)
	d := &Document{}
	if !d.biffPages(context.Background(), raw) || !strings.Contains(d.ReadingText(), "ab\t83.5") {
		t.Fatal("BIFF text or numeric cell missing")
	}
	if d.biffPages(context.Background(), raw[:len(raw)-1-4]) {
		t.Fatal("truncated BIFF record")
	}
	if rkNumber(201*4+3) != "2.01" {
		t.Fatal("RK scaling")
	}
}

func TestSheetDisplayValues(t *testing.T) {
	f := workbookFormats{styles: []cellFormat{{}, {true, false}, {false, true}}}
	for _, row := range [][3]string{{"46357", "1", "2026-12-01"}, {"0.5", "2", "12:00:00"}, {"9.029999999999999", "0", "9.03"}, {"123456789012345678", "0", "123456789012345678"}} {
		if got := f.value(row[0], row[1]); got != row[2] {
			t.Fatal(row, got)
		}
	}
	f.epoch1904 = true
	if f.value("0", "1") != "1904-01-01" {
		t.Fatal("1904 date system")
	}
}
