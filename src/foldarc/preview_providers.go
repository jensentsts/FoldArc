package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	officeID = 10 + iota
	kicadID
	drawingID
)
const cadFormats = "kicad_pcb kicad_sch"
const officeFormats = "ppt pptx pps ppsx potx doc docx dotx xls xlsx xltx xlsb odp ods odt vsd vsdx"

type previewPolicy struct {
	Removed, Muted                uint8
	Separate, KiCadOff, OfficeOff bool
	OfficePath, KiCadPath         string
}

func (p preferences) removedPreview(id int) bool {
	return p.PreviewPlugins.Removed&(1<<(id-officeID)) != 0
}
func (p preferences) previewOn(id int) bool {
	spec, ok := bundledPreview(id)
	return ok && p.previewActive(id) && (!spec.PreviewToggle || p.PreviewPlugins.Muted&(1<<(id-officeID)) == 0)
}
func (p preferences) previewActive(id int) bool {
	if _, ok := bundledPreview(id); !ok || p.removedPreview(id) {
		return false
	}
	switch id {
	case officeID:
		return !p.PreviewPlugins.OfficeOff
	case kicadID:
		if p.PreviewPlugins.Separate {
			return !p.PreviewPlugins.KiCadOff
		}
		return !p.DisableDrawings
	case drawingID:
		return !p.DisableDrawings
	}
	return false
}

// Check revocations on the content worker, never while listing files.
// A stale window may restrict a request further, never activate a plugin.
func (p preferences) mayPreview(id int) bool {
	if !p.previewOn(id) {
		return false
	}
	saved, err := readProviderSettings()
	return os.IsNotExist(err) || err == nil && saved.previewOn(id)
}

func validToolPath(file string, pcb bool) bool {
	if !filepath.IsAbs(file) {
		return false
	}
	base := strings.ToLower(filepath.Base(file))
	switch base {
	case "kicad-cli", "kicad-cli.exe":
		if !pcb {
			return false
		}
	case "soffice", "soffice.exe", "soffice.com", "libreoffice":
		if pcb {
			return false
		}
	default:
		return false
	}
	st, e := os.Stat(file)
	return e == nil && st.Mode().IsRegular()
}
func (p *preferences) setPreviewTool(id int, path string, allow bool) {
	switch id {
	case officeID:
		p.PreviewPlugins.OfficePath, p.OfficeGraphics = path, allow
	case kicadID:
		p.PreviewPlugins.KiCadPath, p.EngineeringTools = path, allow
	}
}

// Detection is limited to an open settings panel. Rendering uses only
// the exact path confirmed for this format, never a new PATH result.
func (p preferences) externalPreviewEnabled(id int) bool {
	if !p.previewOn(id) {
		return false
	}
	switch id {
	case officeID:
		return p.OfficeGraphics && p.PreviewPlugins.OfficePath != ""
	case kicadID:
		return p.EngineeringTools && p.PreviewPlugins.KiCadPath != ""
	}
	return false
}
func (p preferences) converterPath(ext string) string {
	if strings.Contains(ext, " ") {
		return ""
	}
	id, file := officeID, p.PreviewPlugins.OfficePath
	if oneOf(ext, cadFormats) {
		id, file = kicadID, p.PreviewPlugins.KiCadPath
	} else if !oneOf(ext, officeFormats) {
		return ""
	}
	if !p.externalPreviewEnabled(id) {
		return ""
	}
	// This runs on the preview worker. A second window could have
	// revoked or changed the grant since this preview was queued.
	saved, ok := storedProviderSettings()
	if !ok || !saved.externalPreviewEnabled(id) || (id == officeID && saved.PreviewPlugins.OfficePath != file) ||
		(id == kicadID && saved.PreviewPlugins.KiCadPath != file) || !validToolPath(file, id == kicadID) {
		return ""
	}
	return file
}
func (p preferences) detectPreviewTool(id int) string {
	if !p.previewOn(id) || (id != officeID && id != kicadID) {
		return ""
	}
	pcb := id == kicadID
	file := p.PreviewPlugins.OfficePath
	if pcb {
		file = p.PreviewPlugins.KiCadPath
	}
	if file == "" {
		file = documentTool(pcb)
	}
	if validToolPath(file, pcb) {
		return file
	}
	return ""
}

// The host owns the declaration. Neither a package name nor a UI command
// can give a module a converter, executable path or a different switch.
var bundledPreviews = [...]previewRow{
	{ID: officeID, Icon: "officeDoc", Name: "Office 文档", Detail: "Word · Excel · PowerPoint · Visio",
		Meta: "DOCX · XLSX · PPTX · ODT · VSDX", ToolName: "LibreOffice"},
	{ID: kicadID, Icon: "circuit", Name: "KiCad", Detail: "PCB 电路板与原理图",
		Meta: ".kicad_pcb  ·  .kicad_sch", ToolName: "KiCad CLI"},
	{ID: drawingID, Icon: "drawing", Name: "工程图预览", Detail: "DXF · Gerber",
		Meta: "内置绘图引擎", PreviewToggle: true},
}

func bundledPreview(id int) (previewRow, bool) {
	for _, r := range bundledPreviews {
		if r.ID == id && r.Name != "" {
			return r, true
		}
	}
	return previewRow{}, false
}

func (a *app) previewRows(panel *shelfPanel) []previewRow {
	p, tr := a.cfg, a.translate
	rows := make([]previewRow, 0, len(bundledPreviews))
	for _, r := range bundledPreviews {
		if r.Name == "" {
			continue
		}
		r.Name, r.Detail, r.Meta = tr(r.Name), tr(r.Detail), tr(r.Meta)
		r.Removed = p.removedPreview(r.ID)
		r.Enabled = p.previewActive(r.ID)
		r.Muted = r.Enabled && !p.previewOn(r.ID)
		if r.Removed {
			r.Detail = tr("已卸载")
		} else if r.ToolName != "" && r.Enabled {
			r.Full = p.externalPreviewEnabled(r.ID)
			if panel.Expanded == r.ID {
				r.Path = panel.previewTool
				r.PathHint = r.Path
				if !panel.toolsReady {
					r.PathHint = tr("正在检测…")
				} else if r.Path == "" {
					r.Full = false
					r.PathHint = tr("内置预览") + "  ·  " + tr("未找到 "+r.ToolName)
				}
			}
			if r.Full {
				r.Detail += "  ·  " + r.ToolName
			} else if r.ID == kicadID {
				r.Detail += "  ·  " + tr("内置绘图引擎")
			}
		}
		rows = append(rows, r)
	}
	if p.modules != nil {
		for i, v := range p.modules {
			if v == nil {
				continue
			}
			m := v.manifest
			text := "." + strings.Join(m.Extensions, "  .")
			row := previewRow{ID: externalPreviewBase + i, Icon: "plugins", Name: m.Name, Detail: text,
				Meta:    "WebAssembly  ·  v" + m.Version + "  ·  " + m.Output + "  ·  " + tr("仅读取文件开头 256 KiB"),
				Enabled: v.enabled && !v.paused}
			row.PreviewToggle, row.Muted = m.PreviewToggle, v.muted
			rows = append(rows, row)
		}
	}
	return rows
}

// Only active, opted-in providers contribute a switch. Changing it can
// restrict rendering, but can never enable a plugin or restore a grant.
type previewSetting struct {
	ID                    int
	Setting, Icon, Detail string
	Enabled               bool
}

func (a *app) previewSettings() []previewSetting {
	var toggles []previewSetting
	for _, row := range a.previewRows(&shelfPanel{}) {
		if row.PreviewToggle && row.Enabled && !row.Removed {
			toggles = append(toggles, previewSetting{ID: row.ID, Setting: row.Name, Icon: row.Icon, Detail: row.Detail, Enabled: !row.Muted})
		}
	}
	return toggles
}

func (a *app) changePreviewProvider(id int, op string) error {
	if id >= externalPreviewBase {
		return a.changePreviewModule(id-externalPreviewBase, op)
	}
	spec, exists := bundledPreview(id)
	if !exists {
		return errBadPlugin
	}
	p := a.cfg
	p.preservePlugins()
	if p.removedPreview(id) != (op == "install") {
		return errBadPlugin
	}
	policy := &p.PreviewPlugins
	if !policy.Separate {
		policy.Separate = true
		policy.KiCadOff = p.DisableDrawings
	}
	// Only an explicit action in this provider's open settings may
	// select a program. Changing the path never authorizes execution.
	if op == "path" || op == "auto" || op == "lite" || op == "full" {
		if spec.ToolName == "" || !p.previewOn(id) || a.v.Settings != 6 || a.v.Plugins == nil || a.v.Plugins.Expanded != id {
			return errBadPlugin
		}
	}
	switch op {
	case "path":
		kind := "officeTool"
		if id == kicadID {
			kind = "boardTool"
		}
		paths := a.pick(kind, "")
		if len(paths) != 1 {
			return nil
		}
		if !validToolPath(paths[0], id == kicadID) {
			return errors.New("请选择对应的预览程序")
		}
		p.setPreviewTool(id, paths[0], false)
	case "auto":
		p.setPreviewTool(id, "", false)
	case "lite", "full":
		panel := a.v.Plugins
		if op == "full" && (!panel.toolsReady || !validToolPath(panel.previewTool, id == kicadID)) {
			return errors.New("未找到 " + spec.ToolName)
		}
		p.setPreviewTool(id, panel.previewTool, op == "full")
	case "previewOn", "previewOff":
		if !spec.PreviewToggle || !p.previewActive(id) {
			return errBadPlugin
		}
		policy.Muted &^= 1 << (id - officeID)
		if op == "previewOff" {
			policy.Muted |= 1 << (id - officeID)
		}
	case "on", "off", "remove", "install":
		on := op == "on"
		if op == "remove" {
			policy.Removed |= 1 << (id - officeID)
			policy.Muted &^= 1 << (id - officeID)
			a.pluginDetail = 0
		}
		if op == "install" {
			policy.Removed &^= 1 << (id - officeID)
		}
		switch id {
		case officeID:
			policy.OfficeOff = !on
			if !on {
				p.OfficeGraphics = false
			}
			if op == "remove" {
				policy.OfficePath = ""
			}
		case kicadID:
			policy.KiCadOff = !on
			if !on {
				p.EngineeringTools = false
			}
			if op == "remove" {
				policy.KiCadPath = ""
			}
		case drawingID:
			p.DisableDrawings = !on
		}
	default:
		return errBadPlugin
	}
	if err := savePreferences(p); err != nil {
		return err
	}
	a.cfg = p
	return nil
}

func (a *app) previewPluginAction(id int, op string) {
	if a.v.Dialog != nil || a.v.Busy {
		return
	}
	isOption := op == "previewOn" || op == "previewOff"
	if a.v.Settings == 5 {
		if !isOption {
			return
		}
		if !slices.ContainsFunc(a.previewSettings(), func(r previewSetting) bool { return r.ID == id }) {
			return
		}
	} else if isOption || a.v.Settings != 6 || a.v.Plugins == nil {
		return
	}
	if op == "detail" {
		if a.pluginDetail == id {
			id = 0
		}
		if id != 0 && !slices.ContainsFunc(a.previewRows(a.v.Plugins), func(r previewRow) bool { return r.ID == id && !r.Removed }) {
			return
		}
		a.pluginDetail = id
		a.pluginPanel()
		return
	}
	if err := a.changePreviewProvider(id, op); err != nil {
		a.pluginMessage(err.Error(), true)
		return
	}
	a.plugins.notice = ""
	a.status("已保存", false)
	if a.v.Settings == 6 && (op == "auto" || op == "path" || op == "remove" || a.pluginDetail == id && (op == "on" || op == "off")) {
		a.pluginPanel()
	} else if a.v.Plugins != nil {
		a.v.Plugins.Diagnostic = ""
	}
	if a.v.listing() {
		a.refreshPreview()
	}
}
