//go:build !portable

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"runtime"
	"unicode/utf16"
	"unsafe"
)

const (
	cfDIB     = 8
	cfUnicode = 13
	cfDIBV5   = 17
)

// The caller owns the open clipboard. Copy only the requested format and
// release it before decoding, writing a snapshot or enumerating directories.
func clipboardBytes(format uintptr) ([]byte, error) {
	if format == 0 {
		return nil, nil
	}
	h, _, _ := user.NewProc("GetClipboardData").Call(format)
	return globalBytes(h)
}

func globalBytes(h uintptr) ([]byte, error) {
	if h == 0 {
		return nil, nil
	}
	n, _, _ := dragKernel.NewProc("GlobalSize").Call(h)
	if n == 0 {
		return nil, nil
	}
	if n > maxClipboardBytes {
		return nil, errors.New("剪贴板内容过大")
	}
	ptr, _, _ := dragLock.Call(h)
	if ptr == 0 {
		return nil, errors.New("剪贴板暂时不可用")
	}
	defer dragUnlock.Call(h)
	data := make([]byte, int(n))
	dragCopyMemory.Call(uintptr(unsafe.Pointer(&data[0])), ptr, n)
	return data, nil
}

func clipboardSources() ([]string, []pastePart, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, _ := user.NewProc("OpenClipboard").Call(owner); ok == 0 {
		return nil, nil, errors.New("剪贴板暂时不可用")
	}
	defer user.NewProc("CloseClipboard").Call()
	if has, _, _ := user.NewProc("IsClipboardFormatAvailable").Call(cfHDROP); has != 0 {
		files, err := readDropFiles()
		return files, nil, err
	}
	var parts []pastePart
	format, _, _ := user.NewProc("RegisterClipboardFormatW").Call(uintptr(unsafe.Pointer(wide("PNG"))))
	for _, id := range []uintptr{format, cfDIBV5, cfDIB} {
		b, err := clipboardBytes(id)
		if err != nil {
			return nil, nil, err
		}
		if len(b) == 0 {
			continue
		}
		convert := dibToPNG
		if id == format {
			convert = pastedImage
		}
		parts = append(parts, pastePart{name: ".png", data: b, convert: convert})
		break
	}
	b, err := clipboardBytes(cfUnicode)
	if err != nil {
		return nil, nil, err
	}
	if len(b) >= 2 && binary.LittleEndian.Uint16(b) != 0 {
		parts = append(parts, pastePart{name: ".txt", data: b, convert: clipboardText})
	}
	return nil, parts, nil
}

func (a *app) pasteFromClipboard() {
	files, parts, err := clipboardSources()
	if err != nil {
		a.status(err.Error(), true)
		return
	}
	if len(files) > 0 {
		if a.v.HasArchive {
			a.addToBook(files)
			return
		}
		a.stage(files)
		return
	}
	a.stagePaste(parts)
}

func clipboardText(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	for len(b) >= 2 {
		c := rune(binary.LittleEndian.Uint16(b))
		b = b[2:]
		if c == 0 {
			break
		}
		if utf16.IsSurrogate(c) {
			r := rune(0xfffd)
			if len(b) >= 2 {
				r = utf16.DecodeRune(c, rune(binary.LittleEndian.Uint16(b)))
			}
			if r != 0xfffd {
				b = b[2:]
			}
			c = r
		}
		buf.WriteRune(c)
	}
	return buf.Bytes(), nil
}

// Windows supplies packed DIBs without a BMP file header. Account for the
// orientation, padded scan lines, optional color masks and unused alpha byte.
func dibToPNG(data []byte) ([]byte, error) {
	if len(data) < 40 {
		return nil, errClipboardImage
	}
	u := func(i int) int { return int(binary.LittleEndian.Uint32(data[i:])) }
	header, w, h := u(0), int(int32(u(4))), int(int32(u(8)))
	top := h < 0
	if top {
		h = -h
	}
	bits := int(binary.LittleEndian.Uint16(data[14:]))
	if header < 40 || header > len(data) || w <= 0 || h <= 0 || w > maxClipboardPixels/h ||
		binary.LittleEndian.Uint16(data[12:]) != 1 || bits != 24 && bits != 32 {
		return nil, errClipboardImage
	}
	offset := header + u(32)*4
	switch u(16) {
	case 0:
	case 3:
		if header == 40 {
			offset += 12
		}
		if len(data) < 52 || header != 40 && header < 52 || u(40) != 0xff0000 || u(44) != 0xff00 || u(48) != 0xff {
			return nil, errClipboardImage
		}
	default:
		return nil, errClipboardImage
	}
	step := bits / 8
	stride := (w*step + 3) &^ 3
	if offset > len(data) || stride*h > len(data)-offset {
		return nil, errClipboardImage
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	var alpha byte
	for y := 0; y < h; y++ {
		line := h - 1 - y
		if top {
			line = y
		}
		in := data[offset+line*stride:]
		out := img.Pix[y*img.Stride:]
		for x := 0; x < w; x++ {
			i, j := x*step, x*4
			out[j], out[j+1], out[j+2] = in[i+2], in[i+1], in[i]
			if step == 4 {
				out[j+3] = in[i+3]
				alpha |= in[i+3]
			}
		}
	}
	if alpha == 0 {
		for j := 3; j < len(img.Pix); j += 4 {
			img.Pix[j] = 255
		}
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
