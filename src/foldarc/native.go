//go:build !windows || portable

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Only the bundled widgets executable receives this private stream. The app
// owns all paths, selection, archive operations and cancellation as on Windows.
func desktop(a *app) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	proc := exec.Command(filepath.Join(filepath.Dir(exe), "foldarc-desktop"))
	proc.Stderr = os.Stderr
	in, err := proc.StdoutPipe()
	if err != nil {
		return err
	}
	out, err := proc.StdinPipe()
	if err != nil {
		return err
	}
	if err = proc.Start(); err != nil {
		return err
	}
	err = a.widgetSession(in, out)
	out.Close()
	return errors.Join(err, proc.Wait())
}

type widgetAction struct {
	Op, Value, Password, Level string
	LocationNames              map[string]string
	Scroll                     float64
	QuickLook                  bool
	Paths                      []string
	ID                         int
	Multi, Range               bool
}

func (a *app) widgetSession(in io.Reader, out io.Writer) error {
	a.drawPages = true
	dec, enc := json.NewDecoder(in), json.NewEncoder(out)
	var sentFrame *frame
	var sentPage int
	for {
		var req widgetAction
		if err := dec.Decode(&req); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		a.drain()
		a.pluginTick()
		var wire string
		if req.Op == "tabExport" {
			if t, ok := a.tabSnapshot(req.ID); ok && !a.v.Busy {
				t.at.scroll = req.Scroll
				t.quickLook = req.QuickLook
				wire = encodeTab(t)
			}
		} else {
			a.widgetAction(req)
		}
		state := a.widgetFrame()
		if a.pluginPanelOpen && !a.v.Busy {
			state["plugins"] = a.desktopPlugins()
		}
		var current *frame
		if d := a.peek.data; d != nil {
			current = d.frame
		}
		if current != sentFrame || sentPage != a.v.Preview.Page {
			sentFrame, sentPage = current, a.v.Preview.Page
			if current != nil {
				var b bytes.Buffer
				if len(current.drawing) > 0 {
					state["drawing"] = json.RawMessage(current.drawing)
				} else if current.png(&b) == nil {
					state["image"] = b.Bytes()
				}
				if d := a.peek.data; d.readingText != nil {
					s := d.readContent()
					if len(s) > 1<<20 {
						s = s[:1<<20]
					}
					state["reading"] = s
				}
			} else {
				state["resetPreview"] = true
			}
		}
		if req.Op == "tabExport" {
			state["wire"] = wire
		}
		if err := enc.Encode(state); err != nil {
			return err
		}
	}
}
func (a *app) widgetAction(q widgetAction) {
	c := command{Op: q.Op, Text: q.Value, Index: q.ID, Password: q.Password}
	if q.Multi {
		c.Mode = "toggle"
	}
	if q.Range {
		c.Mode = "range"
	}
	if q.Op == "state" && q.LocationNames != nil {
		a.locationNames = q.LocationNames
		if a.v.Collection && a.b != nil {
			describeLocation(a.b.file).presentCollection(a)
			a.updateSelection()
		}
	}
	if q.Op == "state" || q.Op == "quit" {
		return
	}
	if a.v.Busy || a.v.Dialog != nil && q.Op != "answer" {
		if q.Op == "cancel" {
			a.act(c)
		}
		return
	}
	switch q.Op {
	case "answer":
		if a.v.Dialog == nil {
			return
		}
		c.Request = a.v.Dialog.ID
	case "manager":
		if a.v.Screen == "home" {
			a.managerStart()
			return
		}
	case "refresh":
		c.Op = "refreshDir"
	case "back", "forward":
		c.Op += "Dir"
	case "plugins", "pluginsClosed":
		a.pluginPanelOpen = q.Op == "plugins"
		return
	case "pluginAction":
		if !a.pluginPanelOpen || a.v.Busy || a.v.Dialog != nil {
			return
		}
		if q.Level == "add" {
			a.installPluginFile([]string{q.Value})
			return
		}
		id, err := strconv.Atoi(q.Value)
		if err != nil {
			return
		}
		if id < 0 {
			a.pluginSettings(-id, q.Level, q.ID)
			return
		}
		switch q.Level {
		case "on", "off", "remove", "install", "previewOn", "previewOff":
			if err = a.changePreviewProvider(id, q.Level); err != nil {
				a.status(err.Error(), true)
			} else {
				a.refreshPreview()
			}
		}
		return
	case "tabImport":
		state, ok := decodeTab(q.Value)
		if !ok || len(q.Value) > 4*maxTabUnits {
			a.status("标签数据无效", true)
			return
		}
		done := func() {
			if !a.importTabState(state) {
				a.status("无法恢复标签", true)
			}
		}
		if a.v.Screen == "home" && a.b == nil {
			a.exploreThen(state.at.file, "", "pane", done)
		} else {
			a.changePane(command{Op: "paneImport", Text: state.at.file}, done)
		}
		return
	case "tabWindow":
		if exe, e := os.Executable(); e == nil && len(q.Value) < 128 {
			cmd := exec.Command(exe)
			cmd.Env = append(os.Environ(), "FOLDARC_TAB_JOIN="+q.Value)
			if e = cmd.Start(); e != nil {
				a.status(e.Error(), true)
			} else {
				go cmd.Wait()
			}
		}
		return
	case "window":
		if !filepath.IsAbs(q.Value) {
			return
		}
		if exe, err := os.Executable(); err == nil {
			cmd := exec.Command(exe, q.Value)
			if err = cmd.Start(); err != nil {
				a.status(err.Error(), true)
			} else {
				go cmd.Wait()
			}
		}
		return
	case "revealPacked":
		a.showOutputs(a.publishedFiles(), false)
		return
	case "packNow", "packSeven", "packEach", "archiveSmart", "archiveTest", "archiveExtract":
		paths := a.widgetFiles()
		if strings.HasPrefix(q.Op, "pack") {
			a.quickPack(q.Op, paths)
		} else if len(paths) == 1 && nestedArchive(paths[0]) {
			action := map[string]string{"archiveSmart": "smart", "archiveExtract": "quick", "archiveTest": "test"}[q.Op]
			a.openInput(&archiveInput{file: paths[0], member: -1, action: action}, "")
		}
		return
	case "compress":
		c.Op = "packSelection"
	case "page":
		c.Index -= a.page
	case "open":
		if !filepath.IsAbs(q.Value) {
			return
		}
		if st, err := os.Stat(q.Value); err == nil && st.IsDir() {
			a.explore(q.Value, "", "managerDrop")
		} else {
			a.open(q.Value, q.Password)
		}
		return
	case "paneFolder":
		a.openFolderTab(q.Value)
		return
	case "paneRoot":
		a.openFolderTab(systemRoot().address)
		return
	case "revealItems", "openDefault":
		if a.b != nil && q.ID >= 0 && q.ID < len(a.b.items) && filepath.Join(a.b.file, a.b.items[q.ID].name) == q.Value {
			a.portableItem(q.Op, q.ID, a.v.Visit, a.revision)
		}
		return
	case "select":
		if a.v.Collection {
			c.Op = "pickLocation"
		}
	case "enter":
		if a.v.Collection {
			if q.ID >= 0 && q.ID < len(a.v.Locations) {
				a.jump(a.v.Locations[q.ID].Name)
			}
			return
		}
	case "new", "add":
		if len(q.Paths) == 0 && q.Value != "" {
			q.Paths = []string{q.Value}
		}
		for _, path := range q.Paths {
			if !filepath.IsAbs(path) {
				return
			}
		}
		if q.Op == "new" {
			a.act(command{Op: "new"})
		}
		if len(q.Paths) > 0 {
			a.addInputs(q.Paths)
		}
		return
	case "save":
		if a.v.Options == nil || !filepath.IsAbs(q.Value) {
			return
		}
		switch q.Level {
		case "fast", "max", "store":
			c.Mode = q.Level
		default:
			c.Mode = "normal"
		}
		a.v.Options.Destination = q.Value
		c.Format = formatOf(q.Value)
	case "lock":
		c.Op = "toggleLock"
	case "archiveRemove":
		if a.v.ReadOnly || (!a.v.HasArchive && !a.v.Draft) {
			return
		}
		c.Op = "delete"
		if a.v.Draft {
			c.Op = "removeSources"
		}
	case "extract":
		if !filepath.IsAbs(q.Value) {
			return
		}
		c.destination = q.Value
	case "pref":
		if q.Value != "reveal" && q.Value != "revealPack" && q.Value != "revealInApp" {
			return
		}
	case "jumpPreview", "address", "up", "home", "search", "sort", "all", "none", "invert", "test", "smart", "paneNew", "paneClose", "paneKeep", "paneDetach", "paneSelect", "paneSplit", "paneMove", "paneDock", "paneResize", "panePick", "paneOpen", "paneActivate", "paneUp", "paneNext", "panePrev", "previewPage", "cancel", "dismissError":
	default:
		return
	}
	a.act(c)
}

func (a *app) widgetFiles() []string {
	if !a.managerVisible() || a.b == nil || a.v.Collection || a.v.Shelf != 0 || len(a.selection) == 0 {
		return nil
	}
	files := make([]string, 0, len(a.selection))
	for _, id := range a.order {
		if a.selection[id] {
			files = append(files, filepath.Join(a.b.file, a.b.items[id].name))
		}
	}
	return files
}

func (a *app) widgetFrame() map[string]any {
	v := a.present()
	rows := []map[string]any{}
	if v.Collection {
		for i, x := range v.Locations {
			rows = append(rows, map[string]any{"id": i, "name": x.Title, "path": x.Name, "icon": "drive", "size": x.Info, "selected": x.Picked})
		}
	} else if a.b != nil {
		for _, x := range v.Rows {
			m := map[string]any{"id": x.ID, "name": x.Name, "size": x.Size, "type": x.Type, "date": x.Date, "selected": a.selection[x.ID], "icon": x.Icon}
			if x.ID >= 0 && x.ID < len(a.b.items) && a.b.items[x.ID].dir {
				m["icon"] = "folder"
			}
			if a.managerVisible() && !v.Collection && v.Shelf == 0 {
				m["archive"] = nestedArchive(x.Name)
				m["path"] = filepath.Join(a.b.file, x.Name)
			}
			rows = append(rows, m)
		}
	}
	panes := a.paneModel()
	type tab struct {
		paneItem
		Path string
	}
	tabs := []tab{}
	for i, x := range panes.Items {
		p := a.tabLocation(a.panes.tabs[i])
		if !filepath.IsAbs(p) {
			p = ""
		}
		tabs = append(tabs, tab{x, p})
	}
	var text strings.Builder
	var pairs []map[string]string
	if v.Preview.Plain != "" {
		text.WriteString(v.Preview.Plain)
	} else {
		for _, line := range v.Preview.Lines {
			if v.Selected == 0 && line.Kind == "pair" {
				pairs = append(pairs, map[string]string{"label": line.Text, "value": line.Right})
				continue
			}
			text.WriteString(strings.TrimSpace(line.Text+"  "+line.Right+"  "+line.Third) + "\n")
		}
	}
	state := map[string]any{
		"sort": a.sortBy, "desc": a.descending, "canUp": v.CanUp, "canBack": v.CanBack, "canForward": v.CanForward,
		"paths": a.widgetFiles(), "packedFiles": a.publishedFiles(), "locked": v.ReadOnly, "fixedLock": v.FixedLock, "home": v.Screen == "home", "title": v.Title, "address": v.Address, "query": v.Query, "summary": v.Summary, "status": v.Status,
		"busy": v.Busy || v.Opening, "progress": v.Progress, "hasDirty": v.HasUnsaved, "dialog": v.Dialog, "rows": rows, "selected": v.Selected, "page": a.page, "pages": v.Pages,
		"localFolder": a.managerVisible() && !v.Collection, "archive": v.HasArchive, "draft": v.Draft, "locationGrid": v.Collection,
		"previewPage": v.Preview.Page, "previewPages": v.Preview.Pages, "sheet": v.Preview.SheetName,
		"note":           v.Preview.Note,
		"previewPending": v.Preview.Turning || v.Preview.Kind == "loading" && a.peek.stop != nil && a.peek.data == nil,
		"pairs":          pairs,
		"previewTitle":   v.Preview.Title, "previewInfo": v.Preview.Info, "text": text.String(), "panes": struct {
			paneView
			Items []tab
		}{panes, tabs},
		"prefs": map[string]bool{"reveal": a.cfg.Reveal, "revealPack": a.cfg.RevealPack, "revealInApp": a.cfg.RevealInApp},
	}
	if a.b != nil && a.managerVisible() && !v.Collection && v.Shelf == 0 {
		state["folderPath"] = a.b.file
	}
	if v.Failed {
		state["error"] = v.Status
	}
	if d := a.peek.data; d != nil && d.frame != nil {
		state["prevSheet"] = d.adjacentSheet(false)
		state["nextSheet"] = d.adjacentSheet(true)
	}
	return state
}

func (a *app) desktopPlugins() []map[string]any {
	var rows []map[string]any
	for _, v := range a.previewRows(&shelfPanel{}) {
		rows = append(rows, map[string]any{"id": strconv.Itoa(v.ID), "name": v.Name, "detail": v.Detail, "enabled": v.Enabled, "removed": v.Removed, "toggle": v.PreviewToggle && v.Enabled, "muted": v.Muted, "external": v.ID >= externalPreviewBase})
	}
	for id := 1; id < a.cfg.providerCount(); id++ {
		m := a.cfg.provider(id)
		if m.ID == "" || (id == clipID && !historyAvailable) {
			continue
		}
		v := a.cfg.plugin(id)
		rows = append(rows, map[string]any{"id": strconv.Itoa(-id), "name": m.Name, "detail": m.ID, "enabled": a.cfg.enabled(id), "removed": v.State == removed, "external": id >= len(shelves)})
	}
	return rows
}
