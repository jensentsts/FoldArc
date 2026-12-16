package plugins

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// API 2 is a pure function. The host never extracts any package path.
const (
	MaxPackage = 256 << 10
	MaxInput   = 256 << 10
	MaxOutput  = (1 << 20) + 8
)

type Preview struct {
	ID, Name, Version, Output string
	Extensions                []string
	PreviewToggle             bool
	Module                    []byte
}

var extension = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,23}$")
var ErrModule = errors.New("invalid preview module")

func ParsePreview(raw []byte) (Preview, error) {
	var m Preview
	if len(raw) > MaxPackage {
		return m, ErrModule
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(z.File) != 2 {
		return m, ErrModule
	}
	var manifest []byte
	for _, f := range z.File {
		limit := MaxPackage
		switch f.Name {
		case "manifest.json":
			limit = 8192
		case "preview.wasm":
		default:
			return m, ErrModule
		}
		if !f.Mode().IsRegular() || f.UncompressedSize64 > uint64(limit) || f.Flags&1 != 0 {
			return m, ErrModule
		}
		r, e := f.Open()
		if e != nil {
			return m, ErrModule
		}
		b, e := io.ReadAll(io.LimitReader(r, int64(limit+1)))
		r.Close()
		if e != nil || len(b) > limit || len(b) == 0 {
			return m, ErrModule
		}
		if f.Name == "manifest.json" {
			manifest = b
		} else {
			m.Module = b
		}
	}
	var ver int
	if len(m.Module) < 8 || !utf8.Valid(manifest) {
		return m, ErrModule
	}
	var toggle json.RawMessage
	fields := map[string]any{"previewToggle": &toggle, "api": &ver, "id": &m.ID, "name": &m.Name, "version": &m.Version, "extensions": &m.Extensions, "output": &m.Output}
	if err := decodeFields(manifest, fields, "previewToggle"); err != nil {
		return m, err
	}
	switch string(toggle) {
	case "true":
		m.PreviewToggle = true
	case "", "false":
	default:
		return m, ErrModule
	}
	if ver != 2 || !validID.MatchString(m.ID) || !slices.Contains([]string{"text", "rgba"}, m.Output) || len(m.Extensions) == 0 || len(m.Extensions) > 16 {
		return m, ErrModule
	}
	for _, s := range []string{m.Name, m.Version} {
		if s == "" || strings.TrimSpace(s) != s || strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			return m, ErrModule
		}
	}
	if len(m.Version) > 24 || utf8.RuneCountInString(m.Name) > 32 {
		return m, ErrModule
	}
	for i, x := range m.Extensions {
		if !extension.MatchString(x) || slices.Contains(m.Extensions[:i], x) {
			return m, ErrModule
		}
	}
	return m, nil
}

// Check validates the ABI without instantiating or executing guest code.
// Run uses the same validation in a separate, time-limited worker process.
func (m Preview) Check(ctx context.Context) error {
	_, err := m.run(ctx, nil, true)
	return err
}
func (m Preview) Render(ctx context.Context, input []byte) ([]byte, error) {
	return m.run(ctx, input, false)
}
func (m Preview) run(ctx context.Context, input []byte, check bool) (out []byte, err error) {
	defer func() {
		if recover() != nil {
			out = nil
			err = ErrModule
		}
	}()
	if !plainWasm(m.Module) || len(input) > MaxInput || len(m.Module) > MaxPackage {
		return nil, ErrModule
	}
	cfg := wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(128).WithCloseOnContextDone(true).WithDebugInfoEnabled(false)
	r := wazero.NewRuntimeWithConfig(ctx, cfg)
	defer r.Close(context.Background())
	compiled, e := r.CompileModule(ctx, m.Module)
	if e != nil {
		return nil, fmt.Errorf("%w: cannot compile wasm", ErrModule)
	}
	fn := compiled.ExportedFunctions()["preview"]
	mem := compiled.ExportedMemories()["memory"]
	if len(compiled.ImportedFunctions()) != 0 || len(compiled.ImportedMemories()) != 0 || mem == nil || mem.Min() > 124 || noRoom(mem) || fn == nil ||
		!slices.Equal(fn.ParamTypes(), []api.ValueType{api.ValueTypeI32, api.ValueTypeI32}) || !slices.Equal(fn.ResultTypes(), []api.ValueType{api.ValueTypeI64}) {
		return nil, ErrModule
	}
	if check {
		return nil, nil
	}
	mod, e := r.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().WithStartFunctions())
	if e != nil {
		return nil, ErrModule
	}
	memory := mod.Memory()
	pages, ok := memory.Grow(uint32((len(input) + 65535) / 65536))
	if !ok || !memory.Write(pages<<16, input) {
		return nil, ErrModule
	}
	result, e := mod.ExportedFunction("preview").Call(ctx, uint64(pages)<<16, uint64(len(input)))
	if e != nil || len(result) != 1 {
		return nil, ErrModule
	}
	if result[0] == 0 {
		return nil, nil
	}
	start, size := uint32(result[0]>>32), uint32(result[0])
	if size == 0 || size > MaxOutput {
		return nil, ErrModule
	}
	data, ok := memory.Read(start, size)
	if !ok {
		return nil, ErrModule
	}
	if m.Output == "text" && (len(data) > 128<<10 || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0) {
		return nil, ErrModule
	}
	return bytes.Clone(data), nil
}

// Reject guest imports, tables and automatic start functions. In particular
// a table can otherwise reserve far more memory than the linear memory cap.
func plainWasm(b []byte) bool {
	if len(b) < 8 {
		return false
	}
	for b = b[8:]; len(b) > 0; {
		id := b[0]
		n, k := binary.Uvarint(b[1:])
		if k < 1 || k > 5 || n > uint64(len(b)-1-k) || id == 2 || id == 4 || id == 8 || id == 9 {
			return false
		}
		b = b[1+k+int(n):]
	}
	return true
}
func noRoom(mem api.MemoryDefinition) bool {
	max, ok := mem.Max()
	return ok && max-mem.Min() < MaxInput/65536
}
