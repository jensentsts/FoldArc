package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"foldarc/src/plugins"
)

const externalPreviewBase = 100

// Immutable once published: a running decoder keeps its own snapshot.
type previewModules [extraSlots]*previewModule
type previewModule struct {
	manifest               plugins.Preview
	pack                   []byte
	enabled, paused, muted bool
}
type previewRecord struct {
	Package []byte
	Enabled bool
	Muted   bool `json:",omitempty"`
}
type previewRow struct {
	ID                                                 int
	Name, Detail, Meta, Path, ToolName, PathHint, Icon string
	Enabled, Removed, Full, PreviewToggle, Muted       bool
}

func previewSlot(i int) (string, error) {
	p, e := configPath()
	if e != nil || i < 0 || i >= extraSlots {
		return "", errBadPlugin
	}
	return filepath.Join(filepath.Dir(p), "previews-v2", fmt.Sprintf("slot-%02d.json", i)), nil
}

func parsePreviewModule(pack []byte) (*previewModule, error) {
	m, e := plugins.ParsePreview(pack)
	if e != nil {
		return nil, errBadPlugin
	}
	for _, x := range m.Extensions {
		n := "file." + x
		if picture(n) || nestedArchive(n) || outlineKind(n) != "" || webDocument(n) || mediaTypes[x] != "" || oneOf(x, "pdf exe dll so") {
			return nil, errors.New("此扩展名由系统或内置查看器处理")
		}
	}
	m.Module = nil // retain only the compressed copy between invocations
	return &previewModule{manifest: m, pack: pack}, nil
}

// The same identity rules apply to shelf and preview packages, even
// when a built-in is absent or the user switches languages later.
func reservedPluginIdentity(id, name string) bool {
	for _, key := range []string{"clipboard", "station", "libreoffice", "kicad", "drawings"} {
		if id == key || strings.EqualFold(name, key) {
			return true
		}
	}
	initLanguages.Do(buildLanguages)
	for _, title := range []string{"剪切板", "文件中转站", "工程图", "系统预览、缩略图与 PDF", "滚轮操作"} {
		if matchesPluginTitle(title, name) {
			return true
		}
	}
	for _, r := range bundledPreviews {
		if matchesPluginTitle(r.Name, name) || strings.EqualFold(r.ToolName, name) {
			return true
		}
	}
	return false
}
func matchesPluginTitle(title, name string) bool {
	if strings.EqualFold(title, name) {
		return true
	}
	for _, s := range labels[title] {
		if s != "" && strings.EqualFold(s, name) {
			return true
		}
	}
	return false
}
func (p preferences) previewConflict(m *previewModule) bool {
	if reservedPluginIdentity(m.manifest.ID, m.manifest.Name) {
		return true
	}
	for id := 1; id < p.providerCount(); id++ {
		v := p.provider(id)
		if v.ID == m.manifest.ID || strings.EqualFold(v.Name, m.manifest.Name) {
			return true
		}
	}
	if p.modules != nil {
		for _, v := range p.modules {
			if v != nil && (v.manifest.ID == m.manifest.ID || strings.EqualFold(v.manifest.Name, m.manifest.Name)) {
				return true
			}
		}
	}
	return false
}
func (p preferences) moduleFor(ext string) (int, *previewModule) {
	i, m := p.previewOwner(ext)
	if m != nil && m.muted {
		return -1, nil
	}
	return i, m
}

// Muting a preview does not release the extension or grant another plugin access.
func (p preferences) previewOwner(ext string) (int, *previewModule) {
	if p.modules != nil && ext != "" {
		for i, v := range p.modules {
			if v != nil && v.enabled && !v.paused && slices.Contains(v.manifest.Extensions, ext) {
				return i, v
			}
		}
	}
	return -1, nil
}
func readPreviewRecord(path string) (previewRecord, error) {
	var data previewRecord
	b, e := readPluginFile(path, plugins.MaxPackage*2)
	if e == nil {
		e = json.Unmarshal(b, &data)
	}
	return data, e
}

// Compare the package as well as the slot. A revoked, replaced or
// uninstalled module in another window must not receive a file prefix.
func (m *previewModule) mayRender(i int) bool {
	if m == nil || m.paused || !m.enabled || m.muted {
		return false
	}
	name, err := previewSlot(i)
	if err != nil {
		return false
	}
	rec, err := readPreviewRecord(name)
	return err == nil && rec.Enabled && !(m.manifest.PreviewToggle && rec.Muted) && bytes.Equal(rec.Package, m.pack)
}

// Reconcile already loaded owners when returning to settings. An old window
// must never redirect a control or a running job to a replacement package.
func (a *app) refreshPreviewOptions() {
	if saved, ok := storedProviderSettings(); ok {
		a.cfg.PreviewPlugins, a.cfg.DisableDrawings = saved.PreviewPlugins, saved.DisableDrawings
		a.cfg.OfficeGraphics, a.cfg.EngineeringTools = saved.OfficeGraphics, saved.EngineeringTools
	}
	if a.cfg.modules == nil {
		return
	}
	mods := *a.cfg.modules
	for i, old := range mods {
		if old == nil {
			continue
		}
		slot, err := previewSlot(i)
		if err != nil {
			continue
		}
		rec, err := readPreviewRecord(slot)
		if err != nil || !bytes.Equal(rec.Package, old.pack) {
			mods[i] = nil
			continue
		}
		muted := old.manifest.PreviewToggle && rec.Muted
		if rec.Enabled != old.enabled || muted != old.muted {
			next := *old
			next.enabled, next.muted = rec.Enabled, muted
			mods[i] = &next
		}
	}
	a.cfg.modules = &mods
}

// No compilation or plugin invocation during application startup.
func (a *app) loadPreviewModules() {
	dir, e := previewSlot(0)
	if e != nil {
		return
	}
	if _, e = os.Stat(filepath.Dir(dir)); os.IsNotExist(e) {
		return
	}
	for i := 0; i < extraSlots; i++ {
		file, _ := previewSlot(i)
		rec, e := readPreviewRecord(file)
		if os.IsNotExist(e) {
			continue
		}
		v, invalid := parsePreviewModule(rec.Package)
		if e != nil || invalid != nil || a.cfg.previewConflict(v) {
			a.plugins.notice = "已跳过损坏或冲突的预览插件"
			continue
		}
		if a.cfg.modules == nil {
			a.cfg.modules = &previewModules{}
		}
		v.enabled, v.muted = rec.Enabled, rec.Muted && v.manifest.PreviewToggle
		a.cfg.modules[i] = v
		if rec.Enabled {
			for _, ext := range v.manifest.Extensions {
				if _, owner := a.cfg.previewOwner(ext); owner != v {
					v.paused = true
					a.plugins.notice = "已跳过损坏或冲突的预览插件"
					break
				}
			}
		}
	}
}

func writePreviewRecord(file string, v *previewModule, create bool) error {
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	tmp, e := os.CreateTemp(filepath.Dir(file), ".preview-")
	if e != nil {
		return e
	}
	defer os.Remove(tmp.Name())
	e = json.NewEncoder(tmp).Encode(previewRecord{Package: v.pack, Enabled: v.enabled, Muted: v.muted})
	if e = errors.Join(e, tmp.Close()); e != nil {
		return e
	}
	if create {
		return renameExclusive(tmp.Name(), file)
	}
	return os.Rename(tmp.Name(), file)
}

func (a *app) installPreviewModule(file string, b []byte) {
	if !a.pluginSettingsVisible() || a.v.Busy || a.v.Dialog != nil {
		return
	}
	cfg := a.cfg
	a.run("正在检查插件…", func(ctx context.Context, _ progress) (func(), error) {
		if file != "" {
			st, e := os.Lstat(file)
			if e != nil || !st.Mode().IsRegular() || st.Size() > plugins.MaxPackage {
				return nil, errBadPlugin
			}
			f, e := os.Open(file)
			if e != nil {
				return nil, e
			}
			defer f.Close()
			b, e = io.ReadAll(io.LimitReader(f, plugins.MaxPackage+1))
			if e != nil {
				return nil, e
			}
		}
		v, e := parsePreviewModule(b)
		if e == nil && cfg.previewConflict(v) {
			e = errors.New("插件已安装或名称重复")
		}
		if e == nil {
			_, e = callPreviewWorker(ctx, b, nil, true)
			if e != nil {
				e = errors.New("预览插件接口无效")
			}
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if e != nil {
			return func() { a.pluginMessage(e.Error(), true) }, nil
		}
		var modules previewModules
		if cfg.modules != nil {
			modules = *cfg.modules
		}
		for i, m := range modules {
			if m != nil {
				continue
			}
			name, x := previewSlot(i)
			if x != nil {
				return nil, x
			}
			if _, x = os.Lstat(name); !os.IsNotExist(x) {
				continue
			}
			if x = writePreviewRecord(name, v, true); x != nil {
				return nil, x
			}
			modules[i] = v
			return func() {
				a.cfg.modules = &modules
				a.pluginDetail = externalPreviewBase + i
				a.plugins.notice = "已添加预览插件，启用后生效"
				a.status(a.plugins.notice, false)
				a.pluginPanel()
			}, nil
		}
		return nil, errors.New("插件数量已达上限")
	})
}

func (a *app) changePreviewModule(i int, op string) error {
	if a.cfg.modules == nil || i < 0 || i >= extraSlots || a.cfg.modules[i] == nil {
		return errBadPlugin
	}
	modules := *a.cfg.modules
	v := *modules[i]
	name, e := previewSlot(i)
	if e != nil {
		return e
	}
	disk, e := readPreviewRecord(name)
	if e != nil || !bytes.Equal(disk.Package, v.pack) || disk.Enabled != v.enabled || v.manifest.PreviewToggle && disk.Muted != v.muted {
		return errors.New("插件已更改，请重新打开叠卷")
	}
	switch op {
	case "previewOn", "previewOff":
		if !v.enabled || v.paused || !v.manifest.PreviewToggle {
			return errBadPlugin
		}
		v.muted = op == "previewOff"
		if e = writePreviewRecord(name, &v, false); e != nil {
			return e
		}
		modules[i] = &v
	case "on", "off":
		if op == "on" {
			for _, x := range v.manifest.Extensions {
				if other, _ := a.cfg.previewOwner(x); other >= 0 && other != i {
					return errors.New("请先停用相同扩展名的插件")
				}
			}
		}
		v.enabled = op == "on"
		v.paused = false
		if e = writePreviewRecord(name, &v, false); e != nil {
			return e
		}
		modules[i] = &v
	case "remove":
		if e = os.Remove(name); e != nil {
			return e
		}
		modules[i] = nil
		a.pluginDetail = 0
	default:
		return errBadPlugin
	}
	a.cfg.modules = &modules
	return nil
}

func (a *app) pauseModule(d *previewData) {
	if d.failedModule == nil || a.cfg.modules == nil {
		return
	}
	i, m := a.cfg.moduleFor(d.ext)
	if m != d.failedModule {
		return
	}
	mods := *a.cfg.modules
	paused := *m
	paused.paused = true
	mods[i] = &paused
	a.cfg.modules = &mods
	a.plugins.notice = "插件异常，已暂停此插件" + " · " + m.manifest.Name
	if a.v.Settings == 6 {
		a.pluginPanel()
	}
}

func (d *previewData) renderModule(ctx context.Context, m *previewModule, raw []byte) bool {
	out, err := callPreviewWorker(ctx, m.pack, raw, false)
	if ctx.Err() != nil {
		return false
	}
	if err == nil && len(out) == 0 {
		return false
	}
	if err == nil && m.manifest.Output == "text" {
		d.plain(string(out), false)
		d.Kind = "content"
		d.Plain = string(out)
		d.Selectable = true
	} else if err == nil && len(out) >= 8 {
		w, h := binary.LittleEndian.Uint32(out), binary.LittleEndian.Uint32(out[4:])
		if w == 0 || h == 0 || w > 2048 || h > 2048 || int(w*h*4) != len(out)-8 {
			err = errPluginFault
		} else {
			d.frame = previewImage(&image.NRGBA{Pix: out[8:], Stride: int(w) * 4, Rect: image.Rect(0, 0, int(w), int(h))})
			d.Kind = "image"
		}
	} else {
		err = errPluginFault
	}
	if err != nil {
		d.failedModule = m
		return false
	}
	d.Info += "  ·  " + m.manifest.Name
	d.provider, d.localFile, d.input = "", "", nil
	return true
}
