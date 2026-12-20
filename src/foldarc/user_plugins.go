package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"unicode"
	"unicode/utf8"

	"foldarc/src/plugins"
)

// External v1 modules are declarative. No scripts, command lines, DLLs,
// paths or clipboard listeners are accepted. A slot is stable across restarts.
const extraSlots = 16

type userPlugin struct {
	Manifest plugins.Manifest
	Enabled  bool
}
type userCatalog struct{ slots [extraSlots]userPlugin }
type userPluginRow struct {
	ID           int
	Name, Detail string
	Enabled      bool
}

var errPluginFault = errors.New("插件异常，已暂停此插件")
var errBadPlugin = errors.New("无效的插件清单")

func (p preferences) providerCount() int {
	if p.extra == nil {
		return len(shelves)
	}
	return len(shelves) + extraSlots
}
func (p preferences) provider(id int) plugins.Manifest {
	if id < 1 || id >= p.providerCount() {
		return plugins.Manifest{}
	}
	var m plugins.Manifest
	if id < len(shelves) {
		m = shelves[id]
	} else {
		m = p.extra.slots[id-len(shelves)].Manifest
	}
	// The host controls which slot may receive clipboard events. A
	// syntactically valid declaration cannot change a slot's role.
	if id == clipID && m.Source != "clipboard" || id != clipID && m.Source != "manual" {
		return plugins.Manifest{}
	}
	return m
}
func (p preferences) userRows() (out []userPluginRow) {
	for id := len(shelves); id < p.providerCount(); id++ {
		m := p.provider(id)
		if m.ID == "" {
			continue
		}
		out = append(out, userPluginRow{ID: id, Name: m.Name, Detail: fmt.Sprintf("%s   ·   v%s   ·   %d MiB   ·   %dd", m.ID, m.Version, m.QuotaMiB, m.Days), Enabled: p.enabled(id)})
	}
	return out
}
func pluginFile(slot int) (string, error) {
	file, err := configPath()
	if err != nil {
		return "", err
	}
	if slot < 0 || slot >= extraSlots {
		return "", errBadPlugin
	}
	return filepath.Join(filepath.Dir(file), "plugins-v1", fmt.Sprintf("slot-%02d.json", slot)), nil
}
func readPluginFile(file string, limit int64) ([]byte, error) {
	st, err := os.Lstat(file)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > limit {
		return nil, errBadPlugin
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(b)) > limit || !utf8.Valid(b) {
		return nil, errBadPlugin
	}
	return b, nil
}
func parseUserPlugin(b []byte) (m plugins.Manifest, err error) {
	defer func() {
		if recover() != nil {
			m = plugins.Manifest{}
			err = errPluginFault
		}
	}()
	m, e := plugins.Parse(b)
	if e != nil || !utf8.Valid(b) {
		return m, errBadPlugin
	}
	if m.Source != "manual" {
		return m, errors.New("外部插件仅支持手动放入，不允许读取剪切板历史")
	}
	if reservedPluginIdentity(m.ID, m.Name) {
		return m, errors.New("插件与内置插件重名")
	}
	if len(m.Version) > 24 || strings.TrimSpace(m.Version) == "" || strings.TrimSpace(m.Name) != m.Name || strings.IndexFunc(m.Name+m.Version, func(r rune) bool { return !unicode.IsPrint(r) }) != -1 {
		return m, errBadPlugin
	}
	return m, nil
}
func (cat *userCatalog) add(slot int, b []byte, enabled bool) error {
	m, err := parseUserPlugin(b)
	if err != nil {
		return err
	}
	for _, v := range cat.slots {
		if v.Manifest.ID == m.ID || strings.EqualFold(v.Manifest.Name, m.Name) {
			return errors.New("插件已安装或名称重复")
		}
	}
	cat.slots[slot] = userPlugin{m, enabled}
	return nil
}
func (a *app) loadUserPlugins() {
	// An invalid slot must not invalidate other slots or the settings file.
	var cat userCatalog
	loaded, skipped := 0, 0
	for i := range cat.slots {
		name, e := pluginFile(i)
		if e != nil {
			return
		}
		data, e := readPluginFile(name, 16384)
		if os.IsNotExist(e) {
			continue
		}
		var v struct {
			Manifest json.RawMessage
			Enabled  bool
		}
		if e != nil || json.Unmarshal(data, &v) != nil || cat.add(i, v.Manifest, v.Enabled) != nil {
			skipped++
			continue
		}
		loaded++
	}
	if loaded > 0 {
		a.cfg.extra = &cat
	}
	if skipped != 0 {
		a.plugins.notice = fmt.Sprintf("已跳过 %d 个损坏或不兼容的插件", skipped)
	}
}
func (a *app) pluginSettingsVisible() bool { return a.v.Settings == 6 || a.pluginPanelOpen }

func (a *app) installPluginFile(files []string) {
	if !a.pluginSettingsVisible() || a.v.Busy || a.v.Dialog != nil {
		return
	}
	if len(files) == 1 && strings.EqualFold(filepath.Ext(files[0]), ".faplug") {
		a.installPreviewModule(files[0], nil)
		return
	}
	if len(files) != 1 || !strings.EqualFold(filepath.Ext(files[0]), ".json") {
		a.pluginMessage("请一次选择一个 .faplug 或 JSON 文件", true)
		return
	}
	b, e := readPluginFile(files[0], 8192)
	if e != nil {
		a.pluginMessage(errBadPlugin.Error(), true)
		return
	}
	a.installPlugin(b)
}
func (a *app) pluginMessage(message string, failed bool) {
	a.plugins.notice = message
	a.status(message, failed)
	if a.v.Plugins != nil {
		a.v.Plugins.Diagnostic = message
	}
	a.revision++
}
func (a *app) installPlugin(b []byte) {
	if !a.pluginSettingsVisible() || a.v.Busy || a.v.Dialog != nil {
		return
	}
	var cat userCatalog
	if a.cfg.extra != nil {
		cat = *a.cfg.extra
	}
	for i, v := range cat.slots {
		if v.Manifest.ID != "" {
			continue
		}
		name, err := pluginFile(i)
		if err != nil {
			a.pluginMessage(err.Error(), true)
			return
		}
		if _, e := os.Lstat(name); !os.IsNotExist(e) {
			continue
		}
		if e := cat.add(i, b, false); e != nil {
			a.pluginMessage(e.Error(), true)
			return
		}
		if a.cfg.modules != nil {
			for _, v := range a.cfg.modules {
				if v != nil && (v.manifest.ID == cat.slots[i].Manifest.ID || strings.EqualFold(v.manifest.Name, cat.slots[i].Manifest.Name)) {
					a.pluginMessage("插件已安装或名称重复", true)
					return
				}
			}
		}
		if err = writeUserPlugin(i, cat.slots[i], true); err != nil {
			a.pluginMessage(err.Error(), true)
			return
		}
		a.cfg.extra = &cat
		a.plugins.notice = "已添加，启用后显示在文件工作台"
		a.pluginPanel()
		a.status("已保存", false)
		return
	}
	a.pluginMessage("插件数量已达上限", true)
}

// Never replace a slot that was changed in another FoldArc process.
func writeUserPlugin(slot int, v userPlugin, create bool) error {
	name, err := pluginFile(slot)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil || len(data) > 16384 {
		return errBadPlugin
	}
	f, err := os.CreateTemp(filepath.Dir(name), ".module-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if create {
		return renameExclusive(f.Name(), name)
	}
	return os.Rename(f.Name(), name)
}
func (v userPlugin) current(i int) bool {
	name, err := pluginFile(i)
	if err != nil {
		return false
	}
	data, err := readPluginFile(name, 16384)
	var persisted userPlugin
	return err == nil && json.Unmarshal(data, &persisted) == nil && reflect.DeepEqual(persisted, v)
}

func (a *app) changeUserPlugin(id int, op string) {
	if id < len(shelves) || id >= a.cfg.providerCount() || a.cfg.provider(id).ID == "" {
		return
	}

	cat := *a.cfg.extra
	i := id - len(shelves)
	v := &cat.slots[i]
	name, err := pluginFile(i)
	if err != nil {
		return
	}
	if !v.current(i) {
		a.pluginMessage("插件已更改，请重新打开叠卷", true)
		return
	}
	switch op {
	case "remove":
		err = os.Remove(name)
		*v = userPlugin{}
	case "on", "off":
		v.Enabled = op == "on"
		if v.Enabled {
			s, e := a.cfg.store(id)
			if e == nil {
				e = s.ensure()
			}
			if e != nil {
				a.pluginMessage(e.Error(), true)
				return
			}
		}
		err = writeUserPlugin(i, *v, false)
	default:
		return
	}
	if err != nil {
		a.pluginMessage(err.Error(), true)
		return
	}
	a.cfg.extra = &cat
	a.cfg.faulted &^= 1 << id
	if a.v.Status == a.plugins.notice {
		a.status("", false)
	}
	a.resetPlugins()
	if !a.detachInactiveShelf() && a.v.listing() {
		a.treeRows()
	}
	a.pluginPanel()
}
