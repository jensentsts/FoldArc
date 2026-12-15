//go:build !portable

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const historyAvailable = true

var sequenceProc = user.NewProc("GetClipboardSequenceNumber")

func platformSequence() uintptr { v, _, _ := sequenceProc.Call(); return v }
func winFormat(name string) uintptr {
	p, e := syscall.UTF16PtrFromString(name)
	if e != nil {
		return 0
	}
	id, _, _ := user.NewProc("RegisterClipboardFormatW").Call(uintptr(unsafe.Pointer(p)))
	return id
}

type clipFormat struct {
	id   uintptr
	name string
}
type nativeSnapshot struct {
	files        []string
	pixels, text []byte
	png          bool
	formats      []rawFormat
}

func excluded(name string, data []byte) bool {
	switch strings.ToLower(name) {
	case "excludeclipboardcontentfrommonitorprocessing", "clipboard viewer ignore", "clipboard history ignore", "keepassxc.password", "org.nspasteboard.concealedtype", "application/x-kde-passwordmanagerhint":
		return true
	case "canincludeinclipboardhistory":
		return len(data) < 4 || binary.LittleEndian.Uint32(data) == 0
	}
	return false
}
func canStoreFormat(name string) bool {
	if name == "" || len(name) > 255 || excluded(name, nil) || strings.ContainsAny(name, "\x00\r\n") || strings.HasPrefix(name, "@") {
		return false
	}
	switch strings.ToLower(name) {
	case "png", "canuploadtocloudclipboard", "preferred dropeffect", "performed dropeffect", "logical performed dropeffect", "paste succeeded", "shell idlist array", "shell object offsets", "shell idlist offset", "filecontents", "filegroupdescriptor", "filegroupdescriptorw", "filename", "filenamew", "dataobject", "ole private data", "object descriptor", "link source descriptor", "link source", "ownerlink", "objectlink", "dragimagelist", "isshowinglayered", "cfstr_shellidlist", "usingdefaultdragimage":
		return false
	}
	return true
}

// Hold the clipboard only for the snapshot. Neither decoders nor the store
// ever see a live handle or ask another app to execute an embedded object.
func snapshotWindows(auto, objects bool) (nativeSnapshot, error) {
	var out nativeSnapshot
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, _ := user.NewProc("OpenClipboard").Call(0); ok == 0 {
		return out, errClipBusy
	}
	defer user.NewProc("CloseClipboard").Call()
	enum := user.NewProc("EnumClipboardFormats")
	getName := user.NewProc("GetClipboardFormatNameW")
	var formats []clipFormat
	var id uintptr
	for n := 0; ; n++ {
		if n > 512 {
			return out, errShelfFull
		}
		id, _, _ = enum.Call(id)
		if id == 0 {
			break
		}
		if id < 0xc000 {
			continue
		}
		var name [256]uint16
		k, _, _ := getName.Call(id, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
		if k == 0 {
			continue
		}
		label := syscall.UTF16ToString(name[:k])
		if auto {
			var flag []byte
			if strings.EqualFold(label, "CanIncludeInClipboardHistory") {
				flag, _ = clipboardBytes(id)
			}
			if excluded(label, flag) {
				return out, errSkipClip
			}
		}
		if objects && canStoreFormat(label) {
			formats = append(formats, clipFormat{id, label})
		}
	}
	if has, _, _ := user.NewProc("IsClipboardFormatAvailable").Call(cfHDROP); has != 0 {
		files, e := readDropFiles()
		out.files = files
		return out, e
	}
	left := maxClipboardBytes
	get := func(id uintptr) []byte {
		if left <= 0 || id == 0 {
			return nil
		}
		if has, _, _ := user.NewProc("IsClipboardFormatAvailable").Call(id); has == 0 {
			return nil
		}
		h, _, _ := user.NewProc("GetClipboardData").Call(id)
		n, _, _ := dragKernel.NewProc("GlobalSize").Call(h)
		if n == 0 || n > uintptr(left) {
			return nil
		}
		b, _ := globalBytes(h)
		left -= len(b)
		return b
	}
	out.text = get(cfUnicode)
	// Prioritize the original registered formats over synthesized bitmaps.
	for _, f := range formats {
		if len(out.formats) >= maxShelfObjects-1 {
			break
		}
		if b := get(f.id); len(b) > 0 {
			out.formats = append(out.formats, rawFormat{Name: f.name, Data: b})
		}
	}
	out.pixels = get(winFormat("PNG"))
	out.png = len(out.pixels) > 0
	if !out.png {
		out.pixels = get(cfDIBV5)
		if len(out.pixels) == 0 {
			out.pixels = get(cfDIB)
		}
	}
	return out, nil
}
func platformCapture(auto, objects bool) ([]string, []capture, error) {
	snap, e := snapshotWindows(auto, objects)
	if e != nil {
		return nil, nil, e
	}
	return snap.materialize(auto)
}
func (s nativeSnapshot) materialize(auto bool) ([]string, []capture, error) {
	stamp := time.Now().Format("2006-01-02 150405")
	if len(s.files) > 0 {
		if !auto {
			return s.files, nil, nil
		}
		return nil, []capture{{Name: "文件位置 " + stamp + ".txt", Kind: "文件", Data: []byte(strings.Join(s.files, "\r\n"))}}, nil
	}
	var items []capture
	var base capture
	if len(s.pixels) > 0 {
		convert := dibToPNG
		if s.png {
			convert = pastedImage
		}
		if img, err := convert(s.pixels); err == nil {
			base = capture{Name: "图片 " + stamp + ".png", Kind: "图片", Data: img}
		}
	}
	if txt, err := clipboardText(s.text); err == nil && len(txt) > 0 {
		text := capture{Name: "文本 " + stamp + ".txt", Kind: "文本", Data: txt}
		if len(base.Data) == 0 {
			base = text
		} else if auto {
			base.Extra = append(base.Extra, rawFormat{Name: "@text", Data: s.text})
		} else {
			items = append(items, text)
		}
	}
	if len(s.formats) > 0 {
		if len(base.Data) == 0 {
			base = capture{Name: "对象 " + stamp + ".bin", Kind: "对象", Data: s.formats[0].Data}
			s.formats[0].Data = nil
		}
		base.Extra = append(base.Extra, s.formats...)
		// Application metadata (e.g. a capture tool's editing state)
		// accompanies the pixels; it must not hide an image from Pictures.
		if base.Kind == "文本" {
			for _, f := range s.formats {
				if !strings.EqualFold(f.Name, "HTML Format") && !strings.EqualFold(f.Name, "Rich Text Format") {
					base.Kind = "对象"
					break
				}
			}
		}
	}
	if len(base.Data) == 0 {
		return nil, nil, errors.New("没有可保存的格式，或内容超出单次限制")
	}
	n := len(base.Data)
	for _, f := range base.Extra {
		n += len(f.Data)
	}
	if n > maxClipboardBytes {
		return nil, nil, errShelfFull
	}
	return nil, append([]capture{base}, items...), nil
}

// Build a conventional 32-bit DIB fallback for programs without PNG paste.
func pngDIB(b []byte) []byte {
	cfg, e := png.DecodeConfig(bytes.NewReader(b))
	if e != nil || cfg.Height <= 0 || cfg.Width > maxClipboardPixels/cfg.Height {
		return nil
	}
	im, e := png.Decode(bytes.NewReader(b))
	if e != nil {
		return nil
	}
	w, h := cfg.Width, cfg.Height
	raw := make([]byte, 40+4*w*h)
	put := binary.LittleEndian.PutUint32
	put(raw, 40)
	put(raw[4:], uint32(w))
	put(raw[8:], uint32(-h))
	put(raw[12:], 1|32<<16)
	rgba := &image.NRGBA{Pix: raw[40:], Stride: 4 * w, Rect: image.Rect(0, 0, w, h)}
	draw.Draw(rgba, rgba.Bounds(), im, im.Bounds().Min, draw.Src)
	for i := 40; i < len(raw); i += 4 {
		raw[i], raw[i+2] = raw[i+2], raw[i]
	}
	return raw
}
func platformRestore(in capture) error {
	if in.Kind == "文件" {
		paths := strings.Split(string(in.Data), "\r\n")
		if len(paths) > maxTransferItems {
			return errShelfFull
		}
		for _, p := range paths {
			if !filepath.IsAbs(p) || strings.ContainsAny(p, "\n\r\x00") {
				return errors.New("文件路径无效")
			}
			if _, e := os.Stat(p); e != nil {
				return errors.New("原文件已移动或不可用，记录中仍可查看路径")
			}
		}
		return copyTransfer(paths, dropCopy)
	}
	var blocks []struct{ id, h uintptr }
	defer func() {
		for _, p := range blocks {
			if p.h != 0 {
				dragFree.Call(p.h)
			}
		}
	}()
	put := func(id uintptr, data []byte) error {
		if id == 0 || len(data) == 0 {
			return errors.New("格式无效")
		}
		h, e := clipboardMemory(unsafe.Pointer(&data[0]), uintptr(len(data)))
		runtime.KeepAlive(data)
		if e != nil {
			return e
		}
		blocks = append(blocks, struct{ id, h uintptr }{id, h})
		return nil
	}
	for i, f := range in.Extra {
		if i == 0 && len(f.Data) == 0 && strings.EqualFold(filepath.Ext(in.Name), ".bin") {
			f.Data = in.Data
		}
		if f.Name == "@text" {
			if e := put(cfUnicode, f.Data); e != nil {
				return e
			}
			continue
		}
		if !canStoreFormat(f.Name) {
			return errors.New("此格式不可还原")
		}
		if e := put(winFormat(f.Name), f.Data); e != nil {
			return e
		}
	}
	switch strings.ToLower(filepath.Ext(in.Name)) {
	case ".txt":
		w, e := syscall.UTF16FromString(string(in.Data))
		if e != nil {
			return e
		}
		if e = put(cfUnicode, unsafe.Slice((*byte)(unsafe.Pointer(&w[0])), len(w)*2)); e != nil {
			return e
		}
	case ".png":
		if e := put(winFormat("PNG"), in.Data); e != nil {
			return e
		}
		if data := pngDIB(in.Data); len(data) > 0 {
			if e := put(cfDIB, data); e != nil {
				return e
			}
		}
	}
	if len(blocks) == 0 {
		return errors.New("没有可还原的格式")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, _ := user.NewProc("OpenClipboard").Call(owner); ok == 0 {
		return errClipBusy
	}
	defer user.NewProc("CloseClipboard").Call()
	if ok, _, _ := user.NewProc("EmptyClipboard").Call(); ok == 0 {
		return errClipBusy
	}
	for i, p := range blocks {
		if ok, _, _ := user.NewProc("SetClipboardData").Call(p.id, p.h); ok == 0 {
			return fmt.Errorf("仅还原了 %d 种格式", i)
		}
		blocks[i].h = 0
	}
	return nil
}
