package main

import (
	"encoding/binary"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/ulikunitz/xz/lzma"
)

// 7z uses high prefix bits to encode the number of following low-order bytes.
type sevenHeader []byte

func (h *sevenHeader) add(b ...byte) { *h = append(*h, b...) }
func (h *sevenHeader) num(v uint64) {
	first, mask := byte(0), byte(0x80)
	for i := 0; i < 8; i++ {
		if v < uint64(1)<<(7*(i+1)) {
			h.add(first | byte(v>>(8*i)))
			break
		}
		first |= mask
		mask >>= 1
		if i == 7 {
			h.add(first)
		}
	}
	for ; first != 0; first <<= 1 {
		h.add(byte(v))
		v >>= 8
	}
}
func (h *sevenHeader) property(id byte, p []byte) {
	h.add(id)
	h.num(uint64(len(p)))
	h.add(p...)
}
func (h *sevenHeader) bit(i int, yes bool) {
	if i%8 == 0 {
		h.add(0)
	}
	if yes {
		(*h)[i/8] |= 128 >> uint(i%8)
	}
}

type sevenBlock struct {
	packed, raw int64
	sizes       []int64
	checks      []uint32
}
type packedCounter struct {
	io.Writer
	n int64
}

func (c *packedCounter) Write(p []byte) (int, error) {
	n, err := c.Writer.Write(p)
	c.n += int64(n)
	return n, err
}

// One decoder per block. Limit solid blocks so previewing a small late file
// does not require decoding everything else in a large photo collection.
func write7z(dst io.Writer, list []packInput, mode string, m *meter) error {
	if _, err := dst.Write(make([]byte, 32)); err != nil {
		return err
	}
	coder := []byte{0x01, 0x00} // Copy
	dict := 20
	if mode == "fast" {
		dict = 16
	} else if mode == "max" {
		dict = 22
	}
	if mode != "store" {
		coder = []byte{0x21, 0x21, 1, byte(dict)}
	}
	var blocks []sevenBlock
	data := &packedCounter{Writer: dst}
	var names, attrs, times, empty, emptyFiles sevenHeader
	names.add(0)
	attrs.add(1, 0)
	times.add(1, 0)
	var inputs []packInput
	ne := 0
	le := binary.LittleEndian
	for i, in := range list {
		for _, r := range utf16.Encode([]rune(strings.TrimSuffix(in.name, "/") + "\x00")) {
			names = le.AppendUint16(names, r)
		}
		attr := uint32(32)
		if in.info.IsDir() {
			attr = 16
		}
		attrs = le.AppendUint32(attrs, attr)
		t := in.info.ModTime()
		times = le.AppendUint64(times, uint64((t.Unix()+11644473600)*10000000+int64(t.Nanosecond()/100)))
		skip := in.info.IsDir() || in.info.Size() == 0
		empty.bit(i, skip)
		if skip {
			emptyFiles.bit(ne, !in.info.IsDir())
			ne++
		} else {
			inputs = append(inputs, in)
		}
	}
	for len(inputs) > 0 {
		if err := m.ctx.Err(); err != nil {
			return err
		}
		var b sevenBlock
		var w io.Writer = data
		start := data.n
		if mode != "store" {
			enc, err := (lzma.Writer2Config{DictCap: 2 << (dict/2 + 11)}).NewWriter2(data)
			if err != nil {
				return err
			}
			w = enc
		}
		for len(inputs) > 0 {
			in := inputs[0]
			size := in.info.Size()
			if b.raw != 0 && (b.raw+size > 32<<20 || len(b.sizes) >= 512) {
				break
			}
			sum := crc32.NewIEEE()
			if err := in.copyTo(m, io.MultiWriter(w, sum)); err != nil {
				return err
			}
			b.sizes = append(b.sizes, size)
			b.raw += size
			b.checks = append(b.checks, sum.Sum32())
			inputs = inputs[1:]
		}
		if enc, ok := w.(*lzma.Writer2); ok {
			if err := enc.Close(); err != nil {
				return err
			}
		}
		b.packed = data.n - start
		blocks = append(blocks, b)
	}
	h := sevenHeader{1} // Header
	if len(blocks) > 0 {
		h.add(4, 6, 0)
		h.num(uint64(len(blocks)))
		h.add(9)
		for _, b := range blocks {
			h.num(uint64(b.packed))
		}
		h.add(0, 7, 11)
		h.num(uint64(len(blocks)))
		h.add(0)
		for range blocks {
			h.add(1)
			h.add(coder...)
		}
		h.add(12)
		for _, b := range blocks {
			h.num(uint64(b.raw))
		}
		h.add(0, 8, 13)
		for _, b := range blocks {
			h.num(uint64(len(b.sizes)))
		}
		h.add(9)
		for _, b := range blocks {
			for _, size := range b.sizes[:len(b.sizes)-1] {
				h.num(uint64(size))
			}
		}
		h.add(10, 1)
		for _, b := range blocks {
			for _, crc := range b.checks {
				h = le.AppendUint32(h, crc)
			}
		}
		h.add(0, 0)
	}
	h.add(5)
	h.num(uint64(len(list)))
	if ne > 0 {
		h.property(14, empty)
		h.property(15, emptyFiles)
	}
	h.property(17, names)
	h.property(20, times)
	h.property(21, attrs)
	h.add(0, 0)
	if _, err := dst.Write(h); err != nil {
		return err
	}
	start := le.AppendUint64(nil, uint64(data.n))
	start = le.AppendUint64(start, uint64(len(h)))
	start = le.AppendUint32(start, crc32.ChecksumIEEE(h))
	prefix := le.AppendUint32([]byte("7z\xbc\xaf\x27\x1c\x00\x04"), crc32.ChecksumIEEE(start))
	if err := m.ctx.Err(); err != nil {
		return err
	}
	_, err := dst.(io.WriterAt).WriteAt(append(prefix, start...), 0)
	return err
}

// The first volume is still private. Backpatch the 7z start header without
// keeping a second copy of compressed data, even on a multi-volume write.
func (w *volumeWriter) WriteAt(p []byte, off int64) (int, error) {
	if off < 0 || off+int64(len(p)) > min(w.limit, int64(32)) {
		return 0, io.ErrShortWrite
	}
	if w.count == 1 {
		return w.part.WriteAt(p, off)
	}
	f, err := os.OpenFile(volumePath(filepath.Join(w.staging, "part"), 1), os.O_WRONLY, 0)
	if err != nil {
		return 0, err
	}
	n, x := f.WriteAt(p, off)
	err = f.Close()
	if x != nil {
		return n, x
	}
	return n, err
}
