//go:build !portable

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestClipExclusions(t *testing.T) {
	if !excluded("ExcludeClipboardContentFromMonitorProcessing", nil) || !excluded("CanIncludeInClipboardHistory", []byte{0, 0, 0, 0}) || excluded("CanIncludeInClipboardHistory", []byte{1, 0, 0, 0}) || canStoreFormat("Ole Private Data") || !canStoreFormat("MathType Native") {
		t.Fatal("incorrect clipboard filtering")
	}
	raw := []byte{1, 0, 2, 99}
	_, items, e := (nativeSnapshot{formats: []rawFormat{{Name: "Custom Embedded", Data: raw}}}).materialize(true)
	if e != nil || len(items) != 1 || !bytes.Equal(items[0].Data, raw) || len(items[0].Extra[0].Data) != 0 {
		t.Fatal("object stored twice", e)
	}
	_, items, e = (nativeSnapshot{files: []string{"missing.txt"}}).materialize(true)
	if e != nil || len(items) != 1 || items[0].File != "" || string(items[0].Data) != "missing.txt" {
		t.Fatal("should store references only")
	}
}

// A private desktop alone would share the user's clipboard. Create a whole
// new non-interactive window station inside a subprocess and verify the name
// before touching any clipboard API. Never fall back to the interactive one.
func TestShelfIsolatedClipboard(t *testing.T) {
	if os.Getenv("FOLDARC_TEST_WINSTA") != "private" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestShelfIsolatedClipboard$", "-test.v")
		cmd.Env = append(os.Environ(), "FOLDARC_TEST_WINSTA=private")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v", out, err)
		}
		if !bytes.Contains(out, []byte("private station round trip passed")) {
			t.Skip(string(out))
		}
		t.Log("private station round trip passed")
		return
	}
	runtime.LockOSThread()
	t.Setenv("FOLDARC_CONFIG_DIR", t.TempDir())
	name := "FoldArcTest-" + rand.Text()
	station, _, err := user.NewProc("CreateWindowStationW").Call(uintptr(unsafe.Pointer(wide(name))), 1, 0xf037f, 0)
	if station == 0 {
		// Non-admin tokens can request an automatically named, newly created station.
		name = ""
		station, _, err = user.NewProc("CreateWindowStationW").Call(0, 1, 0xf037f, 0)
	}
	if station == 0 {
		t.Skip("cannot create isolated station", err)
	}
	if ok, _, e := user.NewProc("SetProcessWindowStation").Call(station); ok == 0 {
		t.Fatal(e)
	}
	active, _, _ := user.NewProc("GetProcessWindowStation").Call()
	var buf [128]uint16
	var n uint32
	ok, _, _ := user.NewProc("GetUserObjectInformationW").Call(active, 2, uintptr(unsafe.Pointer(&buf[0])), 256, uintptr(unsafe.Pointer(&n)))
	actual := readWide(&buf[0])
	if ok == 0 || actual == "" || strings.EqualFold(actual, "WinSta0") || active != station || name != "" && !strings.EqualFold(actual, name) {
		t.Fatal("window station was not isolated")
	}
	d, _, err := user.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(wide("PrivateDesktop"))), 0, 0, 0, 0xf01ff, 0)
	if d == 0 {
		t.Fatal(err)
	}
	if ok, _, err = user.NewProc("SetThreadDesktop").Call(d); ok == 0 {
		t.Fatal(err)
	}
	owner, _, err = user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(wide("STATIC"))), 0, 0, 0, 0, 10, 10, 0, 0, 0, 0)
	if owner == 0 {
		t.Fatal(err)
	}
	defer user.NewProc("DestroyWindow").Call(owner)
	// Nonzero, synthetic byte sequence. Global allocations can include padding.
	raw := []byte{1, 0, 2, 4, 3, 6, 2, 8, 1, 2, 3, 4, 5, 6, 7, 8}
	txt := capture{Name: "自测.txt", Kind: "对象", Data: []byte("测试 ✍ Paste"), Extra: []rawFormat{{Name: "FoldArc Synthetic Object", Data: raw}}}
	must(t, platformRestore(txt))
	_, items, err := platformCapture(true, true)
	if err != nil || len(items) != 1 || !bytes.Equal(items[0].Data, txt.Data) || len(items[0].Extra) < 1 || !bytes.HasPrefix(items[0].Extra[0].Data, raw) {
		t.Fatal("native snapshot", err)
	}
	_, flat, err := platformCapture(true, false)
	if err != nil || len(flat) != 1 || len(flat[0].Extra) != 0 {
		t.Fatal("binary opt out", err)
	}
	cfg := defaults()
	cfg.Clip = pluginPrefs{State: activated, Objects: true}
	store, err := cfg.store(1)
	must(t, err)
	_, err = store.insert(t.Context(), items, nil)
	must(t, err)
	list, err := store.index()
	must(t, err)
	saved, err := store.readCapture(list[0])
	must(t, err)
	must(t, platformRestore(saved))
	_, items, err = platformCapture(true, true)
	if err != nil || len(items) == 0 || !bytes.Equal(items[0].Data, txt.Data) || !bytes.HasPrefix(items[0].Extra[0].Data, raw) {
		t.Fatal("native restore", err)
	}
	const body = "首行  正文\r\n\r\n\t粘贴 📝"
	must(t, copyPathText(body))
	_, texts, err := platformCapture(true, false)
	if err != nil || len(texts) != 1 || texts[0].Kind != "文本" || string(texts[0].Data) != body {
		t.Fatal("plain text copy", err)
	}
	var pix bytes.Buffer
	im := image.NewNRGBA(image.Rect(0, 0, 5, 5))
	im.Set(1, 1, color.NRGBA{1, 2, 3, 255})
	must(t, png.Encode(&pix, im))
	must(t, platformRestore(capture{Name: "sample.png", Kind: "图片", Data: pix.Bytes()}))
	_, pictures, err := platformCapture(true, false)
	if err != nil || len(pictures) == 0 || pictures[0].Kind != "图片" || !bytes.HasPrefix(pictures[0].Data, pix.Bytes()) {
		t.Fatal("png", err)
	}
	path := filepath.Join(t.TempDir(), "test.txt")
	must(t, os.WriteFile(path, []byte("ok"), 0600))
	must(t, platformRestore(capture{Kind: "文件", Data: []byte(path)}))
	paths, _, err := platformCapture(false, true)
	if err != nil || len(paths) != 1 || paths[0] != path {
		t.Fatal("file restore", err)
	}
	a := newApp()
	a.cfg = cfg
	must(t, savePreferences(cfg))
	tick := func() {
		a.plugins.next = time.Time{}
		a.pluginTick()
		timeout := time.After(4 * time.Second)
		for a.plugins.busy {
			select {
			case fn := <-a.update:
				fn()
			case <-timeout:
				t.Fatal("timeout")
			}
		}
	}
	tick()
	// Initializing the watcher must not copy old clipboard contents.
	list, err = store.index()
	must(t, err)
	if len(list) != 1 {
		t.Fatal("initial content captured")
	}
	must(t, platformRestore(capture{Name: "sample.txt", Kind: "文本", Data: []byte("new text")}))
	tick()
	list, err = store.index()
	must(t, err)
	if len(list) != 2 {
		t.Fatal("event not captured", a.plugins.notice)
	}

	for _, f := range []string{"CanIncludeInClipboardHistory", "ExcludeClipboardContentFromMonitorProcessing"} {
		id := winFormat(f)
		if id == 0 {
			t.Fatal("format")
		}
		must(t, setClipboardBytes(id, []uint16{0, 0}, 0))
		_, _, err := platformCapture(true, true)
		if !errors.Is(err, errSkipClip) {
			t.Fatal("private content", err)
		}
		tick()
	}
	list, err = store.index()
	must(t, err)
	if len(list) != 2 {
		t.Fatal("private contents captured")
	}
	t.Log("private station round trip passed")
}

// Exercise real movable Win32 memory blocks and the format conversions even
// on hosts that cannot allocate a private clipboard for the integration test.
func TestNativeMixedClipboardBuffers(t *testing.T) {
	a := newShelfTest(t)
	block := func(data []byte) []byte {
		h, e := clipboardMemory(unsafe.Pointer(&data[0]), uintptr(len(data)))
		runtime.KeepAlive(data)
		must(t, e)
		defer dragFree.Call(h)
		b, e := globalBytes(h)
		must(t, e)
		if !bytes.HasPrefix(b, data) {
			t.Fatal("global memory copy failed")
		}
		return b
	}
	text := block([]byte{'G', 0, 'o', 0, 0, 0})
	raw := block([]byte{2, 0, 1, 0, 7, 4, 1, 1, 6, 0})
	var buf bytes.Buffer
	im := image.NewNRGBA(image.Rect(0, 0, 8, 6))
	im.Set(2, 1, color.NRGBA{4, 26, 63, 255})
	must(t, png.Encode(&buf, im))
	dib := block(pngDIB(buf.Bytes()))
	snap := nativeSnapshot{text: text, pixels: dib, formats: []rawFormat{{Name: "application/x-capturer-status", Data: raw}}}
	_, items, e := snap.materialize(true)
	must(t, e)
	if len(items) != 1 || items[0].Kind != "图片" || len(items[0].Extra) != 2 {
		t.Fatal("mixed formats")
	}
	s, _ := a.cfg.store(1)
	_, e = s.insert(t.Context(), items, nil)
	must(t, e)
	rows, e := s.index()
	must(t, e)
	back, e := s.readCapture(rows[0])
	must(t, e)
	if !bytes.Equal(back.Extra[0].Data, text) || !bytes.Equal(back.Extra[1].Data, raw) {
		t.Fatal("opaque representation changed")
	}
	img, e := png.Decode(bytes.NewReader(back.Data))
	must(t, e)
	red, green, blue, _ := img.At(2, 1).RGBA()
	if red>>8 != 4 || green>>8 != 26 || blue>>8 != 63 {
		t.Fatal("pixel mismatch", red, green, blue)
	}
}
