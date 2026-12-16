package plugins

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func exampleArchive(t *testing.T, manifest string, code []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for path, data := range map[string][]byte{"manifest.json": []byte(manifest), "preview.wasm": code} {
		w, err := z.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
func TestPreviewABI(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "examples", "hex-preview.faplug"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParsePreview(data)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	s, err := m.Render(t.Context(), []byte("FoldArc"))
	if err != nil || !strings.Contains(string(s), "46 6F 6C 64 41 72 63") {
		t.Fatal(string(s), err)
	}
	if _, err = m.Render(t.Context(), make([]byte, MaxInput+1)); err == nil {
		t.Fatal("accepted oversize input")
	}
	manifest, err := os.ReadFile(filepath.Join("..", "..", "docs", "examples", "hex-preview", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if m.PreviewToggle {
		t.Fatal("switch must be opt-in")
	}
	for _, flag := range []string{"true", "false"} {
		raw := strings.Replace(string(manifest), "{", `{"previewToggle":`+flag+",", 1)
		p, e := ParsePreview(exampleArchive(t, raw, m.Module))
		if e != nil || p.PreviewToggle != (flag == "true") {
			t.Fatalf("previewToggle=%s: %v", flag, e)
		}
	}
	for _, raw := range []string{
		strings.Replace(string(manifest), "{", `{"previewToggle":null,`, 1),
		strings.Replace(string(manifest), "{", `{"previewToggle":"false",`, 1),
		strings.Replace(string(manifest), "{", `{"previewToggle":true,"previewToggle":false,`, 1),
		strings.Replace(string(manifest), "{", `{"id":"bad",`, 1),
		strings.Replace(string(manifest), "bin", "../bin", 1),
		strings.Replace(string(manifest), "dat", "bin", 1),
		strings.Replace(string(manifest), "text", "script", 1),
	} {
		if _, e := ParsePreview(exampleArchive(t, raw, m.Module)); e == nil {
			t.Fatal("accepted malformed manifest")
		}
	}
	if _, e := ParsePreview(exampleArchive(t, string(manifest), make([]byte, MaxPackage+1))); e == nil {
		t.Fatal("accepted oversized unpacked module")
	}
	for _, section := range []byte{2, 4, 8, 9} {
		code := append([]byte{}, m.Module[:8]...)
		code = append(code, section, 1, 0)
		code = append(code, m.Module[8:]...)
		if plainWasm(code) {
			t.Fatal("bad section", section)
		}
	}
}

// A tiny valid module with an infinite loop, no imports and one exported memory.
func TestGuestDeadline(t *testing.T) {
	code := []byte("\x00asm\x01\x00\x00\x00" +
		"\x01\x07\x01\x60\x02\x7f\x7f\x01\x7e" +
		"\x03\x02\x01\x00\x05\x03\x01\x00\x01" +
		"\x07\x14\x02\x06memory\x02\x00\x07preview\x00\x00" +
		"\x0a\x0b\x01\x09\x00\x03\x40\x0c\x00\x0b\x42\x00\x0b")
	m := Preview{Module: code, Output: "text"}
	if e := m.Check(t.Context()); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel()
	if _, e := m.Render(ctx, []byte("test")); e == nil || ctx.Err() == nil {
		t.Fatal("guest was not interrupted")
	}
}
