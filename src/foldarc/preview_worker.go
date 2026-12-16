package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"runtime/debug"
	"time"

	"foldarc/src/plugins"
)

// One bounded, import-free WebAssembly instance per request. The helper
// receives only bytes, never paths, handles, the clipboard or archive keys.
func previewWorker(check bool) bool {
	debug.SetMemoryLimit(64 << 20)
	var header [4]byte
	if _, err := io.ReadFull(os.Stdin, header[:]); err != nil {
		return false
	}
	n := binary.LittleEndian.Uint32(header[:])
	if n > plugins.MaxPackage {
		return false
	}
	pack := make([]byte, n)
	if _, err := io.ReadFull(os.Stdin, pack); err != nil {
		return false
	}
	p, err := plugins.ParsePreview(pack)
	if err != nil {
		return false
	}
	ctx, stop := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer stop()
	if check {
		return p.Check(ctx) == nil
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, plugins.MaxInput+1))
	if err != nil {
		return false
	}
	out, err := p.Render(ctx, data)
	if err != nil {
		return false
	}
	_, err = os.Stdout.Write(out)
	return err == nil
}

func callPreviewWorker(ctx context.Context, pack, raw []byte, check bool) ([]byte, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	op := "--plugin-preview"
	if check {
		op = "--plugin-check"
	}
	timed, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(timed, exe, op)
	hideHelper(cmd)
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot")}
	var header [4]byte
	binary.LittleEndian.PutUint32(header[:], uint32(len(pack)))
	cmd.Stdin = io.MultiReader(bytes.NewReader(header[:]), bytes.NewReader(pack), bytes.NewReader(raw[:min(len(raw), plugins.MaxInput)]))
	cmd.WaitDelay = 250 * time.Millisecond
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil || out.Len() > plugins.MaxOutput {
		return nil, errPluginFault
	}
	return out.Bytes(), nil
}
