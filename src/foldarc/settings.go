package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

const (
	deleteSystem = iota
	deleteRecycle
	deletePermanent
)

// Only preferences go to disk. Passwords, open files and the viewer executable
// stay in the current session.
type preferences struct {
	modules                                                                 *previewModules
	PreviewPlugins                                                          previewPolicy `json:",omitzero"`
	WheelZoom                                                               bool          `json:",omitempty"`
	extra                                                                   *userCatalog
	faulted                                                                 uint64
	DeleteMode                                                              int         `json:",omitempty"`
	QuickDelete, DisableDeleteKeys                                          bool        `json:",omitempty"`
	stationFallback                                                         tempRoot    // session only when an older store is on another volume
	StationFirst                                                            bool        `json:",omitempty"`
	Clip, Station                                                           pluginPrefs `json:",omitzero"`
	InternalViewer                                                          bool        `json:",omitempty"`
	Table                                                                   tablePrefs  `json:",omitzero"`
	OfficeGraphics, EngineeringTools, DisableDrawings, DisableSystemPreview bool        `json:",omitzero"`
	TempRoot                                                                tempRoot    `json:",omitempty"`
	Language                                                                int         `json:",omitempty"`
	TreeWidth, PreviewWidth                                                 int         `json:",omitempty"`
	HideTree                                                                bool        `json:",omitempty"`
	HidePreview                                                             bool        `json:",omitempty"`
	Theme, Format, Level                                                    int
	TiledTight                                                              bool `json:",omitempty"`
	NewTabRoot                                                              bool
	Compact, HidePacked, Loop, Prefetch, Reveal, RevealPack, RevealInApp    bool
}

func defaults() preferences { return preferences{Loop: true, Prefetch: true, NewTabRoot: true} }
func (p preferences) valid() bool {
	return p.DeleteMode >= deleteSystem && p.DeleteMode <= deletePermanent && p.Clip.valid() && p.Station.valid() && p.Table.valid() && (p.TempRoot == "" || filepath.IsAbs(string(p.TempRoot))) && p.Language >= 0 && p.Language < 3 && (p.TreeWidth == 0 || p.TreeWidth >= minTree && p.TreeWidth <= maxTree) &&
		(p.PreviewWidth == 0 || p.PreviewWidth >= minPeek && p.PreviewWidth <= maxPeek) && p.Theme >= 0 && p.Theme < 3 && p.Format >= 0 && p.Format < len(createFormats) && p.Level >= 0 && p.Level < 4 &&
		!(p.Level == 3 && p.Format != 0 && p.Format != 4)
}
func configPath() (string, error) {
	base := os.Getenv("FOLDARC_CONFIG_DIR")
	if base == "" {
		root, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(root, "FoldArc")
	}
	return filepath.Join(base, "settings.json"), nil
}
func (a *app) preferenceError(message string) {
	a.status(message, true)
	a.settingsError = true
}

// Normal preferences are a few KiB. Avoid reading a corrupt or unrelated
// multi-gigabyte file into memory, including in the plugin refresh path.
func readPreferences(file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const limit = 1 << 20
	if info, err := f.Stat(); err == nil && info.Size() > limit {
		return nil, errors.New("设置文件过大")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if len(data) > limit {
		return nil, errors.New("设置文件过大")
	}
	return data, err
}

func (a *app) loadPreferences() {
	defer a.loadPreviewModules()
	defer a.loadUserPlugins()
	a.cfg = defaults()
	file, err := configPath()
	if err != nil {
		a.preferenceError(err.Error())
		return
	}
	buf, err := readPreferences(file)
	if os.IsNotExist(err) {
		return
	}
	p := defaults()
	if err != nil || decodePreferences(buf, &p) != nil || !p.valid() {
		a.preferenceError("无法读取设置，已使用默认值")
		return
	}
	if err := p.adoptLegacyStation(); err != nil {
		a.preferenceError("已保留原中转站 · " + err.Error())
	}
	a.cfg = p
	a.lang = p.Language
}
func savePreferences(p preferences) error {
	if !p.valid() {
		return errors.New("设置无效")
	}
	file, err := configPath()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), "settings-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(p)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return publishSettings(tmp.Name(), file)
}
func (a *app) configure(key string, index int) {
	p := a.cfg
	switch key {
	case "deleteMode":
		p.DeleteMode = index
	case "spacing":
		if index != 0 && index != 1 {
			return
		}
		p.TiledTight = index == 1
	case "quickDelete":
		if p.DeleteMode != deleteSystem {
			return
		}
		p.QuickDelete = !p.QuickDelete
	case "deleteKeys":
		p.DisableDeleteKeys = !p.DisableDeleteKeys
	case "theme":
		p.Theme = index
	case "format":
		p.Format = index
		if p.Format != 0 && p.Format != 4 && p.Level == 3 {
			p.Level = 0
		}
	case "level":
		p.Level = index
	case "language":
		if index == a.lang && index == p.Language {
			return
		}
		p.Language = index
	case "treeWidth":
		p.TreeWidth = index
	case "previewWidth":
		p.PreviewWidth = index
	case "tree":
		p.HideTree = !p.HideTree
	case "preview":
		p.HidePreview = !p.HidePreview
	case "newTabRoot":
		p.NewTabRoot = !p.NewTabRoot
	case "compact":
		p.Compact = !p.Compact
	case "packed":
		p.HidePacked = !p.HidePacked
	case "internalViewer":
		p.InternalViewer = !p.InternalViewer
	case "loop":
		p.Loop = !p.Loop
	case "prefetch":
		p.Prefetch = !p.Prefetch
	case "revealPack":
		p.RevealPack = !p.RevealPack
	case "revealInApp":
		p.RevealInApp = !p.RevealInApp
	case "reveal":
		p.Reveal = !p.Reveal
	case "systemPreview":
		p.DisableSystemPreview = !p.DisableSystemPreview
	case "wheelZoom":
		p.WheelZoom = index == 1
	case "reset":
		// Resetting appearance and navigation must not install a removed
		// component or undo a user's decision to disable a preview.
		p = defaults()
		p.extra, p.faulted, p.modules = a.cfg.extra, a.cfg.faulted, a.cfg.modules
		p.PreviewPlugins, p.DisableDrawings = a.cfg.PreviewPlugins, a.cfg.DisableDrawings
		p.Clip.State, p.Station.State = a.cfg.Clip.State, a.cfg.Station.State
	default:
		if !p.tablePreference(key, index) {
			return
		}
	}
	if !p.valid() {
		a.preferenceError("不支持的设置组合")
		return
	}
	p.preservePlugins()
	if key == "reset" {
		p.OfficeGraphics, p.EngineeringTools = false, false
		p.PreviewPlugins.OfficePath, p.PreviewPlugins.KiCadPath = "", ""
		for _, s := range []*pluginPrefs{&p.Clip, &p.Station} {
			if s.State == removed {
				*s = pluginPrefs{State: removed}
			} else {
				*s = pluginPrefs{}
			}
		}
		p.StationFirst = false
	}
	if err := savePreferences(p); err != nil {
		a.preferenceError("设置未保存 · " + err.Error())
		return
	}
	languageChanged := a.lang != p.Language
	a.cfg, a.lang = p, p.Language
	if key == "reset" {
		a.detachInactiveShelf()
		a.resetTempView()
	}
	if a.v.listing() {
		if languageChanged && a.v.Vacant {
			a.v.Title = a.translate(workspaceTitle)
			a.v.Kind = a.v.Title
			a.refreshPreview()
		}
		if languageChanged || key == "tree" || key == "reset" {
			a.treeRows()
		}
		if languageChanged && a.v.Collection {
			a.refreshPreview()
		}
		if languageChanged && a.v.Draft {
			a.rows()
		}
		switch key {
		case "preview", "systemPreview", "reset":
			a.refreshPreview()
		}
	}
	a.galleryArrows()
	if !a.v.Busy && (a.settingsError || !a.v.Failed && a.v.Result == "") {
		a.status("已保存", false)
	}
}

// Multiple shell invocations can keep separate windows alive. A stale window
// must not restore clipboard consent when it saves an unrelated preference.
func readProviderSettings() (preferences, error) {
	file, err := configPath()
	if err != nil {
		return preferences{}, err
	}
	b, err := readPreferences(file)
	if err != nil {
		return preferences{}, err
	}
	var p preferences
	if decodePreferences(b, &p) != nil || !p.valid() {
		return preferences{}, errors.New("设置无效")
	}
	return p, nil
}
func storedProviderSettings() (preferences, bool) {
	p, err := readProviderSettings()
	return p, err == nil
}
func storedPlugins() (pluginPrefs, pluginPrefs, bool) {
	p, ok := storedProviderSettings()
	return p.Clip, p.Station, ok
}
func (p *preferences) preservePlugins() {
	stored, ok := storedProviderSettings()
	if !ok {
		return
	}
	// A stale window changing a language or a view cannot restore a
	// disabled decoder or a previously revoked converter grant.
	p.PreviewPlugins, p.DisableDrawings = stored.PreviewPlugins, stored.DisableDrawings
	p.OfficeGraphics, p.EngineeringTools = stored.OfficeGraphics, stored.EngineeringTools
	p.StationFirst = stored.StationFirst
	p.Clip, p.Station = stored.Clip, stored.Station
}

// Retain the old preference when upgrading, with the current key taking precedence.
func decodePreferences(data []byte, p *preferences) error {
	var keys struct{ NewTabComputer, NewTabRoot *bool }
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	if keys.NewTabRoot == nil && keys.NewTabComputer != nil {
		p.NewTabRoot = *keys.NewTabComputer
	}
	return json.Unmarshal(data, p)
}
