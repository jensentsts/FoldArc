package main

import (
	"encoding/binary"
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

func TestScanBatchRejectsMalformedRecord(t *testing.T) {
	for _, v := range [][3]uint32{{0, 0, 0}, {0, 3, 0}, {0, 10, 0}, {0, 0xffffffff, 0}, {4, 2, 0}, {71, 2, 0}, {72, 2, 0}, {0xfffffff8, 2, 0}, {0, 2, windows.FILE_ATTRIBUTE_REPARSE_POINT}} {
		var data [76]byte
		binary.LittleEndian.PutUint32(data[:], v[0])
		binary.LittleEndian.PutUint32(data[60:], v[1])
		binary.LittleEndian.PutUint32(data[56:], v[2])
		data[68] = 'x'
		s := folderScan{book: &book{local: true}}
		if err := s.readWindowsBatch(t.Context(), data[:]); !errors.Is(err, errScanFallback) {
			t.Fatal(v, err)
		}
	}
}
