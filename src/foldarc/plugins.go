package main

import (
	"errors"
	"fmt"
	"foldarc/src/plugins"
	"os"
	"path/filepath"
	"slices"
	"time"
)

var shelves = [...]plugins.Manifest{{}, plugins.Official("clipboard"), plugins.Official("station")}

const (
	clipID       = 1
	stationID    = 2
	shelfBase    = 100000000
	installedOff = 0
	activated    = 1
	removed      = 2
)

type pluginPrefs struct {
	Storage          int
	State, MiB, Days int
	Objects          bool `json:",omitempty"`
}

func (p pluginPrefs) valid() bool {
	return p.Storage >= stationAuto && p.Storage <= stationLink && p.State >= 0 && p.State <= removed && slices.Contains([]int{0, 32, 128, 512, 2048}, p.MiB) && slices.Contains([]int{0, 1, 7, 30}, p.Days)
}
func (p preferences) plugin(id int) pluginPrefs {
	m := p.provider(id)
	if m.ID == "" {
		return pluginPrefs{State: removed}
	}
	if id >= len(shelves) {
		v := pluginPrefs{MiB: m.QuotaMiB, Days: m.Days, Storage: stationCopy}
		if p.extra.slots[id-len(shelves)].Enabled && p.faulted&(1<<id) == 0 {
			v.State = activated
		}
		return v
	}
	v := p.Clip
	if id == stationID {
		v = p.Station
	}
	if v.MiB == 0 {
		v.MiB = m.QuotaMiB
	}
	if v.Days == 0 {
		v.Days = m.Days
	}
	if p.faulted&(1<<id) != 0 {
		v.State = installedOff
	}
	return v
}
func (p preferences) enabled(id int) bool {
	return id > 0 && id < p.providerCount() && p.plugin(id).State == activated && (id != clipID || historyAvailable)
}
func (p preferences) hasShelves() bool {
	for id := 1; id < p.providerCount(); id++ {
		if p.enabled(id) {
			return true
		}
	}
	return false
}

type shelfStore struct {
	id          int
	base, files string
	policy      pluginPrefs
}

func (p preferences) store(id int) (shelfStore, error) {
	s := shelfStore{id: id, policy: p.plugin(id)}
	var base string
	var err error
	manifest := p.provider(id)
	switch manifest.Source {
	case "clipboard":
		base, err = shelfHome()
		if err != nil {
			return s, err
		}
	case "manual":
		root := p.TempRoot
		if root == "" {
			root = p.stationFallback
		}
		if root == "" {
			// A temporary shelf has a retention policy, but must survive
			// changing the installation directory and OS temp cleanups.
			base, err := shelfHome()
			if err != nil {
				return s, err
			}
			root = tempRoot(base)
		}
		base = filepath.Join(string(root), workFolder)
	default:
		return s, errors.New("未知的存储提供程序")
	}
	storeName := manifest.ID + "-v1"
	if id >= len(shelves) {
		storeName = "module-" + storeName
	}
	s.base = filepath.Join(base, storeName)
	if !filepath.IsAbs(s.base) {
		return s, errors.New("插件目录不可用")
	}
	s.files = filepath.Join(s.base, "files")
	return s, nil
}

func (s shelfStore) ensure() error {
	parent := filepath.Dir(s.base)
	if s.id >= stationID {
		if home, e := shelfHome(); e == nil && fileKey(home) == fileKey(filepath.Dir(parent)) {
			if err := os.MkdirAll(home, 0700); err != nil {
				return err
			}
		}
		if _, err := tempRoot(filepath.Dir(parent)).dir(""); err != nil {
			return err
		}
	} else if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	for _, dir := range []string{s.base, s.files, filepath.Join(s.base, "records")} {
		if err := ensureDir(dir); err != nil {
			return err
		}
	}
	return nil
}
func (p preferences) shelfAt(path string) (shelfStore, bool) {
	if path == "" || path == pcPath || !p.hasShelves() {
		return shelfStore{}, false
	}
	for id := 1; id < p.providerCount(); id++ {
		if !p.enabled(id) {
			continue
		}
		s, err := p.store(id)
		if err != nil {
			continue
		}
		if rel, e := filepath.Rel(s.files, path); e == nil && filepath.IsLocal(rel) {
			return s, true
		}
	}
	return shelfStore{}, false
}

type shelfPanel struct {
	Expanded                                                                int
	Extra                                                                   []userPluginRow
	Report                                                                  cacheReport
	Clip, Station                                                           pluginPrefs
	History                                                                 bool
	ClipPath, StationPath, ClipUsage, StationUsage, Temp, Cache, Diagnostic string
}

func (a *app) pluginPanel() {
	c, _ := a.cfg.store(clipID)
	s, _ := a.cfg.store(stationID)
	tmp := string(a.cfg.TempRoot)
	if tmp == "" {
		tmp = os.TempDir()
	} else {
		tmp = filepath.Join(tmp, workFolder)
	}
	panel := &shelfPanel{Expanded: a.pluginDetail, Extra: a.cfg.userRows(), Clip: c.policy, Station: s.policy, History: historyAvailable, ClipPath: c.files, StationPath: s.files, Temp: tmp, Diagnostic: a.plugins.notice, ClipUsage: "正在统计…", StationUsage: "正在统计…", Cache: "正在统计…"}
	a.v.Plugins = panel
	cfg := a.cfg
	measureCache := a.v.Settings == 4
	file := ""
	if a.b != nil && !a.b.local {
		file = a.b.outputFile()
	}
	go func() {
		defer func() {
			if recover() != nil {
				select {
				case a.update <- func() {
					if a.v.Plugins == panel {
						a.pluginMessage("插件用量读取失败", true)
					}
				}:
				default:
				}
			}
		}()
		cu, su := c.usage(), s.usage()
		ca := cacheReport{}
		if measureCache {
			ca = cfg.TempRoot.inspectCache(file)
		}
		select {
		case a.update <- func() {
			if a.v.Plugins == panel {
				panel.ClipUsage, panel.StationUsage, panel.Cache = cu, su, ca.Summary
				panel.Report = ca
			}
		}:
		default:
		}
	}()
}
func (a *app) pluginSettings(id int, action string, value int) {
	if id >= len(shelves) {
		a.changeUserPlugin(id, action)
		return
	}
	if id < 1 || a.cfg.provider(id).ID == "" {
		return
	}

	p := a.cfg
	p.preservePlugins(0)
	v := p.plugin(id)
	switch action {
	case "install":
		if v.State != removed {
			return
		}
		v.State = installedOff
	case "remove":
		v.State = removed
		v.Objects = false
	case "off":
		v.State = installedOff
	case "on":
		if v.State == removed || id == clipID && !historyAvailable {
			return
		}
		v.State = activated
		p.faulted &^= 1 << id
	case "objects":
		if id != clipID || v.State == removed {
			return
		}
		v.Objects = !v.Objects
	case "storage":
		if id != stationID || v.State == removed {
			return
		}
		v.Storage = value
	case "quota":
		v.MiB = value
	case "days":
		v.Days = value
	default:
		return
	}
	if !v.valid() {
		return
	}
	if id == clipID {
		p.Clip = v
	} else {
		p.Station = v
	}
	if p.enabled(id) {
		s, err := p.store(id)
		if err == nil {
			err = s.ensure()
		}
		if err != nil {
			a.preferenceError(err.Error())
			return
		}
	}
	if err := savePreferences(p); err != nil {
		a.preferenceError(err.Error())
		return
	}
	a.cfg = p
	a.resetPlugins()
	if a.v.Shelf == id && !a.cfg.enabled(id) {
		settings := a.v.Settings
		a.emptyWorkspace()
		a.v.Settings = settings
	} else if a.v.listing() {
		a.treeRows()
	}
	a.pluginPanel()
	a.status("已保存 · "+shelves[id].Name, false)
}
func (a *app) openShelf(id int) {
	if !a.cfg.enabled(id) {
		return
	}
	s, err := a.cfg.store(id)
	if err == nil {
		err = s.ensure()
	}
	if err != nil {
		a.status(err.Error(), true)
		return
	}
	a.explore(s.files, "", "shelf")
}
func (a *app) shelfRoot(id int) *folderRoot {
	if !a.cfg.enabled(id) {
		return nil
	}
	s, e := a.cfg.store(id)
	if e != nil {
		return nil
	}
	return &folderRoot{id: shelfBase + id, dir: s.files}
}
func (a *app) protectedPaths(includeSelection bool) []string {
	// The active draft owns a.files until leaveSources parks them on t.form.
	keep := append([]string(nil), a.files...)
	for _, t := range a.tabs {
		if t.file != "" {
			keep = append(keep, t.file)
		}
		if t.form != nil {
			keep = append(keep, t.form.files...)
		}
		for _, x := range t.plan.add {
			keep = append(keep, x.file)
		}
	}
	if a.b != nil && a.b.file != "" {
		keep = append(keep, a.b.file)
		if includeSelection && a.b.shelf != nil {
			for id := range a.selection {
				keep = append(keep, filepath.Join(a.b.file, a.b.items[id].name))
			}
		}
	}
	return keep
}
func (s shelfStore) usage() string {
	list, e := s.index()
	if e != nil {
		return "读取失败"
	}
	var used int64
	for _, r := range list {
		used += r.Bytes
	}
	return fmt.Sprintf("%d 项 · %s / %d MiB", len(list), size(used), s.policy.MiB)
}
func (s shelfStore) expired(r *shelfRecord, now time.Time) bool {
	return r.Created.Before(now.AddDate(0, 0, -s.policy.Days))
}
