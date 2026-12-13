package main

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"strings"
)

// RAR 5.0, method 0, following the public RARLAB file format specification.
// CRC covers the encoded header size as well as the remaining header bytes.
func rarBlock(w io.Writer, body []byte) error {
	buf := binary.AppendUvarint(make([]byte, 4), uint64(len(body)))
	buf = append(buf, body...)
	binary.LittleEndian.PutUint32(buf, crc32.ChecksumIEEE(buf[4:]))
	_, err := w.Write(buf)
	return err
}

func writeRAR(w io.Writer, list []packInput, m *meter) error {
	if _, err := io.WriteString(w, "Rar!\x1a\x07\x01\x00"); err != nil {
		return err
	}
	if err := rarBlock(w, []byte{1, 0, 0}); err != nil {
		return err
	}
	check := &meter{ctx: m.ctx}
	for _, in := range list {
		if err := m.ctx.Err(); err != nil {
			return err
		}
		name := strings.TrimSuffix(in.name, "/")
		flags, attrs := byte(6), byte(32)
		sum := crc32.NewIEEE()
		size := uint64(in.info.Size())
		if in.info.IsDir() {
			flags, attrs, size = 3, 16, 0
		} else if err := in.copyTo(check, sum); err != nil {
			return err
		}
		crc := sum.Sum32()
		h := binary.AppendUvarint([]byte{2, 2}, size)
		h = binary.AppendUvarint(append(h, flags), size)
		h = binary.LittleEndian.AppendUint32(append(h, attrs), uint32(in.info.ModTime().Unix()))
		if flags&4 != 0 {
			h = binary.LittleEndian.AppendUint32(h, crc)
		}
		h = binary.AppendUvarint(append(h, 0, 0), uint64(len(name)))
		if err := rarBlock(w, append(h, name...)); err != nil {
			return err
		}
		if !in.info.IsDir() {
			sum.Reset()
			if err := in.copyTo(m, io.MultiWriter(w, sum)); err != nil {
				return err
			}
			if sum.Sum32() != crc {
				return errors.New("源文件在压缩时发生变化")
			}
		}
	}
	return rarBlock(w, []byte{5, 0, 0})
}
