package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
)

// Decode a static image only after bounding its dimensions. Cursor/icon
// directories and QOI headers have a different structure from image.Decode.
func decodePhoto(data []byte) (result image.Image, failure error) {
	// A malformed decoder input must not take down the gallery worker.
	defer func() {
		if recover() != nil {
			result = nil
			failure = errors.New("无法解码图片")
		}
	}()
	if bytes.HasPrefix(data, []byte("qoif")) {
		return decodeQOI(data)
	}
	if len(data) >= 6 && data[0] == 0 && data[1] == 0 && (data[2] == 1 || data[2] == 2) && data[3] == 0 {
		return decodeIcon(data)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 40000000/cfg.Height {
		return nil, errors.New("超过 4000 万像素，请使用外部看图")
	}
	im, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if im.Bounds().Dx() != cfg.Width || im.Bounds().Dy() != cfg.Height {
		return nil, errors.New("图像尺寸不一致")
	}
	return im, nil
}

func decodeIcon(data []byte) (image.Image, error) {
	le := binary.LittleEndian
	n := int(le.Uint16(data[4:]))
	if n == 0 || n > 1024 || len(data) < 6+16*n {
		return nil, errors.New("无效的图标目录")
	}
	var best image.Image
	area := 0
	for i := 0; i < n; i++ {
		e := data[6+16*i:]
		start, size := int(le.Uint32(e[12:])), int(le.Uint32(e[8:]))
		if start < 6+16*n || size < 40 || start > len(data)-size {
			continue
		}
		w, h := int(e[0]), int(e[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		if w*h <= area {
			continue
		}
		raw := data[start : start+size]
		if bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")) {
			cfg, err := png.DecodeConfig(bytes.NewReader(raw))
			if err != nil || cfg.Width != w || cfg.Height != h {
				continue
			}
			im, err := png.Decode(bytes.NewReader(raw))
			if err == nil {
				best = im
				area = w * h
			}
			continue
		}
		// Uncompressed 32-bit DIB, stored bottom-up with a separate 1-bit AND mask.
		if le.Uint32(raw) != 40 || int(le.Uint32(raw[4:])) != w || int(le.Uint32(raw[8:])) != 2*h || le.Uint16(raw[14:]) != 32 || le.Uint32(raw[16:]) != 0 || size < 40+w*h*4 {
			continue
		}
		im := image.NewNRGBA(image.Rect(0, 0, w, h))
		hasAlpha := false
		for j := 0; j < w*h; j++ {
			p := raw[40+4*j:]
			hasAlpha = hasAlpha || p[3] != 0
			im.SetNRGBA(j%w, h-1-j/w, color.NRGBA{p[2], p[1], p[0], p[3]})
		}
		if !hasAlpha {
			mask := raw[40+w*h*4:]
			stride := (w + 31) / 32 * 4
			if len(mask) < stride*h {
				continue
			}
			for j := 0; j < w*h; j++ {
				if mask[(h-1-j/w)*stride+(j%w)/8]&(0x80>>uint(j%w%8)) == 0 {
					im.Pix[4*j+3] = 255
				}
			}
		}
		best = im
		area = w * h
	}
	if best == nil {
		return nil, errors.New("图标未包含受支持的 PNG 或 32 位位图")
	}
	return best, nil
}

func decodeQOI(data []byte) (image.Image, error) {
	if len(data) < 23 || data[12] < 3 || data[12] > 4 || data[13] > 1 || !bytes.HasSuffix(data, []byte("\x00\x00\x00\x00\x00\x00\x00\x01")) {
		return nil, errors.New("无效的 QOI 图片")
	}
	w, h := int(binary.BigEndian.Uint32(data[4:])), int(binary.BigEndian.Uint32(data[8:]))
	if w <= 0 || h <= 0 || w > 40000000/h {
		return nil, errors.New("QOI 图片尺寸超限")
	}
	data = data[14 : len(data)-8]
	if len(data)*62 < w*h {
		return nil, io.ErrUnexpectedEOF
	}
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	var lut [64]color.NRGBA
	p := color.NRGBA{A: 255}
	for i := 0; i < w*h; {
		if len(data) == 0 {
			return nil, io.ErrUnexpectedEOF
		}
		op := data[0]
		data = data[1:]
		repeat := 1
		switch {
		case op == 254, op == 255:
			n := 3 + int(op&1)
			if len(data) < n {
				return nil, io.ErrUnexpectedEOF
			}
			p.R, p.G, p.B = data[0], data[1], data[2]
			if n == 4 {
				p.A = data[3]
			}
			data = data[n:]
		case op < 64:
			p = lut[op]
		case op < 128:
			p.R += (op >> 4 & 3) - 2
			p.G += (op >> 2 & 3) - 2
			p.B += (op & 3) - 2
		case op < 192:
			if len(data) == 0 {
				return nil, io.ErrUnexpectedEOF
			}
			dg := (op & 63) - 32
			p.R += dg + (data[0] >> 4) - 8
			p.G += dg
			p.B += dg + (data[0] & 15) - 8
			data = data[1:]
		default:
			repeat += int(op & 63)
		}
		if repeat > w*h-i {
			return nil, errors.New("无效的 QOI 游程")
		}
		lut[(p.R*3+p.G*5+p.B*7+p.A*11)&63] = p
		for ; repeat > 0; repeat-- {
			dst := im.Pix[4*i:]
			dst[0], dst[1], dst[2], dst[3] = p.R, p.G, p.B, p.A
			i++
		}
	}
	if len(data) > 0 {
		return nil, errors.New("QOI 数据长度不一致")
	}
	return im, nil
}
