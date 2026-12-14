//go:build !portable

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func testDIB() []byte {
	b := make([]byte, 48)
	binary.LittleEndian.PutUint32(b, 40)
	binary.LittleEndian.PutUint32(b[4:], 1)
	binary.LittleEndian.PutUint32(b[8:], 2)
	binary.LittleEndian.PutUint16(b[12:], 1)
	binary.LittleEndian.PutUint16(b[14:], 24)
	b[40], b[46] = 255, 255
	return b
}

func TestPasteImageAndTextIntoZip(t *testing.T) {
	a := newApp()
	defer a.shutdown()
	root := t.TempDir()
	a.cfg.TempRoot = tempRoot(root)
	a.act(command{Op: "new"})
	path := filepath.Join(root, "source.txt")
	must(t, os.WriteFile(path, []byte("keep"), 0600))
	a.stage([]string{path})
	var text bytes.Buffer
	must(t, binary.Write(&text, binary.LittleEndian, utf16.Encode([]rune("剪贴板📎\r\n下一行\x00ignored"))))
	parts := []pastePart{{name: ".png", data: testDIB(), convert: dibToPNG}, {name: ".txt", data: text.Bytes(), convert: clipboardText}}
	for range 2 {
		a.stagePaste(parts)
		waitView(t, a, func() bool { return !a.v.Busy })
	}
	if len(a.files) != 5 || len(a.pasted) != 4 || a.v.Rows[1].Origin != "剪贴板" || a.v.Rows[0].Origin == "剪贴板" {
		t.Fatal(a.v.Status, a.files)
	}
	file := filepath.Join(root, "result.zip")
	must(t, pack(context.Background(), a.files, file, "fast", nil))
	z, err := zip.OpenReader(file)
	must(t, err)
	defer z.Close()
	if len(z.File) != 5 {
		t.Fatal("wrong count", len(z.File))
	}
	seen := map[string]bool{}
	for _, f := range z.File {
		if seen[f.Name] || strings.Contains(f.Name, "/") {
			t.Fatal(f.Name)
		}
		seen[f.Name] = true
		r, err := f.Open()
		must(t, err)
		b, err := io.ReadAll(r)
		must(t, err)
		must(t, r.Close())
		if strings.HasSuffix(f.Name, ".png") {
			_, err = pastedImage(b)
			must(t, err)
			im, err := png.Decode(bytes.NewReader(b))
			must(t, err)
			red, _, _, alpha := im.At(0, 0).RGBA()
			_, _, blue, _ := im.At(0, 1).RGBA()
			if red != 65535 || blue != 65535 || alpha != 65535 {
				t.Fatal("inverted DIB")
			}
		} else if f.Name != "source.txt" && string(b) != "剪贴板📎\r\n下一行" {
			t.Fatal(string(b))
		}
	}
	snapshot := a.files[1]
	stepHistory(t, a, "browseSources", "list")
	stepHistory(t, a, "joinDraft", "create")
	if len(a.files) != 5 || len(a.pasted) != 4 || a.files[1] != snapshot {
		t.Fatal("clipboard items lost while browsing")
	}
	a.act(command{Op: "remove", Index: 1})
	if _, err := os.Stat(snapshot); !os.IsNotExist(err) {
		t.Fatal("removed snapshot left behind")
	}
	a.act(command{Op: "home"})
	if _, err := os.Stat(filepath.Dir(snapshot)); !os.IsNotExist(err) {
		t.Fatal("paste folder left behind")
	}
	stepHistory(t, a, "backDir", "create")
	if len(a.files) != 1 || a.files[0] != path {
		t.Fatal("expired paste appeared in history")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatal("changed real input")
	}
}

func TestInvalidClipboardData(t *testing.T) {
	for _, bad := range [][]byte{nil, testDIB()[:42], bytes.Repeat([]byte{255}, 128)} {
		if _, err := dibToPNG(bad); err == nil {
			t.Fatal("invalid DIB accepted")
		}
		if _, err := pastedImage(bad); err == nil {
			t.Fatal("invalid PNG accepted")
		}
	}
	b := testDIB()
	binary.LittleEndian.PutUint32(b[8:], 0xfffffffe)
	binary.LittleEndian.PutUint16(b[14:], 32)
	out, err := dibToPNG(b)
	must(t, err)
	img, err := png.Decode(bytes.NewReader(out))
	must(t, err)
	_, _, blue, alpha := img.At(0, 0).RGBA()
	if blue != 65535 || alpha != 65535 {
		t.Fatal("top-down DIB")
	}
}

func TestCreatePasteShortcut(t *testing.T) {
	var called int
	m := listMouse{a: newApp(), creating: func() bool { return true }, enqueue: func(c command) {
		if c.Op == "paste" {
			called++
		}
	}, ui: func(_ string, _ ...uintptr) uintptr { return 1 }, enabled: func() bool { return false }}
	if !m.shortcut('V', true, false, false) || called != 1 {
		t.Fatal("missing create paste")
	}
	m.sourceInput = 42
	if m.shortcut('V', true, false, false) || called != 1 {
		t.Fatal("intercepted field paste")
	}
}
